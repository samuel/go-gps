package ublox

import (
	"testing"

	"samuelks.com/gps"
	"samuelks.com/gps/record"
	"samuelks.com/gps/ubx"
)

// The uConsole module sends NAV-SOL, NAV-POSECEF, NAV-VELECEF, NAV-TIMEGPS, and NAV-DOP but no
// NAV-PVT or NAV-SAT, so fixes and sky views come from its NMEA output.
func TestCaptureUConsoleSerial(t *testing.T) {
	p, err := record.Open("../testdata/uconsole-serial.rec")
	if err != nil {
		t.Fatal(err)
	}
	r := newReceiver(t, p, WithRawEvents())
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
	if st := r.Stats(); st.DecodeErrors != 0 || st.Stream.ChecksumErrors != 0 {
		t.Errorf("Stats = %+v", st)
	}
}
