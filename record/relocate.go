package record

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"samuelks.com/gps/stream"
)

// Relocate copies a capture from src to dst, moving every reported position so that the first
// one lands at lat, lon (degrees) while the movement between fixes is kept. It rewrites NMEA
// GGA, GLL, GNS, RMC, and PUBX,00, UBX NAV-PVT, NAV-POSLLH, HNR-PVT, NAV-SOL, and NAV-POSECEF,
// and gpsd lat, lon, and ECEF fields, with fresh checksums; altitudes are kept. Meta.Start is
// stored in UTC. Use it to publish a capture without the place it was made.
//
// Satellite azimuths and elevations, geoid separation, and magnetic variation are left as
// received; with the capture times they still locate the receiver to a region.
func Relocate(dst io.Writer, src io.Reader, lat, lon float64) error {
	rd, err := NewReader(src)
	if err != nil {
		return err
	}
	meta := rd.Meta()
	var chunks []Chunk
	var rx []byte
	var bounds [][2]int // received chunks' spans in rx
	for {
		c, err := rd.Next()
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break // a truncated last record is dropped, as Player does
		}
		if err != nil {
			return err
		}
		chunks = append(chunks, c)
		if c.Dir == Received {
			bounds = append(bounds, [2]int{len(rx), len(rx) + len(c.Data)})
			rx = append(rx, c.Data...)
		}
	}

	m := &mover{target: [2]float64{lat, lon}}
	var edits []edit
	if meta.Source == SourceGPSD {
		edits, err = m.lineEdits(rx)
	} else {
		edits, err = m.frameEdits(rx)
	}
	if err != nil {
		return err
	}
	out := applyEdits(rx, edits)

	w, err := NewRecorder(dst, meta)
	if err != nil {
		return err
	}
	var carry time.Duration
	i := 0
	for _, c := range chunks {
		c.Delay += carry
		carry = 0
		if c.Dir == Received {
			b := bounds[i]
			i++
			c.Data = out[mapOffset(edits, b[0]):mapOffset(edits, b[1])]
			if len(c.Data) == 0 {
				carry = c.Delay
				continue
			}
		}
		if err := w.WriteChunk(c); err != nil {
			return err
		}
	}
	return w.Close()
}

// edit replaces rx[start:end].
type edit struct {
	start, end int
	data       []byte
}

func applyEdits(rx []byte, edits []edit) []byte {
	out := make([]byte, 0, len(rx))
	last := 0
	for _, e := range edits {
		out = append(out, rx[last:e.start]...)
		out = append(out, e.data...)
		last = e.end
	}
	return append(out, rx[last:]...)
}

// mapOffset maps an offset in the original bytes to the rewritten ones. Inside a frame that kept
// its length the offset is kept, so chunk timing is unchanged; inside one that changed length it
// maps to the frame's end, so the frame lands in one chunk.
func mapOffset(edits []edit, off int) int {
	delta := 0
	for _, e := range edits {
		switch {
		case e.end <= off:
			delta += len(e.data) - (e.end - e.start)
		case e.start < off && len(e.data) == e.end-e.start:
			return off + delta
		case e.start < off:
			return e.start + delta + len(e.data)
		default:
			return off + delta
		}
	}
	return off + delta
}

// mover shifts positions by the offset that takes the first one to the target.
type mover struct {
	target [2]float64
	shift  [2]float64
	set    bool
}

func (m *mover) move(lat, lon float64) (float64, float64) {
	if !m.set {
		m.shift = [2]float64{m.target[0] - lat, m.target[1] - lon}
		m.set = true
	}
	lat, lon = lat+m.shift[0], lon+m.shift[1]
	lat = math.Max(-90, math.Min(90, lat))
	lon = math.Mod(lon+540, 360) - 180
	return lat, lon
}

func (m *mover) moveECEF(x, y, z float64) (float64, float64, float64) {
	lat, lon, h := ecefToLLH(x, y, z)
	lat, lon = m.move(lat, lon)
	return llhToECEF(lat, lon, h)
}

// frameEdits rewrites the NMEA and UBX frames of a serial capture.
func (m *mover) frameEdits(rx []byte) ([]edit, error) {
	var edits []edit
	fr := stream.NewReader(bytes.NewReader(rx))
	cursor := 0
	for {
		f, err := fr.Next()
		if errors.Is(err, io.EOF) {
			return edits, nil
		}
		if err != nil {
			return nil, err
		}
		i := bytes.Index(rx[cursor:], f.Data)
		if i < 0 {
			return nil, errors.New("record: frame not found in capture")
		}
		start := cursor + i
		cursor = start + len(f.Data)
		var data []byte
		switch f.Protocol {
		case stream.NMEA:
			data = m.nmea(f.Sentence())
		case stream.UBX:
			data, err = m.ubx(f.UBX())
			if err != nil {
				return nil, err
			}
		}
		if data != nil {
			edits = append(edits, edit{start, cursor, data})
		}
	}
}

// lineEdits rewrites the JSON reports, and any NMEA, of a gpsd capture.
func (m *mover) lineEdits(rx []byte) ([]edit, error) {
	var edits []edit
	for start := 0; start < len(rx); {
		end := bytes.IndexByte(rx[start:], '\n')
		if end < 0 {
			end = len(rx)
		} else {
			end += start + 1
		}
		line := strings.TrimRight(string(rx[start:end]), "\r\n")
		var data []byte
		switch {
		case strings.HasPrefix(line, "{"):
			if s := m.json(line); s != line {
				data = []byte(s + string(rx[start+len(line):end]))
			}
		case strings.HasPrefix(line, "$"):
			data = m.nmea(line)
		}
		if data != nil {
			edits = append(edits, edit{start, end, data})
		}
		start = end
	}
	return edits, nil
}

// nmeaPositions gives the latitude and longitude field indexes of the sentences that carry one,
// counting the address as field 0.
var nmeaPositions = map[string][2]int{"GGA": {2, 4}, "GLL": {1, 3}, "GNS": {2, 4}, "RMC": {3, 5}}

// nmea returns the rewritten frame for a sentence with a position, or nil.
func (m *mover) nmea(sentence string) []byte {
	body := strings.TrimPrefix(sentence, "$")
	if i := strings.LastIndexByte(body, '*'); i >= 0 {
		body = body[:i]
	}
	f := strings.Split(body, ",")
	var idx [2]int
	var ok bool
	switch {
	case f[0] == "PUBX" && len(f) > 1 && f[1] == "00":
		idx, ok = [2]int{3, 5}, true
	case len(f[0]) == 5:
		idx, ok = nmeaPositions[f[0][2:]]
	}
	if !ok || len(f) <= idx[1]+1 || f[idx[0]] == "" || f[idx[1]] == "" {
		return nil
	}
	lat, err1 := parseNMEACoord(f[idx[0]], f[idx[0]+1], 2)
	lon, err2 := parseNMEACoord(f[idx[1]], f[idx[1]+1], 3)
	if err1 != nil || err2 != nil {
		return nil
	}
	lat, lon = m.move(lat, lon)
	f[idx[0]], f[idx[0]+1] = formatNMEACoord(lat, f[idx[0]], 2, "N", "S")
	f[idx[1]], f[idx[1]+1] = formatNMEACoord(lon, f[idx[1]], 3, "E", "W")
	return stream.AppendNMEA(nil, strings.Join(f, ","))
}

func parseNMEACoord(v, hemi string, degDigits int) (float64, error) {
	if len(v) < degDigits {
		return 0, errors.New("short coordinate")
	}
	deg, err := strconv.ParseFloat(v[:degDigits], 64)
	if err != nil {
		return 0, err
	}
	min, err := strconv.ParseFloat(v[degDigits:], 64)
	if err != nil {
		return 0, err
	}
	d := deg + min/60
	if hemi == "S" || hemi == "W" {
		d = -d
	}
	return d, nil
}

// formatNMEACoord formats d like the field it replaces, with as many decimals of a minute.
func formatNMEACoord(d float64, like string, degDigits int, pos, neg string) (string, string) {
	decimals := 0
	if i := strings.IndexByte(like, '.'); i >= 0 {
		decimals = len(like) - i - 1
	}
	hemi := pos
	if d < 0 {
		hemi, d = neg, -d
	}
	scale := math.Pow(10, float64(decimals))
	units := int64(math.Round(d * 60 * scale)) // minutes in the last decimal
	deg, rem := units/int64(60*scale), units%int64(60*scale)
	width := 2 // minutes: two digits, then the point and decimals
	if decimals > 0 {
		width = 3 + decimals
	}
	return fmt.Sprintf("%0*d%0*.*f", degDigits, deg, width, decimals, float64(rem)/scale), hemi
}

// UBX messages with a position, and where it is.
const (
	llhPos = iota
	ecefPos
)

var ubxPositions = map[[2]byte]struct {
	kind int
	off  int // lon then lat (1e-7 degrees), or X, Y, Z (cm)
	size int
}{
	{0x01, 0x07}: {llhPos, 24, 32},  // NAV-PVT
	{0x01, 0x02}: {llhPos, 4, 12},   // NAV-POSLLH
	{0x28, 0x00}: {llhPos, 20, 28},  // HNR-PVT
	{0x01, 0x06}: {ecefPos, 12, 24}, // NAV-SOL
	{0x01, 0x01}: {ecefPos, 4, 16},  // NAV-POSECEF
}

// ubx returns the rewritten frame for a message with a position, or nil.
func (m *mover) ubx(cls, id byte, payload []byte) ([]byte, error) {
	p, ok := ubxPositions[[2]byte{cls, id}]
	if !ok || len(payload) < p.size {
		return nil, nil
	}
	b := append([]byte(nil), payload...)
	get := func(off int) float64 { return float64(int32(binary.LittleEndian.Uint32(b[off:]))) }
	put := func(off int, v float64) { binary.LittleEndian.PutUint32(b[off:], uint32(int32(math.Round(v)))) }
	switch p.kind {
	case llhPos:
		lon, lat := get(p.off)*1e-7, get(p.off+4)*1e-7
		if lat == 0 && lon == 0 {
			return nil, nil // no fix yet
		}
		lat, lon = m.move(lat, lon)
		put(p.off, lon*1e7)
		put(p.off+4, lat*1e7)
	case ecefPos:
		x, y, z := get(p.off)/100, get(p.off+4)/100, get(p.off+8)/100
		if x == 0 && y == 0 && z == 0 {
			return nil, nil
		}
		x, y, z = m.moveECEF(x, y, z)
		put(p.off, x*100)
		put(p.off+4, y*100)
		put(p.off+8, z*100)
	}
	return stream.AppendUBX(nil, cls, id, b)
}

var (
	jsonLatLon = regexp.MustCompile(`"(lat|lon)":(-?[0-9]+(?:\.[0-9]+)?)`)
	jsonECEF   = regexp.MustCompile(`"ecef([xyz])":(-?[0-9]+(?:\.[0-9]+)?)`)
)

// json rewrites the positions of one gpsd report, keeping each number's decimals.
func (m *mover) json(line string) string {
	vals := map[string]string{}
	for _, g := range jsonLatLon.FindAllStringSubmatch(line, -1) {
		vals[g[1]] = g[2]
	}
	if vals["lat"] != "" && vals["lon"] != "" {
		lat, _ := strconv.ParseFloat(vals["lat"], 64)
		lon, _ := strconv.ParseFloat(vals["lon"], 64)
		lat, lon = m.move(lat, lon)
		moved := map[string]float64{"lat": lat, "lon": lon}
		line = jsonLatLon.ReplaceAllStringFunc(line, func(s string) string {
			g := jsonLatLon.FindStringSubmatch(s)
			return fmt.Sprintf(`"%s":%s`, g[1], formatLike(moved[g[1]], g[2]))
		})
	}
	ecef := map[string]string{}
	for _, g := range jsonECEF.FindAllStringSubmatch(line, -1) {
		ecef[g[1]] = g[2]
	}
	if len(ecef) == 3 {
		x, _ := strconv.ParseFloat(ecef["x"], 64)
		y, _ := strconv.ParseFloat(ecef["y"], 64)
		z, _ := strconv.ParseFloat(ecef["z"], 64)
		x, y, z = m.moveECEF(x, y, z)
		moved := map[string]float64{"x": x, "y": y, "z": z}
		line = jsonECEF.ReplaceAllStringFunc(line, func(s string) string {
			g := jsonECEF.FindStringSubmatch(s)
			return fmt.Sprintf(`"ecef%s":%s`, g[1], formatLike(moved[g[1]], g[2]))
		})
	}
	return line
}

func formatLike(v float64, like string) string {
	decimals := 0
	if i := strings.IndexByte(like, '.'); i >= 0 {
		decimals = len(like) - i - 1
	}
	return strconv.FormatFloat(v, 'f', decimals, 64)
}

// WGS84
const (
	wgsA  = 6378137.0
	wgsF  = 1 / 298.257223563
	wgsE2 = wgsF * (2 - wgsF)
)

func llhToECEF(lat, lon, h float64) (x, y, z float64) {
	phi, lam := lat*math.Pi/180, lon*math.Pi/180
	n := wgsA / math.Sqrt(1-wgsE2*math.Sin(phi)*math.Sin(phi))
	return (n + h) * math.Cos(phi) * math.Cos(lam), (n + h) * math.Cos(phi) * math.Sin(lam), (n*(1-wgsE2) + h) * math.Sin(phi)
}

func ecefToLLH(x, y, z float64) (lat, lon, h float64) {
	p := math.Hypot(x, y)
	lon = math.Atan2(y, x)
	phi := math.Atan2(z, p*(1-wgsE2))
	for range 6 {
		n := wgsA / math.Sqrt(1-wgsE2*math.Sin(phi)*math.Sin(phi))
		h = p/math.Cos(phi) - n
		phi = math.Atan2(z, p*(1-wgsE2*n/(n+h)))
	}
	n := wgsA / math.Sqrt(1-wgsE2*math.Sin(phi)*math.Sin(phi))
	h = p/math.Cos(phi) - n
	return phi * 180 / math.Pi, lon * 180 / math.Pi, h
}
