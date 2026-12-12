package nmea

import (
	"bufio"
	"errors"
	"io"
	"math"
	"net"
	"strings"
	"testing"
	"time"
)

// Examples from the u-blox NMEA protocol description.
func TestPUBX(t *testing.T) {
	p := NewParser()
	s, err := p.Parse(sentence("PUBX,00,081350.00,4717.113210,N,00833.915187,E,546.589,G3,2.1,2.0,0.007,77.52,0.007,,0.92,1.19,0.77,9,0,0"))
	if err != nil {
		t.Fatal(err)
	}
	pos, ok := s.(PUBXPosition)
	if !ok {
		t.Fatalf("parsed %T", s)
	}
	if math.Abs(pos.Latitude-47.2852202) > 1e-6 || math.Abs(pos.Longitude-8.5652531) > 1e-6 ||
		pos.NavStat != "G3" || pos.HAcc != 2.1 || pos.NumSV != 9 || !math.IsNaN(pos.AgeC) || pos.Time.Hour != 8 {
		t.Errorf("PUBX,00 = %+v", pos)
	}

	s, err = p.Parse(sentence("PUBX,03,3,23,-,,,45,010,29,U,067,31,42,025,10,e,195,33,46,026"))
	if err != nil {
		t.Fatal(err)
	}
	sats := s.(PUBXSatellites).Satellites
	if len(sats) != 3 || sats[0].Azimuth != -1 || sats[0].CNO != 45 || sats[1].Status != "U" || sats[1].Elev != 31 || sats[2].Lock != 26 {
		t.Errorf("PUBX,03 = %+v", sats)
	}
	if _, err := p.Parse(sentence("PUBX,03,4,23,-,,,45,010")); err == nil {
		t.Error("PUBX,03 accepted a short satellite list")
	}

	s, err = p.Parse(sentence("PUBX,04,073731.00,091202,113851.00,1196,15D,1930035,-2660.664,43,"))
	if err != nil {
		t.Fatal(err)
	}
	tm := s.(PUBXTime)
	if tm.LeapSeconds != 15 || !tm.LeapDefault || tm.Week != 1196 || tm.ClockBias != 1930035 || tm.Date.YY != 2 {
		t.Errorf("PUBX,04 = %+v", tm)
	}

	if _, err := p.Parse(sentence("PUBX,99,1")); err == nil {
		t.Error("parsed an unknown PUBX message")
	}
}

func TestPUBXCommands(t *testing.T) {
	if got := PUBXPoll(0); got != "PUBX,00" {
		t.Errorf("PUBXPoll = %q", got)
	}
	if got := PUBXRates("GSV", [5]int{0, 1, 0, 1, 0}); got != "PUBX,40,GSV,0,1,0,1,0,0" {
		t.Errorf("PUBXRates = %q", got)
	}
	if got := PUBXPort(1, PUBXProtoUBX|PUBXProtoNMEA, PUBXProtoNMEA, 9600, false); got != "PUBX,41,1,0003,0002,9600,0" {
		t.Errorf("PUBXPort = %q", got)
	}
}

func TestRequest(t *testing.T) {
	host, dev := net.Pipe()
	r := New(host, WithTimeout(300*time.Millisecond))
	t.Cleanup(func() { _ = r.Close() }) // Closed below too.
	go func() {
		br := bufio.NewReader(dev)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(line, "$PUBX,00") {
				// Unrelated output first, then the answer.
				_, _ = dev.Write([]byte(sentence("GPGSA,A,1,,,,,,,,,,,,,99.99,99.99,99.99") + "\r\n" +
					sentence("PUBX,00,081350.00,4717.113210,N,00833.915187,E,546.589,G3,2.1,2.0,0.007,77.52,0.007,,0.92,1.19,0.77,9,0,0") + "\r\n"))
			}
		}
	}()
	line, err := r.Request(t.Context(), PUBXPoll(0), func(l string) bool { return strings.HasPrefix(l, "$PUBX,00,") })
	if err != nil || !strings.HasPrefix(line, "$PUBX,00,081350.00") {
		t.Errorf("Request = %q, %v", line, err)
	}
	if _, err := r.Request(t.Context(), "PUBX,04", func(l string) bool { return strings.HasPrefix(l, "$PUBX,04,") }); !errors.Is(err, ErrTimeout) {
		t.Errorf("unanswered Request = %v, want ErrTimeout", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := New(io.NopCloser(strings.NewReader(""))).Request(t.Context(), "PUBX,00", nil); !errors.Is(err, ErrReadOnly) {
		t.Errorf("Request on a read-only connection = %v", err)
	}
}

// Answers to PUBX polls from a u-blox MAX-7Q (RAK2245).
func TestPUBXGolden(t *testing.T) {
	p := NewParser()
	s, err := p.Parse("$PUBX,00,171339.00,3012.34560,N,14023.45670,W,27.174,D3,3.0,4.9,0.052,306.08,-0.043,,0.79,1.22,0.74,11,0,0*5A")
	if err != nil {
		t.Fatal(err)
	}
	pos := s.(PUBXPosition)
	if pos.AltRef != 27.174 || pos.NavStat != "D3" || pos.HAcc != 3.0 || pos.VAcc != 4.9 || pos.SOG != 0.052 ||
		pos.COG != 306.08 || pos.VVel != -0.043 || !math.IsNaN(pos.AgeC) || pos.HDOP != 0.79 || pos.VDOP != 1.22 ||
		pos.TDOP != 0.74 || pos.NumSV != 11 || math.Abs(pos.Latitude-30.205760) > 1e-6 {
		t.Errorf("PUBX,00 = %+v", pos)
	}

	s, err = p.Parse("$PUBX,03,16,3,U,172,09,36,064,4,U,110,50,19,000,5,-,332,-2,,000,6,e,255,-1,,000,7,U,297,60,34,064,8,U,122,23,23,000,9,U,039,82,27,001,11,-,284,01,,000,14,U,211,10,26,000,16,U,046,28,38,064,21,U,314,22,27,019,27,U,083,22,30,064,30,U,272,30,27,064,131,-,171,46,,000,133,U,191,46,35,019,135,-,184,46,28,000*2B")
	if err != nil {
		t.Fatal(err)
	}
	sats := s.(PUBXSatellites).Satellites
	if len(sats) != 16 {
		t.Fatalf("%d satellites", len(sats))
	}
	if s := sats[0]; s.SVID != 3 || s.Status != "U" || s.Azimuth != 172 || s.Elev != 9 || s.CNO != 36 || s.Lock != 64 {
		t.Errorf("satellite 0 = %+v", s)
	}
	if s := sats[2]; s.Elev != -2 || s.Status != "-" {
		t.Errorf("satellite 2 = %+v", s)
	}
	if s := sats[3]; s.Status != "e" || s.SVID != 6 {
		t.Errorf("satellite 3 = %+v", s)
	}
	if s := sats[15]; s.SVID != 135 || s.CNO != 28 {
		t.Errorf("satellite 15 = %+v", s)
	}

	s, err = p.Parse("$PUBX,04,171342.00,121226,580422.00,2448,18,-384130,-436.078,21*15")
	if err != nil {
		t.Fatal(err)
	}
	tm := s.(PUBXTime)
	if tm.TOW != 580422 || tm.Week != 2448 || tm.LeapSeconds != 18 || tm.LeapDefault || tm.ClockBias != -384130 ||
		tm.ClockDrift != -436.078 || tm.Granularity != 21 || tm.Time.Hour != 17 || tm.Date.YY != 26 {
		t.Errorf("PUBX,04 = %+v", tm)
	}
}
