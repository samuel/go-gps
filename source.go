package gps

import (
	"context"
	"errors"
)

// ErrClosed is returned by Source.Next after Close.
var ErrClosed = errors.New("gps: source closed")

// Event is something a Source reports: a FixEvent, SkyEvent, or RawEvent.
type Event interface {
	event()
}

// FixEvent carries the solution for one epoch, including epochs without a fix.
type FixEvent struct {
	Fix Fix
}

// SkyEvent carries the satellites reported for one epoch.
type SkyEvent struct {
	Sky SkyView
}

// RawEvent carries a protocol message as decoded by the source, such as a go-nmea Sentence or a
// gpsd report.
type RawEvent struct {
	Message any
}

func (FixEvent) event() {}
func (SkyEvent) event() {}
func (RawEvent) event() {}

// Source is a stream of GPS events. Events are buffered; when the reader falls behind, the
// oldest are dropped.
type Source interface {
	// Next blocks until the next event or ctx is done. After the source stops it returns the
	// remaining buffered events and then the error that stopped it: ErrClosed after Close, or
	// the read error (io.EOF when the device or server closed the connection).
	Next(ctx context.Context) (Event, error)
	// Fix returns the latest fix with a position, or false if there has been none.
	Fix() (Fix, bool)
	// Sky returns the latest satellite view, or false if there has been none.
	Sky() (SkyView, bool)
	// Close stops the source and releases its connection.
	Close() error
}

// WaitFix reads events from src until a fix with a position arrives. Other events are discarded.
func WaitFix(ctx context.Context, src Source) (Fix, error) {
	for {
		ev, err := src.Next(ctx)
		if err != nil {
			return Fix{}, err
		}
		if fe, ok := ev.(FixEvent); ok && fe.Fix.HasPosition() {
			return fe.Fix, nil
		}
	}
}
