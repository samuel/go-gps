package nmea

import (
	"errors"
	"io"
	"testing"

	"samuelks.com/gps"
	"samuelks.com/gps/record"
)

// The uConsole module's serial output after a gpsd session: NMEA GGA, GSA, GSV, and RMC mixed with
// UBX NAV messages and TXT, from the moment the port opened.
func TestCaptureUConsoleSerial(t *testing.T) {
	p, err := record.Open("../testdata/uconsole-serial.rec")
	if err != nil {
		t.Fatal(err)
	}
	r := New(p, WithBuffer(4096)) // Playback outpaces the test.
	events, err := drain(t, r)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Next err = %v, want EOF", err)
	}
	fs, ss := fixes(events), skies(events)
	if len(fs) != 20 || len(ss) != 20 {
		t.Errorf("got %d fixes and %d sky views, want 20 and 20", len(fs), len(ss))
	}
	for _, f := range fs {
		if f.Mode != gps.Fix3D || !f.HasPosition() || f.Time.IsZero() || f.NumUsed == 0 {
			t.Fatalf("fix = %+v", f)
		}
	}
	systems := map[gps.GNSS]int{}
	for _, s := range ss[len(ss)-1].Satellites {
		systems[s.System]++
	}
	if systems[gps.GPS] == 0 || systems[gps.GLONASS] == 0 {
		t.Errorf("satellites by system = %v, want GPS and GLONASS", systems)
	}
	if st := r.Stats(); st.Stream.UBX == 0 || st.Stream.ChecksumErrors != 0 || st.Dropped != 0 {
		t.Errorf("Stats = %+v", st)
	}
}
