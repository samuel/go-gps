// Package ublox talks to u-blox receivers and u-blox-protocol clones: it reports fixes and
// satellites as a gps.Source, sends UBX requests and waits for their answers, and configures the
// receiver.
//
// Fixes come from NAV-PVT and satellite views from NAV-SAT. While a receiver does not send those,
// its NMEA output is used instead, so a receiver in its factory configuration works unchanged.
//
// Configuration picks the message set by receiver generation: generation 9 and later take
// configuration keys (CFG-VALSET), earlier ones and receivers that do not identify themselves take
// the legacy CFG messages.
package ublox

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
	"samuelks.com/gps/nmea"
	"samuelks.com/gps/stream"
	"samuelks.com/gps/ubx"
)

var (
	// ErrNAK is returned when the receiver rejects a request with ACK-NAK.
	ErrNAK = errors.New("ublox: request rejected")
	// ErrTimeout is returned when the receiver does not answer a request in time.
	ErrTimeout = errors.New("ublox: no answer from receiver")
	// ErrNoResponse is returned when the receiver acknowledges a poll without sending the polled
	// message, which some u-blox-protocol clones do.
	ErrNoResponse = errors.New("ublox: poll acknowledged without a response")
)

const (
	defaultBuffer  = 16
	defaultTimeout = time.Second
	// ackGrace is how long to wait for the ACK that follows a CFG poll response.
	ackGrace = 300 * time.Millisecond
	// minStale is the shortest time a UBX navigation message keeps NMEA fixes or views suppressed.
	minStale = 3 * time.Second
)

// Option configures a Receiver.
type Option func(*options)

type options struct {
	logger    *slog.Logger
	buffer    int
	rawEvents bool
	ubxEvents map[[2]byte]bool // nil: none; empty: all
	timeout   time.Duration
	port      int
}

// WithLogger sets the logger. The default is slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(o *options) { o.logger = l }
}

// WithBuffer sets how many events are buffered before the oldest is dropped. The default is 16.
func WithBuffer(n int) Option {
	return func(o *options) { o.buffer = max(n, 1) }
}

// WithRawEvents also delivers every message as a gps.RawEvent: a ubx.Message for UBX frames
// (ubx.Raw for types the ubx package does not model), a go-nmea Sentence for NMEA, and a
// stream.Frame for RTCM3.
func WithRawEvents() Option {
	return func(o *options) { o.rawEvents = true }
}

// WithUBXEvents delivers UBX messages, and no NMEA or other frames, as gps.RawEvents: those of
// the types given, such as &ubx.NavTimeGPS{}, or every one when none are given. It is a narrower
// WithRawEvents for programs that use a few UBX messages alongside fixes.
func WithUBXEvents(types ...ubx.Message) Option {
	return func(o *options) {
		o.ubxEvents = make(map[[2]byte]bool, len(types))
		for _, m := range types {
			o.ubxEvents[[2]byte{m.Class(), m.ID()}] = true
		}
	}
}

// WithTimeout sets how long a request waits for the receiver's answer. The default is 1 second.
func WithTimeout(d time.Duration) Option {
	return func(o *options) { o.timeout = d }
}

// WithPort sets the receiver port the connection is attached to, one of the ubx Port constants.
// Configuration keys are per port, so generation 9 and later receivers need it to change message
// rates, protocols, and the baud rate. Legacy CFG messages address the port they arrive on and
// ignore it. The default is ubx.PortUART1.
func WithPort(port int) Option {
	return func(o *options) { o.port = port }
}

// Stats are counters for a Receiver.
type Stats struct {
	UBX          uint64 // UBX messages decoded
	DecodeErrors uint64 // UBX payloads that did not decode
	Sentences    uint64 // NMEA sentences parsed
	ParseErrors  uint64 // NMEA sentences go-nmea could not parse
	Dropped      uint64 // events dropped because the reader fell behind
	Stream       stream.Stats
}

// Receiver reads UBX and NMEA from a u-blox receiver and implements gps.Source. Requests (Poll,
// Send, and the configuration methods) run one at a time while reading continues.
type Receiver struct {
	conn      io.ReadWriteCloser
	w         *stream.Writer
	log       *slog.Logger
	rawEvents bool
	ubxEvents map[[2]byte]bool
	timeout   time.Duration
	port      int
	q         *queue.Queue[gps.Event]
	done      chan struct{} // closed when reading stops
	closeOnce sync.Once
	closeErr  error
	sem       chan struct{} // held by the request in flight

	mu          sync.Mutex
	pending     *pending
	closed      bool
	readErr     error // why reading stopped, gps.ErrClosed after Close
	info        *Info
	fix         gps.Fix
	hasFix      bool
	sky         gps.SkyView
	hasSky      bool
	stats       Stats
	streamStats stream.Stats
}

var _ gps.Source = (*Receiver)(nil)

// New starts reading from conn, typically a serial port from samuelks.com/gps/serial. The
// Receiver owns conn and closes it when reading stops. SetBaud needs conn to be a Tunable.
func New(conn io.ReadWriteCloser, opts ...Option) *Receiver {
	o := options{logger: slog.Default(), buffer: defaultBuffer, timeout: defaultTimeout, port: ubx.PortUART1}
	for _, opt := range opts {
		opt(&o)
	}
	r := &Receiver{
		conn:      conn,
		w:         stream.NewWriter(conn),
		log:       o.logger,
		rawEvents: o.rawEvents,
		ubxEvents: o.ubxEvents,
		timeout:   o.timeout,
		port:      o.port,
		q:         queue.New[gps.Event](o.buffer),
		done:      make(chan struct{}),
		sem:       make(chan struct{}, 1),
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
	s := r.stats
	s.Dropped = r.q.Dropped()
	s.Stream = r.streamStats
	return s
}

// Close stops reading and closes the connection. Buffered events are discarded, Next returns
// gps.ErrClosed, and requests in flight fail.
func (r *Receiver) Close() error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.q.Close(gps.ErrClosed, true)
	return r.closeConn()
}

func (r *Receiver) closeConn() error {
	r.closeOnce.Do(func() {
		r.closeErr = r.conn.Close()
	})
	return r.closeErr
}

// Write sends msg without waiting for an answer, for messages the receiver does not acknowledge
// such as CFG-RST and RXM-PMREQ.
func (r *Receiver) Write(ctx context.Context, msg ubx.Message) error {
	frame, err := ubx.Append(nil, msg)
	if err != nil {
		return err
	}
	return r.w.Write(ctx, frame)
}

// WriteFrame writes a complete frame, such as RTCM3 corrections from an NTRIP caster. Writes from
// concurrent callers are not interleaved.
func (r *Receiver) WriteFrame(ctx context.Context, frame []byte) error {
	return r.w.Write(ctx, frame)
}

// Send sends a CFG message and waits for the receiver to acknowledge it. It returns ErrNAK if the
// receiver rejects it and ErrTimeout if no acknowledgement arrives.
func (r *Receiver) Send(ctx context.Context, msg ubx.Message) error {
	if msg.Class() != ubx.ClassCFG {
		return fmt.Errorf("ublox: %s is not acknowledged; use Write", ubx.MessageName(msg.Class(), msg.ID()))
	}
	_, err := r.request(ctx, msg, nil)
	return err
}

// Poll asks the receiver for the current value of msg's type and returns its answer, decoded.
// msg supplies the selector the protocol needs: the message key of a CfgMsg, the port of a CfgPrt,
// the protocol of a CfgInf; other fields are ignored. Poll returns ErrNAK if the receiver rejects
// the poll, ErrNoResponse if it acknowledges it twice without answering, and ErrTimeout if
// nothing arrives.
//
// An acknowledged poll is asked once more before ErrNoResponse: a UART opened in the middle of
// the receiver's output can misread the answer's first bytes until the line goes idle, while the
// ACK behind it arrives intact.
func (r *Receiver) Poll(ctx context.Context, msg ubx.Message) (ubx.Message, error) {
	m, err := r.request(ctx, ubx.Poll(msg), pollMatch(msg))
	if errors.Is(err, ErrNoResponse) {
		r.log.Debug("Poll acknowledged without an answer; asking again", slog.String("message", ubx.MessageName(msg.Class(), msg.ID())))
		m, err = r.request(ctx, ubx.Poll(msg), pollMatch(msg))
	}
	return m, err
}

// pollMatch returns whether a message answers a poll for msg.
func pollMatch(msg ubx.Message) func(ubx.Message) bool {
	cls, id := msg.Class(), msg.ID()
	return func(m ubx.Message) bool {
		if m.Class() != cls || m.ID() != id {
			return false
		}
		switch q := msg.(type) {
		case *ubx.CfgMsg:
			a, ok := m.(*ubx.CfgMsg)
			return ok && a.MsgClass == q.MsgClass && a.MsgID == q.MsgID && len(a.Rates) > 0
		case *ubx.CfgPrt:
			a, ok := m.(*ubx.CfgPrt)
			return ok && a.PortID == q.PortID
		case *ubx.CfgInf:
			a, ok := m.(*ubx.CfgInf)
			return ok && a.ProtocolID == q.ProtocolID
		}
		return true
	}
}

// pending is the request in flight. The read loop passes it the messages that may answer it.
type pending struct {
	cls, id byte
	match   func(ubx.Message) bool // nil when only an ACK answers
	ch      chan ubx.Message
}

// request sends out and waits for its answer. With match nil the answer is an ACK; otherwise it is
// the first message match accepts, followed for CFG messages by an ACK. ACKs are matched by the
// class and ID they carry, so an ACK for another message never answers a request. Requests run
// one at a time: ACKs carry no sequence number, so two requests for the same class and ID could
// not be told apart.
func (r *Receiver) request(ctx context.Context, out ubx.Message, match func(ubx.Message) bool) (ubx.Message, error) {
	frame, err := ubx.Append(nil, out)
	if err != nil {
		return nil, err
	}
	select {
	case r.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-r.sem }()

	cls, id := out.Class(), out.ID()
	name := ubx.MessageName(cls, id)
	p := &pending{cls: cls, id: id, match: match, ch: make(chan ubx.Message, 4)}
	r.mu.Lock()
	r.pending = p
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.pending = nil
		r.mu.Unlock()
	}()

	if err := r.w.Write(ctx, frame); err != nil {
		return nil, err
	}
	timer := time.NewTimer(r.timeout)
	defer timer.Stop()
	var resp ubx.Message
	var grace <-chan time.Time
	for {
		select {
		case m := <-p.ch:
			switch m.(type) {
			case *ubx.AckNak:
				return nil, fmt.Errorf("%w: %s", ErrNAK, name)
			case *ubx.AckAck:
				if match == nil || resp != nil {
					return resp, nil
				}
				return nil, fmt.Errorf("%w: %s", ErrNoResponse, name)
			default:
				resp = m
				if cls != ubx.ClassCFG {
					return resp, nil
				}
				grace = time.After(ackGrace)
			}
		case <-grace:
			return resp, nil
		case <-timer.C:
			if resp != nil {
				return resp, nil
			}
			return nil, fmt.Errorf("%w: %s", ErrTimeout, name)
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.done:
			r.mu.Lock()
			err := r.readErr
			r.mu.Unlock()
			return nil, err
		}
	}
}

// dispatch passes m to the request in flight if it may answer it.
func (r *Receiver) dispatch(m ubx.Message) {
	r.mu.Lock()
	p := r.pending
	r.mu.Unlock()
	if p == nil {
		return
	}
	switch a := m.(type) {
	case *ubx.AckAck:
		if a.ClsID != p.cls || a.MsgID != p.id {
			return
		}
	case *ubx.AckNak:
		if a.ClsID != p.cls || a.MsgID != p.id {
			return
		}
	default:
		if p.match == nil || !p.match(m) {
			return
		}
	}
	select {
	case p.ch <- m:
	default:
	}
}

func (r *Receiver) readLoop() {
	asm := nmea.NewAssembler()
	var nav navState
	fr := stream.NewReader(r.conn)
	for {
		f, err := fr.Next()
		r.mu.Lock()
		r.streamStats = fr.Stats()
		r.mu.Unlock()
		if err != nil {
			for _, ev := range nav.finish() {
				r.push(ev)
			}
			for _, ev := range asm.Finish() {
				r.pushNMEA(&nav, ev, time.Now())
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
				r.log.Debug("Failed to close u-blox connection", slog.Any("error", err))
			}
			return
		}
		now := time.Now()
		switch f.Protocol {
		case stream.UBX:
			cls, id, payload := f.UBX()
			m, err := ubx.Decode(cls, id, append([]byte(nil), payload...))
			if err != nil {
				r.mu.Lock()
				r.stats.DecodeErrors++
				r.mu.Unlock()
				r.log.Debug("Failed to decode UBX message", slog.String("message", ubx.MessageName(cls, id)), slog.Any("error", err))
				continue
			}
			r.mu.Lock()
			r.stats.UBX++
			r.mu.Unlock()
			r.dispatch(m)
			if r.rawEvents || r.ubxEvents != nil && (len(r.ubxEvents) == 0 || r.ubxEvents[[2]byte{cls, id}]) {
				r.q.Push(gps.RawEvent{Message: m})
			}
			for _, ev := range nav.add(m, now) {
				r.push(ev)
			}
		case stream.NMEA:
			line := f.Sentence()
			s, err := asm.Parse(line)
			if err != nil {
				r.mu.Lock()
				r.stats.ParseErrors++
				r.mu.Unlock()
				r.log.Debug("Failed to parse NMEA sentence", slog.String("line", line), slog.Any("error", err))
				continue
			}
			r.mu.Lock()
			r.stats.Sentences++
			r.mu.Unlock()
			if r.rawEvents {
				r.q.Push(gps.RawEvent{Message: s})
			}
			for _, ev := range asm.Add(s, now) {
				r.pushNMEA(&nav, ev, now)
			}
		default:
			if r.rawEvents {
				r.q.Push(gps.RawEvent{Message: f.Clone()})
			}
		}
	}
}

// pushNMEA delivers an event assembled from NMEA unless UBX navigation messages supply it.
func (r *Receiver) pushNMEA(nav *navState, ev gps.Event, now time.Time) {
	switch ev.(type) {
	case gps.FixEvent:
		if nav.pvtFresh(now) {
			return
		}
	case gps.SkyEvent:
		if nav.satFresh(now) {
			return
		}
	}
	r.push(ev)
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
