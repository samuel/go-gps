package serial

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"samuelks.com/gps/stream"
	"samuelks.com/serial"
)

// CommonBaudRates are the rates DetectBaud tries by default, most common first.
var CommonBaudRates = []int{9600, 38400, 115200, 4800, 19200, 57600, 230400, 460800, 921600}

// DefaultDetectTimeout is how long DetectBaud listens at each rate. Receivers report at least
// once a second by default.
const DefaultDetectTimeout = 1500 * time.Millisecond

// ErrNoBaud is returned when no rate produced a valid frame.
var ErrNoBaud = errors.New("serial: no baud rate produced valid data")

// TunablePort is a port whose line speed can be changed; *serial.Port implements it.
type TunablePort interface {
	io.Reader
	Mode() serial.Mode
	SetMode(serial.Mode) error
	ResetInput() error
	SetReadDeadline(time.Time) error
}

// DetectOption configures DetectBaud.
type DetectOption func(*detectOptions)

type detectOptions struct {
	rates   []int
	timeout time.Duration
}

// WithRates sets the rates to try, in order. The default is CommonBaudRates.
func WithRates(rates ...int) DetectOption {
	return func(o *detectOptions) { o.rates = rates }
}

// WithDetectTimeout sets how long to listen at each rate. The default is DefaultDetectTimeout.
func WithDetectTimeout(d time.Duration) DetectOption {
	return func(o *detectOptions) { o.timeout = d }
}

// DetectBaud finds the rate a receiver is sending at by switching p to each candidate rate and
// waiting for a frame with a valid checksum (NMEA, UBX, or RTCM3). It leaves p at the detected
// rate, or at its original rate on failure. USB receivers that ignore the line speed are
// detected at the first rate.
func DetectBaud(ctx context.Context, p TunablePort, opts ...DetectOption) (int, error) {
	o := detectOptions{rates: CommonBaudRates, timeout: DefaultDetectTimeout}
	for _, opt := range opts {
		opt(&o)
	}
	orig := p.Mode()
	defer func() {
		// Clear the deadlines left by listen.
		_ = p.SetReadDeadline(time.Time{}) // An error means the port is closed.
	}()
	for _, rate := range o.rates {
		m := orig
		m.BaudRate = rate
		if err := p.SetMode(m); err != nil {
			if errors.Is(err, serial.ErrUnsupported) || errors.Is(err, serial.ErrInvalidMode) {
				continue
			}
			return 0, fmt.Errorf("set %d baud: %w", rate, err)
		}
		if err := p.ResetInput(); err != nil {
			return 0, fmt.Errorf("reset input: %w", err)
		}
		ok, err := listen(ctx, p, o.timeout)
		if err != nil {
			if mErr := p.SetMode(orig); mErr != nil {
				err = errors.Join(err, mErr)
			}
			return 0, err
		}
		if ok {
			return rate, nil
		}
	}
	if err := p.SetMode(orig); err != nil {
		return 0, errors.Join(ErrNoBaud, err)
	}
	return 0, ErrNoBaud
}

// listen reads from p until a valid frame arrives (true), the timeout passes (false), or ctx ends
// or the port fails (error).
func listen(ctx context.Context, p TunablePort, timeout time.Duration) (bool, error) {
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := p.SetReadDeadline(deadline); err != nil {
		return false, err
	}
	stop := context.AfterFunc(ctx, func() {
		_ = p.SetReadDeadline(time.Unix(1, 0)) // An error means the port is closed.
	})
	defer stop()

	_, err := stream.NewReader(p).Next()
	switch {
	case err == nil:
		return true, nil
	case ctx.Err() != nil:
		return false, ctx.Err()
	case isTimeout(err):
		return false, nil
	}
	return false, err
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}
