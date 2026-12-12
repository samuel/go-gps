package gps

import (
	"errors"
	"io"
	"math"
	"testing"
	"time"

	nmea "github.com/adrianmo/go-nmea"
)

type pipeConn struct {
	*io.PipeReader
}

func (pipeConn) Write(p []byte) (int, error) { return len(p), nil }

func newPipeDevice(t *testing.T) (*Device, *io.PipeWriter) {
	t.Helper()
	pr, pw := io.Pipe()
	d := New(pipeConn{pr})
	t.Cleanup(func() {
		_ = d.Close()  // Already closed by most tests.
		_ = pw.Close() // Unblocks any pending write.
	})
	return d, pw
}

func sentence(body string) string {
	return "$" + body + "*" + nmea.Checksum(body) + "\r\n"
}

// write is safe to call from other goroutines.
func write(t *testing.T, w io.Writer, bodies ...string) {
	t.Helper()
	for _, b := range bodies {
		if _, err := io.WriteString(w, sentence(b)); err != nil {
			t.Error(err)
			return
		}
	}
}

func recv(t *testing.T, d *Device) nmea.Sentence {
	t.Helper()
	select {
	case s, ok := <-d.Chan():
		if !ok {
			t.Fatalf("channel closed: %v", d.Err())
		}
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for sentence")
	}
	return nil
}

const (
	validRMC   = "GPRMC,043256.00,A,3012.3456,N,14023.4567,W,10.0,90.0,111226,,,A"
	validGGA   = "GPGGA,043256.00,3012.3456,N,14023.4567,W,1,11,0.82,59.8,M,-25.4,M,,"
	invalidRMC = "GPRMC,,V,,,,,,,,,,N"
	invalidGGA = "GPGGA,,,,,,0,00,99.99,,,,,,"
	invalidGLL = "GPGLL,,,,,,V,N"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-5 }

func TestStateUpdatesWhileDraining(t *testing.T) {
	d, pw := newPipeDevice(t)
	go write(t, pw, validRMC, validGGA)
	recv(t, d)
	recv(t, d)

	st := d.State()
	if !near(st.Latitude, 30.20576) || !near(st.Longitude, -140.390945) {
		t.Errorf("position = %f, %f", st.Latitude, st.Longitude)
	}
	if !near(st.Altitude, 59.8) {
		t.Errorf("altitude = %f", st.Altitude)
	}
	if !near(st.Speed, 10*1852.0/3600.0) {
		t.Errorf("speed = %f m/s", st.Speed)
	}
	if !near(st.Course, 90) {
		t.Errorf("course = %f", st.Course)
	}
	if want := time.Date(2026, 12, 11, 4, 32, 56, 0, time.UTC); !st.Time.Equal(want) {
		t.Errorf("time = %s, want %s", st.Time, want)
	}
	if st.UpdateTime.IsZero() {
		t.Error("UpdateTime not set")
	}
}

func TestInvalidFixesIgnored(t *testing.T) {
	d, pw := newPipeDevice(t)
	go write(t, pw, validRMC, invalidRMC, invalidGGA, invalidGLL)
	for range 4 {
		recv(t, d)
	}
	st := d.State()
	if !near(st.Latitude, 30.20576) || !near(st.Longitude, -140.390945) {
		t.Errorf("position overwritten: %f, %f", st.Latitude, st.Longitude)
	}
}

func TestDropsOldestWhenFull(t *testing.T) {
	d, pw := newPipeDevice(t)
	const n = 20
	for i := range n {
		// The minute field identifies each sentence.
		write(t, pw, "GPGLL,3012.3456,N,14023.4567,W,04"+twoDigits(i)+"56.00,A,A")
	}
	_ = pw.Close() // A pipe writer close never fails.

	// Wait for the read loop to finish before draining so drops are deterministic.
	deadline := time.Now().Add(5 * time.Second)
	for d.Err() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	var got []int
	for s := range d.Chan() {
		got = append(got, s.(nmea.GLL).Time.Minute)
	}
	if len(got) != cap(d.ch) {
		t.Fatalf("got %d sentences, want %d", len(got), cap(d.ch))
	}
	for i, m := range got {
		if want := n - cap(d.ch) + i; m != want {
			t.Errorf("sentence %d minute = %d, want %d", i, m, want)
		}
	}
	if err := d.Err(); !errors.Is(err, io.EOF) {
		t.Errorf("Err = %v, want EOF", err)
	}
}

func TestCloseStopsReading(t *testing.T) {
	d, pw := newPipeDevice(t)
	go func() {
		for {
			if _, err := io.WriteString(pw, sentence(validRMC)); err != nil {
				return
			}
		}
	}()
	recv(t, d)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	for range d.Chan() {
	}
	if err := d.Err(); err != nil {
		t.Errorf("Err after Close = %v, want nil", err)
	}
}

func TestParseErrorsSkipped(t *testing.T) {
	d, pw := newPipeDevice(t)
	go func() {
		_, _ = io.WriteString(pw, "garbage\r\n\r\n$GPRMC,bad*00\r\n") // Failure shows up as a test timeout.
		write(t, pw, validRMC)
	}()
	if s := recv(t, d); s.DataType() != nmea.TypeRMC {
		t.Errorf("got %s, want RMC", s.DataType())
	}
}

func twoDigits(i int) string {
	return string([]byte{byte('0' + i/10), byte('0' + i%10)})
}
