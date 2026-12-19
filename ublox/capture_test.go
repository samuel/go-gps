package ublox

import (
	"math"
	"testing"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/record"
	"samuelks.com/gps/ubx"
)

// captureBuffer holds every event of a capture, which plays back faster than tests read it.
const captureBuffer = 4096

// The uConsole module sends NAV-SOL, NAV-POSECEF, NAV-VELECEF, NAV-TIMEGPS, and NAV-DOP but no
// NAV-PVT or NAV-SAT, so fixes and sky views come from its NMEA output.
func TestCaptureUConsoleSerial(t *testing.T) {
	p, err := record.Open("../testdata/uconsole-serial.rec")
	if err != nil {
		t.Fatal(err)
	}
	r := newReceiver(t, p, WithBuffer(captureBuffer), WithRawEvents())
	var fixes, skies int
	names := map[string]int{}
	for _, ev := range drain(t, r) {
		switch e := ev.(type) {
		case gps.FixEvent:
			if !e.Fix.HasPosition() {
				t.Fatalf("fix without position: %+v", e.Fix)
			}
			fixes++
		case gps.SkyEvent:
			skies++
		case gps.RawEvent:
			if m, ok := e.Message.(ubx.Message); ok {
				names[ubx.MessageName(m.Class(), m.ID())]++
			}
		}
	}
	if fixes != 20 || skies != 20 {
		t.Errorf("got %d fixes and %d sky views, want 20 and 20", fixes, skies)
	}
	for _, name := range []string{"NAV-SOL", "NAV-POSECEF", "NAV-VELECEF", "NAV-TIMEGPS", "NAV-DOP"} {
		if names[name] == 0 {
			t.Errorf("no %s in the capture: %v", name, names)
		}
	}
	if names["NAV-PVT"] != 0 || names["NAV-SAT"] != 0 {
		t.Errorf("unexpected NAV-PVT or NAV-SAT: %v", names)
	}
	if st := r.Stats(); st.DecodeErrors != 0 || st.Stream.ChecksumErrors != 0 || st.Dropped != 0 {
		t.Errorf("Stats = %+v", st)
	}
}

// The RAK2245's MAX-7Q in the state a LoRa packet forwarder leaves it: NMEA plus NAV-TIMEGPS. A
// forwarder syncs the concentrator clock on each NAV-TIMEGPS after a valid fix.
func TestCaptureRAK2245NMEA(t *testing.T) {
	p, err := record.Open("../testdata/rak2245-nmea.rec")
	if err != nil {
		t.Fatal(err)
	}
	r := newReceiver(t, p, WithBuffer(captureBuffer), WithUBXEvents(&ubx.NavTimeGPS{}))
	var fixes, syncs int
	var last gps.Fix
	for _, ev := range drain(t, r) {
		switch e := ev.(type) {
		case gps.FixEvent:
			fixes++
			last = e.Fix
		case gps.RawEvent:
			m, ok := e.Message.(*ubx.NavTimeGPS)
			if !ok {
				t.Fatalf("raw event %T, want only NAV-TIMEGPS", e.Message)
			}
			utc, ok := m.UTC()
			if !ok || m.Week != 2448 || m.LeapS != 18 {
				t.Fatalf("NAV-TIMEGPS = %+v", m)
			}
			if last.Mode < gps.Fix3D || last.Time.IsZero() {
				continue
			}
			// NAV-TIMEGPS opens its epoch, so the latest fix is the previous second's.
			if d := utc.Sub(last.Time); d < time.Second || d > time.Second+time.Millisecond {
				t.Errorf("NAV-TIMEGPS %v is %v after the fix at %v", utc, d, last.Time)
			}
			syncs++
		}
	}
	if fixes < 15 || syncs < 14 {
		t.Errorf("got %d fixes and %d syncs", fixes, syncs)
	}
	if st := r.Stats(); st.DecodeErrors != 0 || st.Stream.ChecksumErrors != 0 || st.Dropped != 0 {
		t.Errorf("Stats = %+v", st)
	}
}

// The MAX-7Q with NAV-PVT, NAV-DOP, and TIM-TP enabled. It sends NAV-DOP after NAV-PVT, and TIM-TP
// on GPS time.
func TestCaptureRAK2245UBX(t *testing.T) {
	p, err := record.Open("../testdata/rak2245-ubx.rec")
	if err != nil {
		t.Fatal(err)
	}
	r := newReceiver(t, p, WithBuffer(captureBuffer))
	var fixes, withDOP, pulses int
	var last gps.Fix
	for _, ev := range drain(t, r) {
		switch e := ev.(type) {
		case gps.FixEvent:
			f := e.Fix
			if f.Mode != gps.Fix3D || f.Status != gps.StatusDGPS || math.IsNaN(f.EPH) {
				t.Errorf("fix = %+v", f)
			}
			fixes++
			if !math.IsNaN(f.HDOP) {
				withDOP++
			}
			last = f
		case gps.TimeEvent:
			m := e.Mark
			if m.Kind != gps.TimePulse || m.Real.Nanosecond() != 0 {
				t.Errorf("mark = %+v", m)
			}
			// TIM-TP announces the pulse after the epoch whose fix follows it.
			if !last.Time.IsZero() {
				if d := m.Real.Sub(last.Time); d < time.Second || d > 2*time.Second {
					t.Errorf("pulse %v is %v after the fix at %v", m.Real, d, last.Time)
				}
			}
			pulses++
		}
	}
	if fixes < 10 || withDOP < fixes-1 || pulses < 10 {
		t.Errorf("got %d fixes, %d with HDOP, %d pulses", fixes, withDOP, pulses)
	}
	if st := r.Stats(); st.DecodeErrors != 0 || st.Stream.ChecksumErrors != 0 || st.Dropped != 0 {
		t.Errorf("Stats = %+v", st)
	}
}
