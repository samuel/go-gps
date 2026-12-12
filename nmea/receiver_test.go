package nmea

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
)

func lines(bodies ...string) string {
	var b strings.Builder
	for _, body := range bodies {
		b.WriteString(sentence(body) + "\r\n")
	}
	return b.String()
}

func next(t *testing.T, r *Receiver) (gps.Event, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	return r.Next(ctx)
}

func drain(t *testing.T, r *Receiver) ([]gps.Event, error) {
	t.Helper()
	var events []gps.Event
	for {
		ev, err := next(t, r)
		if err != nil {
			return events, err
		}
		events = append(events, ev)
	}
}

func TestReceiverEOF(t *testing.T) {
	data := "garbage\r\n\r\n" + lines(ubloxEpoch("043256")...) + lines(ubloxEpoch("043257")...)
	r := New(io.NopCloser(strings.NewReader(data)))
	events, err := drain(t, r)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Next err = %v, want EOF", err)
	}
	if n := len(fixes(events)); n != 2 {
		t.Errorf("got %d fixes, want 2", n)
	}
	if n := len(skies(events)); n != 2 {
		t.Errorf("got %d sky views, want 2", n)
	}
	if f, ok := r.Fix(); !ok || !f.HasPosition() {
		t.Errorf("Fix = %+v, %v", f, ok)
	}
	if s, ok := r.Sky(); !ok || len(s.Satellites) != 6 {
		t.Errorf("Sky = %+v, %v", s, ok)
	}
	st := r.Stats()
	if st.Sentences != 16 || st.ParseErrors != 1 || st.Dropped != 0 {
		t.Errorf("Stats = %+v", st)
	}
}

func TestReceiverRawEvents(t *testing.T) {
	r := New(io.NopCloser(strings.NewReader(lines(ubloxEpoch("043256")...))), WithRawEvents(), WithBuffer(64))
	events, _ := drain(t, r)
	var raw int
	for _, e := range events {
		if re, ok := e.(gps.RawEvent); ok {
			if _, ok := re.Message.(gonmea.Sentence); !ok {
				t.Errorf("raw message is %T", re.Message)
			}
			raw++
		}
	}
	if raw != 8 {
		t.Errorf("got %d raw events, want 8", raw)
	}
}

func TestReceiverDrops(t *testing.T) {
	var data strings.Builder
	for i := range 10 {
		data.WriteString(lines(ubloxEpoch("0432" + string(rune('0'+i)) + "0")...))
	}
	r := New(io.NopCloser(strings.NewReader(data.String())), WithBuffer(2))
	// Let the reader run ahead before draining.
	deadline := time.Now().Add(5 * time.Second)
	for r.Stats().Sentences < 80 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	events, err := drain(t, r)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Next err = %v", err)
	}
	if len(events) != 2 || r.Stats().Dropped == 0 {
		t.Errorf("got %d events, %d dropped", len(events), r.Stats().Dropped)
	}
}

type pipeConn struct{ *io.PipeReader }

func TestReceiverClose(t *testing.T) {
	pr, pw := io.Pipe()
	r := New(pipeConn{pr})
	go func() {
		for {
			if _, err := io.WriteString(pw, lines(ubloxEpoch("043256")...)); err != nil {
				return
			}
		}
	}()
	if _, err := next(t, r); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := next(t, r); !errors.Is(err, gps.ErrClosed) {
		t.Fatalf("Next after Close = %v, want ErrClosed", err)
	}
}

func TestWaitFix(t *testing.T) {
	data := lines(
		"GPRMC,,V,,,,,,,,,,N",
		"GPRMC,,V,,,,,,,,,,N",
	) + lines(ubloxEpoch("043256")...)
	r := New(io.NopCloser(strings.NewReader(data)))
	f, err := gps.WaitFix(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if !f.HasPosition() {
		t.Errorf("fix = %+v", f)
	}
}
