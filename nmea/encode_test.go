package nmea

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"samuelks.com/gps"
)

func testFix() gps.Fix {
	f := gps.NewFix()
	f.Time = time.Date(2026, 12, 12, 4, 32, 56, 994_000_000, time.UTC)
	f.Mode, f.Status = gps.Fix3D, gps.StatusDGPS
	f.Lat, f.Lon = 30.2057298, -140.3908873
	f.AltMSL, f.GeoidSep = 62.3, -25.4
	f.Speed, f.Track = 5.144, 90.25
	f.MagVar = -13.2
	f.HDOP, f.VDOP, f.PDOP = 0.9, 1.2, 1.5
	f.NumUsed = 9
	return f
}

func testSky() gps.SkyView {
	nan := math.NaN()
	return gps.SkyView{Satellites: []gps.Satellite{
		{System: gps.GPS, SVID: 5, Elevation: 45, Azimuth: 120, SNR: 40, Used: true},
		{System: gps.GPS, SVID: 12, Elevation: 10, Azimuth: 300, SNR: nan},
		{System: gps.SBAS, SVID: 131, Elevation: 30, Azimuth: 200, SNR: 35},
		{System: gps.GLONASS, SVID: 7, Elevation: 60, Azimuth: 15, SNR: 38, Used: true},
		{System: gps.GPS, SVID: 29, Elevation: 70, Azimuth: 40, SNR: 44, Used: true},
		{System: gps.GPS, SVID: 2, Elevation: nan, Azimuth: nan, SNR: 20},
		{System: gps.Galileo, SVID: 11, Elevation: 20, Azimuth: 90, SNR: 30, Used: true},
	}}
}

func TestEncoderSentences(t *testing.T) {
	var e Encoder
	f := testFix()
	for _, tc := range []struct {
		got  []byte
		want string
	}{
		{e.AppendRMC(nil, f), "$GNRMC,043256.99,A,3012.34379,N,14023.45324,W,9.999,90.25,121226,13.2,W,D,V"},
		{e.AppendGGA(nil, f), "$GNGGA,043256.99,3012.34379,N,14023.45324,W,2,09,0.90,62.3,M,-25.4,M,,"},
		{e.AppendVTG(nil, f), "$GNVTG,90.25,T,,M,9.999,N,18.518,K,D"},
		{e.AppendZDA(nil, f), "$GNZDA,043256.99,12,12,2026,00,00"},
		{e.AppendGSA(nil, f, gps.SkyView{}), "$GNGSA,A,3,,,,,,,,,,,,,1.50,0.90,1.20"},
	} {
		got := string(tc.got)
		if !strings.HasPrefix(got, tc.want+"*") || !strings.HasSuffix(got, "\r\n") {
			t.Errorf("got %q, want %q*hh", got, tc.want)
		}
	}
	// Coordinates that round up to a whole degree.
	if lat, ns := latLon(-0.9999999999, 2, "N", "S"); lat != "0100.00000" || ns != "S" {
		t.Errorf("latLon = %s %s", lat, ns)
	}
	none := gps.NewFix()
	none.Mode = gps.FixNone
	if got := string(e.AppendRMC(nil, none)); !strings.HasPrefix(got, "$GNRMC,,V,,,,,,,,,,N,V*") {
		t.Errorf("empty RMC = %q", got)
	}
	if got := e.AppendZDA(nil, none); len(got) != 0 {
		t.Errorf("ZDA without time = %q", got)
	}
}

func TestWriterRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	sky := testSky()
	f := testFix()
	for i := range 3 {
		if err := w.WriteEvent(gps.SkyEvent{Sky: sky}); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteEvent(gps.FixEvent{Fix: f}); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteEvent(gps.RawEvent{Message: i}); err != nil {
			t.Fatal(err)
		}
		f.Time = f.Time.Add(time.Second)
	}

	r := New(io.NopCloser(&buf))
	events, err := drain(t, r)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Next err = %v", err)
	}
	if st := r.Stats(); st.ParseErrors != 0 || st.Stream.ChecksumErrors != 0 || st.Stream.Garbage != 0 {
		t.Fatalf("Stats = %+v", st)
	}
	fs, ss := fixes(events), skies(events)
	if len(fs) != 3 || len(ss) < 2 {
		t.Fatalf("got %d fixes and %d sky views", len(fs), len(ss))
	}
	want := testFix()
	got := fs[0]
	for _, c := range []struct {
		name      string
		got, want float64
		tol       float64
	}{
		{"lat", got.Lat, want.Lat, 1e-7}, {"lon", got.Lon, want.Lon, 1e-7},
		{"altMSL", got.AltMSL, want.AltMSL, 1e-9}, {"geoid", got.GeoidSep, want.GeoidSep, 1e-9},
		{"speed", got.Speed, want.Speed, 1e-3}, {"track", got.Track, want.Track, 1e-9},
		{"magvar", got.MagVar, want.MagVar, 1e-9},
		{"hdop", got.HDOP, want.HDOP, 1e-9}, {"vdop", got.VDOP, want.VDOP, 1e-9}, {"pdop", got.PDOP, want.PDOP, 1e-9},
	} {
		if math.Abs(c.got-c.want) > c.tol {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
	if got.Mode != gps.Fix3D || got.Status != gps.StatusDGPS || got.NumUsed != 9 ||
		!got.Time.Equal(time.Date(2026, 12, 12, 4, 32, 56, 990_000_000, time.UTC)) {
		t.Errorf("fix = %+v", got)
	}

	view := ss[len(ss)-1]
	type key struct {
		sys  gps.GNSS
		svid int
	}
	byKey := map[key]gps.Satellite{}
	for _, s := range view.Satellites {
		byKey[key{s.System, s.SVID}] = s
	}
	for _, s := range sky.Satellites {
		g, ok := byKey[key{s.System, s.SVID}]
		if !ok {
			t.Errorf("lost %v %d", s.System, s.SVID)
			continue
		}
		if g.Used != s.Used || !sameFloat(g.SNR, s.SNR) || !sameFloat(g.Elevation, s.Elevation) || !sameFloat(g.Azimuth, s.Azimuth) {
			t.Errorf("%v %d = %+v, want %+v", s.System, s.SVID, g, s)
		}
	}
}

func sameFloat(a, b float64) bool {
	return a == b || math.IsNaN(a) && math.IsNaN(b)
}
