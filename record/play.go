package record

import (
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"samuelks.com/serial"
)

// PlayOption configures a Player.
type PlayOption func(*Player)

// WithSpeed paces playback: 1 replays at the recorded rate, 2 twice as fast. The default, 0,
// returns the data as fast as it is read.
func WithSpeed(speed float64) PlayOption {
	return func(p *Player) { p.speed = max(speed, 0) }
}

// Player plays back the received side of a capture as a connection. It implements Port and
// net.Conn; writes are discarded, and Read returns io.EOF at the end of the capture, including
// one cut short mid-chunk.
type Player struct {
	rd     *Reader
	file   io.Closer // nil unless Open opened it
	speed  float64
	closed chan struct{}
	once   sync.Once

	readMu  sync.Mutex // held by Read
	pending []byte
	due     time.Time // when the next chunk is due, when paced

	mu       sync.Mutex
	deadline time.Time
	wake     chan struct{} // closed and replaced when the deadline changes
	mode     serial.Mode
}

var (
	_ Port     = (*Player)(nil)
	_ net.Conn = (*Player)(nil)
)

// NewPlayer plays the capture read from r.
func NewPlayer(r io.Reader, opts ...PlayOption) (*Player, error) {
	rd, err := NewReader(r)
	if err != nil {
		return nil, err
	}
	p := &Player{
		rd:     rd,
		closed: make(chan struct{}),
		wake:   make(chan struct{}),
		mode:   serial.Mode{BaudRate: rd.Meta().Baud},
	}
	for _, opt := range opts {
		opt(p)
	}
	return p, nil
}

// Open plays the capture in the named file. Closing the Player closes the file.
func Open(path string, opts ...PlayOption) (*Player, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	p, err := NewPlayer(f, opts...)
	if err != nil {
		_ = f.Close() // The format error is more useful.
		return nil, err
	}
	p.file = f
	return p, nil
}

// Meta returns the capture's description.
func (p *Player) Meta() Meta { return p.rd.Meta() }

func (p *Player) Read(b []byte) (int, error) {
	p.readMu.Lock()
	defer p.readMu.Unlock()
	for len(p.pending) == 0 {
		select {
		case <-p.closed:
			return 0, net.ErrClosed
		default:
		}
		c, err := p.rd.Next()
		if errors.Is(err, io.ErrUnexpectedEOF) {
			// A capture whose recorder was killed ends mid-chunk; play what is complete.
			err = io.EOF
		}
		if err != nil {
			return 0, err
		}
		if p.speed > 0 {
			if p.due.IsZero() {
				p.due = time.Now()
			}
			p.due = p.due.Add(time.Duration(float64(c.Delay) / p.speed))
			if err := p.waitUntil(p.due); err != nil {
				p.pending = nil
				if c.Dir == Received {
					p.pending = c.Data // not lost to the timeout
				}
				return 0, err
			}
		}
		if c.Dir == Received {
			p.pending = c.Data
		}
	}
	n := copy(b, p.pending)
	p.pending = p.pending[n:]
	return n, nil
}

// waitUntil sleeps until t, the read deadline, or Close.
func (p *Player) waitUntil(t time.Time) error {
	for {
		p.mu.Lock()
		deadline, wake := p.deadline, p.wake
		p.mu.Unlock()
		now := time.Now()
		if !deadline.IsZero() && !now.Before(deadline) {
			return os.ErrDeadlineExceeded
		}
		wait := t.Sub(now)
		if wait <= 0 {
			return nil
		}
		if !deadline.IsZero() {
			wait = min(wait, deadline.Sub(now))
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-wake:
		case <-p.closed:
			timer.Stop()
			return net.ErrClosed
		}
		timer.Stop()
	}
}

// Write discards b.
func (p *Player) Write(b []byte) (int, error) {
	select {
	case <-p.closed:
		return 0, net.ErrClosed
	default:
	}
	return len(b), nil
}

// Close stops playback.
func (p *Player) Close() error {
	var err error
	p.once.Do(func() {
		close(p.closed)
		if p.file != nil {
			err = p.file.Close()
		}
	})
	return err
}

// SetReadDeadline bounds a paced Read's wait for the next chunk.
func (p *Player) SetReadDeadline(t time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deadline = t
	close(p.wake)
	p.wake = make(chan struct{})
	return nil
}

func (p *Player) SetDeadline(t time.Time) error    { return p.SetReadDeadline(t) }
func (p *Player) SetWriteDeadline(time.Time) error { return nil }

// Mode returns the mode last set, starting with the capture's baud rate.
func (p *Player) Mode() serial.Mode {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mode
}

// SetMode records m; the capture plays the same at any rate.
func (p *Player) SetMode(m serial.Mode) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mode = m
	return nil
}

// ResetInput does nothing: dropping recorded bytes would make playback depend on timing.
func (p *Player) ResetInput() error { return nil }

func (p *Player) LocalAddr() net.Addr  { return playAddr{} }
func (p *Player) RemoteAddr() net.Addr { return playAddr{} }

type playAddr struct{}

func (playAddr) Network() string { return "record" }
func (playAddr) String() string  { return "capture" }
