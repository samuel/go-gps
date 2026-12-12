// Package nmea reads NMEA 0183 sentences from a GPS receiver and assembles them into fixes and
// satellite views. Sentences are parsed with github.com/adrianmo/go-nmea.
package nmea

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
	"samuelks.com/gps/internal/queue"
)

const defaultBuffer = 16

// Option configures a Receiver.
type Option func(*options)

type options struct {
	logger    *slog.Logger
	buffer    int
	rawEvents bool
}

// WithLogger sets the logger. The default is slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(o *options) { o.logger = l }
}

// WithBuffer sets how many events are buffered before the oldest is dropped. The default is 16.
func WithBuffer(n int) Option {
	return func(o *options) { o.buffer = max(n, 1) }
}

// WithRawEvents also delivers every parsed sentence as a gps.RawEvent holding a go-nmea Sentence.
func WithRawEvents() Option {
	return func(o *options) { o.rawEvents = true }
}

// Stats are counters for a Receiver.
type Stats struct {
	Sentences   uint64 // sentences parsed
	ParseErrors uint64 // lines that failed to parse
	Dropped     uint64 // events dropped because the reader fell behind
}

// Receiver reads NMEA sentences from a connection and implements gps.Source.
type Receiver struct {
	rc        io.ReadCloser
	log       *slog.Logger
	rawEvents bool
	parser    gonmea.SentenceParser
	q         *queue.Queue[gps.Event]
	closeOnce sync.Once
	closeErr  error

	mu          sync.Mutex
	fix         gps.Fix
	hasFix      bool
	sky         gps.SkyView
	hasSky      bool
	sentences   uint64
	parseErrors uint64
}

var _ gps.Source = (*Receiver)(nil)

// New starts reading NMEA sentences from rc. The Receiver owns rc and closes it when reading stops.
func New(rc io.ReadCloser, opts ...Option) *Receiver {
	o := options{logger: slog.Default(), buffer: defaultBuffer}
	for _, opt := range opts {
		opt(&o)
	}
	r := &Receiver{
		rc:        rc,
		log:       o.logger,
		rawEvents: o.rawEvents,
		parser: gonmea.SentenceParser{
			CustomParsers: map[string]gonmea.ParserFunc{TypeGST: parseGST},
		},
		q: queue.New[gps.Event](o.buffer),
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
	}
}

// Close stops reading and closes the connection. Buffered events are discarded and Next returns
// gps.ErrClosed.
func (r *Receiver) Close() error {
	r.q.Close(gps.ErrClosed, true)
	return r.closeConn()
}

func (r *Receiver) closeConn() error {
	r.closeOnce.Do(func() {
		r.closeErr = r.rc.Close()
	})
	return r.closeErr
}

func (r *Receiver) readLoop() {
	asm := newAssembler()
	br := bufio.NewReader(r.rc)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			for _, ev := range asm.finish() {
				r.push(ev)
			}
			r.q.Close(err, false)
			if err := r.closeConn(); err != nil {
				r.log.Debug("Failed to close NMEA connection", slog.Any("error", err))
			}
			return
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		s, err := r.parser.Parse(line)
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
		for _, ev := range asm.add(s, time.Now()) {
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
