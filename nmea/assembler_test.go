package nmea

import (
	"math"
	"testing"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
)

func sentence(body string) string {
	return "$" + body + "*" + gonmea.Checksum(body)
}

func parse(t *testing.T, body string) gonmea.Sentence {
	t.Helper()
	p := NewParser()
	s, err := p.Parse(sentence(body))
	if err != nil {
		t.Fatalf("parse %q: %v", body, err)
	}
	return s
}

// feed adds each sentence and returns the events emitted after each one.
func feed(t *testing.T, a *assembler, bodies ...string) [][]gps.Event {
	t.Helper()
	out := make([][]gps.Event, len(bodies))
	for i, b := range bodies {
		out[i] = a.add(parse(t, b), time.Unix(0, 0))
	}
	return out
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// ubloxEpoch is a u-blox 7 style burst with the given time of day.
func ubloxEpoch(hhmmss string) []string {
	return []string{
		"GPRMC," + hhmmss + ".00,A,3012.3456,N,14023.4567,W,10.0,90.0,111226,,,A",
		"GPVTG,90.0,T,,M,10.0,N,18.5,K,A",
		"GPGGA," + hhmmss + ".00,3012.3456,N,14023.4567,W,1,03,0.82,59.8,M,-25.4,M,,",
		"GPGSA,A,3,07,14,30,,,,,,,,,,1.08,0.82,0.71",
		"GPGSV,2,1,05,07,45,120,38,14,30,200,35,30,60,045,40,02,10,300,",
		"GPGSV,2,2,05,40,30,180,33",
		"GLGSV,1,1,01,70,20,090,29",
		"GPGLL,3012.3456,N,14023.4567,W," + hhmmss + ".00,A,A",
	}
}

func fixes(events []gps.Event) []gps.Fix {
	var out []gps.Fix
	for _, e := range events {
		if fe, ok := e.(gps.FixEvent); ok {
			out = append(out, fe.Fix)
		}
	}
	return out
}

func skies(events []gps.Event) []gps.SkyView {
	var out []gps.SkyView
	for _, e := range events {
		if se, ok := e.(gps.SkyEvent); ok {
			out = append(out, se.Sky)
		}
	}
	return out
}

func TestEpochAssembly(t *testing.T) {
	a := newAssembler()
	e1 := feed(t, a, ubloxEpoch("043256")...)
	for i, evs := range e1 {
		if len(fixes(evs)) != 0 {
			t.Fatalf("first epoch emitted a fix at sentence %d before its end was learned", i)
		}
	}
	if got := skies(e1[7]); len(got) != 1 {
		t.Fatalf("sky not emitted when the GSV run ended: %v", e1[7])
	}

	e2 := feed(t, a, ubloxEpoch("043257")...)
	first := fixes(e2[0])
	if len(first) != 1 {
		t.Fatalf("first epoch not emitted when the second started: %v", e2[0])
	}
	if got := fixes(e2[7]); len(got) != 1 {
		t.Fatalf("second epoch not emitted at its last sentence: %v", e2[7])
	}
	if got := skies(e2[6]); len(got) != 1 {
		t.Fatalf("sky not emitted at the last GSV group: %v", e2[6])
	}
	for i, evs := range e2[1:7] {
		if len(fixes(evs)) != 0 {
			t.Errorf("unexpected fix at sentence %d", i+1)
		}
	}

	f := first[0]
	if f.Mode != gps.Fix3D || f.Status != gps.StatusGPS {
		t.Errorf("mode/status = %s/%s", f.Mode, f.Status)
	}
	if !near(f.Lat, 30.20576) || !near(f.Lon, -140.390945) {
		t.Errorf("position = %f, %f", f.Lat, f.Lon)
	}
	if !near(f.AltMSL, 59.8) || !near(f.GeoidSep, -25.4) || !near(f.AltHAE, 34.4) {
		t.Errorf("altitude MSL/sep/HAE = %f/%f/%f", f.AltMSL, f.GeoidSep, f.AltHAE)
	}
	if !near(f.Speed, 10*1852.0/3600.0) || !near(f.Track, 90) {
		t.Errorf("speed/track = %f/%f", f.Speed, f.Track)
	}
	if !near(f.PDOP, 1.08) || !near(f.HDOP, 0.82) || !near(f.VDOP, 0.71) {
		t.Errorf("DOPs = %f/%f/%f", f.PDOP, f.HDOP, f.VDOP)
	}
	if f.NumUsed != 3 {
		t.Errorf("NumUsed = %d", f.NumUsed)
	}
	if want := time.Date(2026, 12, 11, 4, 32, 56, 0, time.UTC); !f.Time.Equal(want) {
		t.Errorf("time = %s, want %s", f.Time, want)
	}
	if !math.IsNaN(f.EPH) || !math.IsNaN(f.Climb) {
		t.Errorf("unreported fields should be NaN: eph=%f climb=%f", f.EPH, f.Climb)
	}

	sky := skies(e2[6])[0]
	if len(sky.Satellites) != 6 || sky.NumUsed() != 3 {
		t.Fatalf("sky visible/used = %d/%d", len(sky.Satellites), sky.NumUsed())
	}
	glo := sky.Satellites[5]
	if glo.System != gps.GLONASS || glo.SVID != 6 || !near(glo.SNR, 29) {
		t.Errorf("GLONASS satellite = %+v", glo)
	}
	if s := sky.Satellites[3]; s.SVID != 2 || !math.IsNaN(s.SNR) {
		t.Errorf("untracked satellite = %+v", s)
	}
}

func TestNoFixEpochsWithoutTime(t *testing.T) {
	a := newAssembler()
	epoch := []string{
		"GPRMC,,V,,,,,,,,,,N",
		"GPVTG,,,,,,,,,N",
		"GPGGA,,,,,,0,00,99.99,,,,,,",
		"GPGSA,A,1,,,,,,,,,,,,,99.99,99.99,99.99",
		"GPGLL,,,,,,V,N",
	}
	feed(t, a, epoch...)
	e2 := feed(t, a, epoch...)
	got := append(fixes(e2[0]), fixes(e2[4])...)
	if len(got) != 2 {
		t.Fatalf("got %d fixes, want 2", len(got))
	}
	for _, f := range got {
		if f.Mode != gps.FixNone || f.HasPosition() || !f.Time.IsZero() {
			t.Errorf("fix = %+v", f)
		}
	}
}

func TestMultiConstellationGSA(t *testing.T) {
	a := newAssembler()
	epoch := []string{
		"GNRMC,043256.00,A,3012.3456,N,14023.4567,W,0.0,,111226,,,A,V",
		"GNGGA,043256.00,3012.3456,N,14023.4567,W,1,04,0.70,59.8,M,-25.4,M,,",
		"GNGSA,A,3,07,14,,,,,,,,,,,1.00,0.70,0.80,1",
		"GNGSA,A,3,70,71,,,,,,,,,,,1.00,0.70,0.80,2",
		"GPGSV,1,1,02,07,45,120,38,14,30,200,35,1",
		"GLGSV,1,1,02,70,20,090,29,71,25,100,31,1",
	}
	feed(t, a, epoch...)
	e2 := feed(t, a, epoch...)
	if len(fixes(e2[3])) != 1 {
		t.Fatalf("fix not emitted at second GSA: %v", e2)
	}
	sky := skies(e2[5])
	if len(sky) != 1 {
		t.Fatalf("sky not emitted at last GSV group: %v", e2[5])
	}
	if n := sky[0].NumUsed(); n != 4 {
		t.Errorf("used = %d, want 4: %+v", n, sky[0].Satellites)
	}
	if s := sky[0].Satellites[2]; s.System != gps.GLONASS || s.SVID != 6 || s.Signal != 1 {
		t.Errorf("GLONASS satellite = %+v", s)
	}
}

func TestGSTAndZDA(t *testing.T) {
	a := newAssembler()
	epoch := func(hhmmss string) []string {
		return []string{
			"GPZDA," + hhmmss + ".00,11,12,2026,00,00",
			"GPGGA," + hhmmss + ".00,3012.3456,N,14023.4567,W,2,08,0.9,10.0,M,,M,,",
			"GPGST," + hhmmss + ".00,1.0,2.0,1.0,45.0,3.0,4.0,5.0",
		}
	}
	feed(t, a, epoch("235959")...)
	events := a.finish()
	f := fixes(events)
	if len(f) != 1 {
		t.Fatalf("finish emitted %d fixes", len(f))
	}
	got := f[0]
	if want := time.Date(2026, 12, 11, 23, 59, 59, 0, time.UTC); !got.Time.Equal(want) {
		t.Errorf("time = %s, want %s", got.Time, want)
	}
	if got.Status != gps.StatusDGPS || got.Mode != gps.Fix3D {
		t.Errorf("status/mode = %s/%s", got.Status, got.Mode)
	}
	if !near(got.EPY, 3*sigmaTo95) || !near(got.EPX, 4*sigmaTo95) || !near(got.EPV, 5*sigmaTo95) || !near(got.EPH, 5*sigmaTo95) {
		t.Errorf("errors x/y/h/v = %f/%f/%f/%f", got.EPX, got.EPY, got.EPH, got.EPV)
	}
	if !math.IsNaN(got.AltHAE) {
		t.Errorf("AltHAE = %f without geoid separation", got.AltHAE)
	}
}

func TestSatelliteID(t *testing.T) {
	tests := []struct {
		talker string
		prn    int
		sys    gps.GNSS
		svid   int
	}{
		{"GP", 7, gps.GPS, 7},
		{"GP", 46, gps.SBAS, 133},
		{"GN", 70, gps.GLONASS, 6},
		{"GL", 70, gps.GLONASS, 6},
		{"GL", 6, gps.GLONASS, 6},
		{"GA", 11, gps.Galileo, 11},
		{"GN", 311, gps.Galileo, 11},
		{"GB", 5, gps.BeiDou, 5},
		{"GN", 405, gps.BeiDou, 5},
		{"GQ", 194, gps.QZSS, 2},
		{"GN", 194, gps.QZSS, 2},
		{"GP", 131, gps.SBAS, 131},
		{"GI", 3, gps.NavIC, 3},
		{"GP", 999, gps.GNSSUnknown, 999},
	}
	for _, tt := range tests {
		sys, svid := satelliteID(tt.talker, tt.prn)
		if sys != tt.sys || svid != tt.svid {
			t.Errorf("satelliteID(%s, %d) = %s %d, want %s %d", tt.talker, tt.prn, sys, svid, tt.sys, tt.svid)
		}
	}
}

// GST from a u-blox MAX-7Q, which leaves the error ellipse empty.
func TestGSTGolden(t *testing.T) {
	p := NewParser()
	s, err := p.Parse("$GPGST,172532.00,20,,,,2.4,2.0,6.8*5F")
	if err != nil {
		t.Fatal(err)
	}
	m := s.(GST)
	if m.Time.Hour != 17 || m.Time.Second != 32 || m.RMS.Value != 20 || m.SemiMajor.Valid || m.SemiMinor.Valid ||
		m.Orientation.Valid || m.LatDeviation.Value != 2.4 || m.LonDeviation.Value != 2.0 || m.AltDeviation.Value != 6.8 {
		t.Errorf("GST = %+v", m)
	}

	a := newAssembler()
	feed(t, a,
		"GPRMC,172532.00,A,3012.3456,N,14023.4567,W,0.016,,121226,,,D",
		"GPGGA,172532.00,3012.3456,N,14023.4567,W,2,10,1.10,65.7,M,-30.0,M,,0000",
		"GPGST,172532.00,20,,,,2.4,2.0,6.8",
	)
	f := fixes(a.finish())
	if len(f) != 1 || !near(f[0].EPY, 2.4*sigmaTo95) || !near(f[0].EPX, 2.0*sigmaTo95) || !near(f[0].EPV, 6.8*sigmaTo95) {
		t.Errorf("fixes = %+v", f)
	}
}
