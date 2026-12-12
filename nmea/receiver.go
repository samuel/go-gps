// Package nmea reads NMEA 0183 sentences from a GPS receiver and assembles them into fixes and
// satellite views. Sentences are parsed with github.com/adrianmo/go-nmea.
package nmea

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/internal/queue"
	"samuelks.com/gps/stream"
)

var (
	// ErrReadOnly is returned by Send, WriteFrame, and Request when the connection cannot be
	// written to.
	ErrReadOnly = errors.New("nmea: connection is read-only")
	// ErrTimeout is returned by Request when no reply arrives in time.
	ErrTimeout = errors.New("nmea: no reply from receiver")
)

const (
	defaultBuffer  = 16
	defaultTimeout = 2 * time.Second
)

// Option configures a Receiver.
type Option func(*options)

type options struct {
	logger    *slog.Logger
	buffer    int
	rawEvents bool
	timeout   time.Duration
}

// WithLogger sets the logger. The default is slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(o *options) { o.logger = l }
}

// WithBuffer sets how many events are buffered before the oldest is dropped. The default is 16.
func WithBuffer(n int) Option {
	return func(o *options) { o.buffer = max(n, 1) }
}

// WithTimeout sets how long Request waits for a reply. The default is 2 seconds.
func WithTimeout(d time.Duration) Option {
	return func(o *options) { o.timeout = d }
}

// WithRawEvents also delivers every parsed sentence as a gps.RawEvent holding a go-nmea Sentence,
// and every UBX or RTCM3 frame on the same connection as a gps.RawEvent holding a stream.Frame.
func WithRawEvents() Option {
	return func(o *options) { o.rawEvents = true }
}

// Stats are counters for a Receiver.
type Stats struct {
	Sentences   uint64 // sentences parsed
	ParseErrors uint64 // sentences go-nmea could not parse, such as unsupported types
	Dropped     uint64 // events dropped because the reader fell behind
	// Stream counts frames and discarded bytes on the connection, including non-NMEA frames.
	Stream stream.Stats
}

// Receiver reads NMEA sentences from a connection and implements gps.Source.
type Receiver struct {
	rc        io.ReadCloser
	w         *stream.Writer // nil if rc is not an io.Writer
	log       *slog.Logger
	rawEvents bool
	timeout   time.Duration
	q         *queue.Queue[gps.Event]
	done      chan struct{} // closed when reading stops
	closeOnce sync.Once
	closeErr  error
	sem       chan struct{} // held by the request in flight

	mu          sync.Mutex
	pending     *pending
	closed      bool
	readErr     error // why reading stopped, gps.ErrClosed after Close
	fix         gps.Fix
	hasFix      bool
	sky         gps.SkyView
	hasSky      bool
	sentences   uint64
	parseErrors uint64
	streamStats stream.Stats
}

var _ gps.Source = (*Receiver)(nil)

// New starts reading NMEA sentences from rc. The Receiver owns rc and closes it when reading stops.
// If rc is also an io.Writer, such as a serial port, Send and WriteFrame can send commands while
// reading continues. Binary frames (UBX, RTCM3) on the same connection are skipped cleanly.
func New(rc io.ReadCloser, opts ...Option) *Receiver {
	o := options{logger: slog.Default(), buffer: defaultBuffer, timeout: defaultTimeout}
	for _, opt := range opts {
		opt(&o)
	}
	r := &Receiver{
		rc:        rc,
		log:       o.logger,
		rawEvents: o.rawEvents,
		timeout:   o.timeout,
		q:         queue.New[gps.Event](o.buffer),
		done:      make(chan struct{}),
		sem:       make(chan struct{}, 1),
	}
	if w, ok := rc.(io.Writer); ok {
		r.w = stream.NewWriter(w)
	}
	go r.readLoop()
	return r
}

// Next returns the next event. See gps.Source.
func (r *Receiver) Next(ctx context.Context) (gps.Event, error) {
	return r.q.Next(ctx)
}

// Fix returns the latest fix with a position.
func (r *Receiver) Fix() (gps.Fix, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fix, r.hasFix
}

// Sky returns the latest satellite view.
func (r *Receiver) Sky() (gps.SkyView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sky, r.hasSky
}

// Stats returns the receiver's counters.
func (r *Receiver) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Stats{
		Sentences:   r.sentences,
		ParseErrors: r.parseErrors,
		Dropped:     r.q.Dropped(),
		Stream:      r.streamStats,
	}
}

// Send writes an NMEA sentence built from body, the text between '$' and '*' (such as
// "PMTK220,1000"). The checksum and line terminator are added.
func (r *Receiver) Send(ctx context.Context, body string) error {
	return r.WriteFrame(ctx, stream.AppendNMEA(nil, body))
}

// WriteFrame writes a complete frame, such as one built with stream.AppendUBX. Writes from
// concurrent callers are not interleaved.
func (r *Receiver) WriteFrame(ctx context.Context, frame []byte) error {
	if r.w == nil {
		return ErrReadOnly
	}
	return r.w.Write(ctx, frame)
}

// Close stops reading and closes the connection. Buffered events are discarded and Next returns
// gps.ErrClosed.
func (r *Receiver) Close() error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.q.Close(gps.ErrClosed, true)
	return r.closeConn()
}

// pending is the request in flight.
type pending struct {
	match func(line string) bool
	ch    chan string
}

// Request sends the sentence built from body and returns the first line, without its terminator,
// that match accepts. Lines are offered to match before parsing, so replies go-nmea cannot parse
// still match; they also go through normal processing. Requests run one at a time. Request
// returns ErrTimeout if no reply arrives within the receiver's timeout.
func (r *Receiver) Request(ctx context.Context, body string, match func(line string) bool) (string, error) {
	if r.w == nil {
		return "", ErrReadOnly
	}
	select {
	case r.sem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-r.sem }()

	p := &pending{match: match, ch: make(chan string, 1)}
	r.mu.Lock()
	r.pending = p
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.pending = nil
		r.mu.Unlock()
	}()
	if err := r.Send(ctx, body); err != nil {
		return "", err
	}
	timer := time.NewTimer(r.timeout)
	defer timer.Stop()
	select {
	case line := <-p.ch:
		return line, nil
	case <-timer.C:
		return "", fmt.Errorf("%w: %s", ErrTimeout, body)
	case <-ctx.Done():
		return "", ctx.Err()
	case <-r.done:
		r.mu.Lock()
		defer r.mu.Unlock()
		return "", r.readErr
	}
}

// dispatch offers a line to the request in flight.
func (r *Receiver) dispatch(line string) {
	r.mu.Lock()
	p := r.pending
	r.mu.Unlock()
	if p == nil || !p.match(line) {
		return
	}
	select {
	case p.ch <- line:
	default:
	}
}

func (r *Receiver) closeConn() error {
	r.closeOnce.Do(func() {
		r.closeErr = r.rc.Close()
	})
	return r.closeErr
}

func (r *Receiver) readLoop() {
	asm := NewAssembler()
	fr := stream.NewReader(r.rc)
	for {
		f, err := fr.Next()
		r.mu.Lock()
		r.streamStats = fr.Stats()
		r.mu.Unlock()
		if err != nil {
			for _, ev := range asm.Finish() {
				r.push(ev)
			}
			r.q.Close(err, false)
			r.mu.Lock()
			if r.closed {
				err = gps.ErrClosed
			}
			r.readErr = err
			r.mu.Unlock()
			close(r.done)
			if err := r.closeConn(); err != nil {
				r.log.Debug("Failed to close NMEA connection", slog.Any("error", err))
			}
			return
		}
		if f.Protocol != stream.NMEA {
			if r.rawEvents {
				r.q.Push(gps.RawEvent{Message: f.Clone()})
			}
			continue
		}
		line := f.Sentence()
		r.dispatch(line)
		s, err := asm.Parse(line)
		if err != nil {
			r.mu.Lock()
			r.parseErrors++
			r.mu.Unlock()
			r.log.Debug("Failed to parse NMEA sentence", slog.String("line", line), slog.Any("error", err))
			continue
		}
		r.mu.Lock()
		r.sentences++
		r.mu.Unlock()
		if r.rawEvents {
			r.q.Push(gps.RawEvent{Message: s})
		}
		for _, ev := range asm.Add(s, time.Now()) {
			r.push(ev)
		}
	}
}

func (r *Receiver) push(ev gps.Event) {
	r.mu.Lock()
	switch e := ev.(type) {
	case gps.FixEvent:
		if e.Fix.HasPosition() {
			r.fix = e.Fix
			r.hasFix = true
		}
	case gps.SkyEvent:
		r.sky = e.Sky
		r.hasSky = true
	}
	r.mu.Unlock()
	r.q.Push(ev)
}
