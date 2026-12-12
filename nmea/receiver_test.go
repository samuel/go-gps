package nmea

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
	"samuelks.com/gps/stream"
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
	if st.Sentences != 16 || st.ParseErrors != 0 || st.Dropped != 0 || st.Stream.Garbage != uint64(len("garbage\r\n\r\n")) {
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

func TestReceiverMixedBinary(t *testing.T) {
	ubx, err := stream.AppendUBX(nil, 0x01, 0x07, bytes.Repeat([]byte{'$', '\n'}, 46))
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	for _, s := range ubloxEpoch("043256") {
		data = append(data, sentence(s)+"\r\n"...)
		data = append(data, ubx...)
	}
	r := New(io.NopCloser(bytes.NewReader(data)), WithRawEvents(), WithBuffer(64))
	events, _ := drain(t, r)
	if n := len(fixes(events)); n != 1 {
		t.Errorf("got %d fixes, want 1", n)
	}
	var frames int
	for _, e := range events {
		if re, ok := e.(gps.RawEvent); ok {
			if f, ok := re.Message.(stream.Frame); ok && f.Protocol == stream.UBX {
				frames++
			}
		}
	}
	if frames != 8 {
		t.Errorf("got %d UBX raw events, want 8", frames)
	}
	if st := r.Stats(); st.Sentences != 8 || st.Stream.UBX != 8 || st.Stream.Garbage != 0 {
		t.Errorf("Stats = %+v", st)
	}
}

type rwPipe struct {
	*io.PipeReader
	mu  sync.Mutex
	out bytes.Buffer
}

func (p *rwPipe) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.Write(b)
}

func TestReceiverSend(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close() //nolint:errcheck // Pipe close never fails.
	conn := &rwPipe{PipeReader: pr}
	r := New(conn)
	defer r.Close() //nolint:errcheck // Pipe close never fails.

	if err := r.Send(t.Context(), "PMTK220,1000"); err != nil {
		t.Fatal(err)
	}
	conn.mu.Lock()
	got := conn.out.String()
	conn.mu.Unlock()
	if want := sentence("PMTK220,1000") + "\r\n"; got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}

	ro := New(io.NopCloser(strings.NewReader("")))
	if err := ro.Send(t.Context(), "PMTK220,1000"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("Send on read-only = %v, want ErrReadOnly", err)
	}
}
