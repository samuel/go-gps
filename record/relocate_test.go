package record

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"samuelks.com/gps/stream"
	"samuelks.com/gps/ubx"
)

// The place the synthetic captures are made, and where they move to.
const (
	fromLat, fromLon = -33.85678, 151.21530
	toLat, toLon     = 30.0, -140.0
)

func mustUBX(t *testing.T, m ubx.Message) []byte {
	t.Helper()
	b, err := ubx.Append(nil, m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ecef(lat, lon, h float64) (int32, int32, int32) {
	x, y, z := llhToECEF(lat, lon, h)
	return int32(math.Round(x * 100)), int32(math.Round(y * 100)), int32(math.Round(z * 100))
}

// relocated writes chunks as a capture, relocates it, and returns the result's meta and
// chunks.
func relocated(t *testing.T, meta Meta, chunks []Chunk) (Meta, []Chunk) {
	t.Helper()
	var in, out bytes.Buffer
	w, err := NewRecorder(&in, meta)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chunks {
		if err := w.WriteChunk(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Relocate(&out, &in, toLat, toLon); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(&out)
	if err != nil {
		t.Fatal(err)
	}
	var got []Chunk
	for {
		c, err := r.Next()
		if errors.Is(err, io.EOF) {
			return r.Meta(), got
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, c)
	}
}

func received(chunks []Chunk) []byte {
	var b []byte
	for _, c := range chunks {
		if c.Dir == Received {
			b = append(b, c.Data...)
		}
	}
	return b
}

func TestRelocateSerial(t *testing.T) {
	// The second epoch is 0.001 degrees north and east of the first.
	x1, y1, z1 := ecef(fromLat, fromLon, 50)
	x2, y2, z2 := ecef(fromLat+0.001, fromLon+0.001, 50)
	var data []byte
	data = append(data, "\x00\xffgarbage"...)
	data = stream.AppendNMEA(data, "GPGGA,043256.00,3351.4068,S,15112.9180,E,1,08,0.9,50.0,M,20.0,M,,")
	data = stream.AppendNMEA(data, "GPRMC,043256.00,A,3351.40680,S,15112.91800,E,0.0,,121226,,,A")
	data = stream.AppendNMEA(data, "GPGLL,3351.4068,S,15112.9180,E,043256.00,A,A")
	data = stream.AppendNMEA(data, "PUBX,00,043256.00,3351.40680,S,15112.91800,E,50.0,G3,2.1,2.0,0.0,0.0,0.0,,0.9,1.2,0.7,9,0,0")
	data = append(data, mustUBX(t, &ubx.NavPvt{ITOW: 1, Lat: int32(fromLat * 1e7), Lon: int32(fromLon * 1e7), Height: 50000})...)
	data = append(data, mustUBX(t, &ubx.NavPvt{ITOW: 2, Lat: int32((fromLat + 0.001) * 1e7), Lon: int32((fromLon + 0.001) * 1e7)})...)
	sol := make([]byte, 52)
	for i, v := range []int32{x1, y1, z1} {
		putI32(sol, 12+4*i, v)
	}
	sol2 := make([]byte, 20)
	for i, v := range []int32{x2, y2, z2} {
		putI32(sol2, 4+4*i, v)
	}
	data, _ = stream.AppendUBX(data, ubx.ClassNAV, ubx.MsgNavSol, sol)
	data, _ = stream.AppendUBX(data, ubx.ClassNAV, ubx.MsgNavPosecef, sol2)
	data = stream.AppendNMEA(data, "GPGSV,1,1,01,05,45,120,40") // no position: kept as is

	// Split the stream into small chunks so frames straddle them, with a command in between.
	start := time.Date(2026, 12, 12, 1, 2, 3, 0, time.FixedZone("PST", -8*3600))
	var chunks []Chunk
	for i := 0; i < len(data); i += 13 {
		chunks = append(chunks, Chunk{Dir: Received, Delay: time.Millisecond, Data: data[i:min(i+13, len(data))]})
		if i == 26 {
			chunks = append(chunks, Chunk{Dir: Sent, Delay: time.Millisecond, Data: []byte("poll")})
		}
	}
	meta, got := relocated(t, Meta{Source: SourceSerial, Device: "/dev/ttyX", Start: start}, chunks)

	if meta.Start.Location() != time.UTC || !meta.Start.Equal(start) {
		t.Errorf("Start = %v", meta.Start)
	}
	var total time.Duration
	for _, c := range got {
		total += c.Delay
		if c.Dir == Sent && string(c.Data) != "poll" {
			t.Errorf("sent chunk = %q", c.Data)
		}
	}
	if want := time.Duration(len(chunks)) * time.Millisecond; total != want {
		t.Errorf("total delay = %v, want %v", total, want)
	}

	rx := received(got)
	for _, s := range []string{"3351.", "15112.", ",S,", ",E,"} {
		if bytes.Contains(rx, []byte(s)) {
			t.Errorf("relocated capture still contains %q", s)
		}
	}
	fr := stream.NewReader(bytes.NewReader(rx))
	var nmeaFixes, ubxFixes int
	for {
		f, err := fr.Next()
		if err != nil {
			break
		}
		switch f.Protocol {
		case stream.NMEA:
			fields := strings.Split(strings.SplitN(f.Sentence(), "*", 2)[0], ",")
			var i int
			switch fields[0] {
			case "$GPGGA":
				i = 2
			case "$GPRMC", "$PUBX":
				i = 3
			case "$GPGLL":
				i = 1
			default:
				if fields[0] != "$GPGSV" || f.Sentence() != "$GPGSV,1,1,01,05,45,120,40*4B" {
					t.Errorf("sentence %q", f.Sentence())
				}
				continue
			}
			lat, _ := parseNMEACoord(fields[i], fields[i+1], 2)
			lon, _ := parseNMEACoord(fields[i+2], fields[i+3], 3)
			if math.Abs(lat-toLat) > 1e-5 || math.Abs(lon-toLon) > 1e-5 {
				t.Errorf("%s at %v, %v", fields[0], lat, lon)
			}
			nmeaFixes++
		case stream.UBX:
			cls, id, payload := f.UBX()
			m, err := ubx.Decode(cls, id, payload)
			if err != nil {
				t.Fatal(err)
			}
			var lat, lon float64
			var epoch int
			switch m := m.(type) {
			case *ubx.NavPvt:
				lat, lon, epoch = float64(m.Lat)*1e-7, float64(m.Lon)*1e-7, int(m.ITOW)
			case *ubx.Raw:
				off, e := 12, 1
				if id == ubx.MsgNavPosecef {
					off, e = 4, 2
				}
				lat, lon, _ = ecefToLLH(float64(getI32(m.Payload, off))/100, float64(getI32(m.Payload, off+4))/100, float64(getI32(m.Payload, off+8))/100)
				epoch = e
			}
			want := 0.001 * float64(epoch-1)
			if math.Abs(lat-(toLat+want)) > 1e-6 || math.Abs(lon-(toLon+want)) > 1e-6 {
				t.Errorf("%s epoch %d at %v, %v", ubx.MessageName(cls, id), epoch, lat, lon)
			}
			ubxFixes++
		}
	}
	if st := fr.Stats(); st.ChecksumErrors != 0 || nmeaFixes != 4 || ubxFixes != 4 {
		t.Errorf("stats %+v, %d NMEA and %d UBX positions", st, nmeaFixes, ubxFixes)
	}
}

func TestRelocateGPSD(t *testing.T) {
	x, y, z := llhToECEF(fromLat, fromLon, 50)
	tpv := `{"class":"TPV","mode":3,"lat":` + strconv.FormatFloat(fromLat, 'f', 9, 64) +
		`,"lon":` + strconv.FormatFloat(fromLon, 'f', 9, 64) + `,"alt":50.0,"ecefx":` +
		strconv.FormatFloat(x, 'f', 2, 64) + `,"ecefy":` + strconv.FormatFloat(y, 'f', 2, 64) +
		`,"ecefz":` + strconv.FormatFloat(z, 'f', 2, 64) + `,"ecefvx":0.01}` + "\r\n"
	data := `{"class":"VERSION","release":"3.25"}` + "\r\n" + tpv + `{"class":"SKY","hdop":0.9}` + "\r\n"
	chunks := []Chunk{
		{Dir: Sent, Data: []byte(`?WATCH={"enable":true};`)},
		{Dir: Received, Delay: time.Millisecond, Data: []byte(data[:60])},
		{Dir: Received, Delay: time.Millisecond, Data: []byte(data[60:])},
	}
	_, got := relocated(t, Meta{Source: SourceGPSD}, chunks)
	rx := string(received(got))
	if strings.Contains(rx, "151.2") || strings.Contains(rx, "-33.8") {
		t.Errorf("relocated capture still has the position: %s", rx)
	}
	lines := strings.Split(rx, "\r\n")
	if len(lines) != 4 || lines[0] != `{"class":"VERSION","release":"3.25"}` || lines[2] != `{"class":"SKY","hdop":0.9}` {
		t.Fatalf("lines = %q", lines)
	}
	if !strings.Contains(lines[1], `"lat":30.000000000,"lon":-140.000000000,"alt":50.0,`) || !strings.Contains(lines[1], `"ecefvx":0.01}`) {
		t.Errorf("TPV = %s", lines[1])
	}
	var e [3]float64
	for i, k := range []string{"ecefx", "ecefy", "ecefz"} {
		v, _, _ := strings.Cut(strings.SplitN(lines[1], `"`+k+`":`, 2)[1], ",")
		e[i], _ = strconv.ParseFloat(v, 64)
	}
	if lat, lon, h := ecefToLLH(e[0], e[1], e[2]); math.Abs(lat-toLat) > 1e-6 || math.Abs(lon-toLon) > 1e-6 || math.Abs(h-50) > 0.05 {
		t.Errorf("ECEF at %v, %v, %v", lat, lon, h)
	}
}

func TestECEFRoundTrip(t *testing.T) {
	for _, p := range [][3]float64{{0, 0, 0}, {fromLat, fromLon, 50}, {89.9, -179.9, 8000}, {-45, 90, -30}} {
		x, y, z := llhToECEF(p[0], p[1], p[2])
		lat, lon, h := ecefToLLH(x, y, z)
		if math.Abs(lat-p[0]) > 1e-9 || math.Abs(lon-p[1]) > 1e-9 || math.Abs(h-p[2]) > 1e-4 {
			t.Errorf("%v -> %v %v %v", p, lat, lon, h)
		}
	}
}

func putI32(b []byte, off int, v int32) {
	b[off], b[off+1], b[off+2], b[off+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
}

func getI32(b []byte, off int) int32 {
	return int32(uint32(b[off]) | uint32(b[off+1])<<8 | uint32(b[off+2])<<16 | uint32(b[off+3])<<24)
}
