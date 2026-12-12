package gps

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// ErrClosed is returned by Source.Next after Close.
var ErrClosed = errors.New("gps: source closed")

// Event is something a Source reports: a FixEvent, SkyEvent, TimeEvent, or RawEvent.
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

// TimeEvent carries a time measurement for disciplining a clock.
type TimeEvent struct {
	Mark TimeMark
}

// TimeKind says what a TimeMark measures.
type TimeKind int

const (
	TimeUnknown TimeKind = iota
	// TimePPS is a pulse-per-second edge: Clock is the system clock when the edge arrived.
	TimePPS
	// TimeOffset is the system clock when the first byte of an epoch's report arrived, a
	// coarse measurement (gpsd TOFF).
	TimeOffset
	// TimePulse announces the time the receiver's next pulse will mark (u-blox TIM-TP). Clock
	// is zero: the system sees the pulse only through a PPS input.
	TimePulse
)

var timeKindNames = [...]string{"unknown", "PPS", "offset", "pulse"}

func (k TimeKind) String() string {
	if k < 0 || int(k) >= len(timeKindNames) {
		return "TimeKind(" + strconv.Itoa(int(k)) + ")"
	}
	return timeKindNames[k]
}

// TimeMark pairs a true UTC time with the system clock.
type TimeMark struct {
	Kind      TimeKind
	Device    string        // the device the measurement came from, when the source says
	Real      time.Time     // UTC time of the event
	Clock     time.Time     // system clock at the event; zero when unknown
	Precision int           // log2 seconds as in NTP, such as -20 for about 1 µs; 0 unknown
	QErr      time.Duration // pulse quantization error to correct Clock by; 0 unknown
}

func (FixEvent) event()  {}
func (SkyEvent) event()  {}
func (TimeEvent) event() {}
func (RawEvent) event()  {}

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
