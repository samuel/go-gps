package nmea

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/stream"
)

// Encoder builds NMEA 4.10 sentences from fixes and satellite views, so this module's sources can
// feed software that reads NMEA, gpsd among them. Each Append method appends one or more complete
// sentences, with checksum and CR LF, to dst. Unknown values become empty fields.
type Encoder struct {
	// Talker is the talker ID of the fix sentences (RMC, GGA, VTG, ZDA); "GN" when empty. GSA
	// and GSV use the talker of each constellation's satellites.
	Talker string
}

func (e Encoder) talker() string {
	if e.Talker == "" {
		return "GN"
	}
	return e.Talker
}

// fixTime rounds a fix's time to the centisecond NMEA carries.
func fixTime(f gps.Fix) time.Time {
	if f.Time.IsZero() {
		return time.Time{}
	}
	return f.Time.UTC().Round(10 * time.Millisecond)
}

func hhmmss(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return fmt.Sprintf("%02d%02d%02d.%02d", t.Hour(), t.Minute(), t.Second(), t.Nanosecond()/1e7)
}

// latLon formats a coordinate as NMEA degrees and minutes with five decimals of a minute.
func latLon(v float64, degDigits int, pos, neg string) (string, string) {
	if math.IsNaN(v) {
		return "", ""
	}
	hemi := pos
	if v < 0 {
		hemi, v = neg, -v
	}
	m := int64(math.Round(v * 60 * 1e5)) // 1e-5 minutes
	deg, rem := m/(60*1e5), m%(60*1e5)
	return fmt.Sprintf("%0*d%02d.%05d", degDigits, deg, rem/1e5, rem%1e5), hemi
}

func num(v float64, prec int) string {
	if math.IsNaN(v) {
		return ""
	}
	return strconv.FormatFloat(v, 'f', prec, 64)
}

func ggaQuality(f gps.Fix) int {
	if f.Mode < gps.Fix2D {
		return 0
	}
	switch f.Status {
	case gps.StatusDGPS:
		return 2
	case gps.StatusPY:
		return 3
	case gps.StatusRTKFixed:
		return 4
	case gps.StatusRTKFloat:
		return 5
	case gps.StatusDR:
		return 6
	case gps.StatusSimulated:
		return 8
	}
	return 1
}

// modeIndicator is the FAA mode of RMC, VTG, and GLL.
func modeIndicator(f gps.Fix) string {
	if f.Mode < gps.Fix2D {
		return "N"
	}
	switch f.Status {
	case gps.StatusDGPS:
		return "D"
	case gps.StatusRTKFixed:
		return "R"
	case gps.StatusRTKFloat:
		return "F"
	case gps.StatusDR:
		return "E"
	case gps.StatusSimulated:
		return "S"
	}
	return "A"
}

// AppendRMC appends the recommended minimum sentence.
func (e Encoder) AppendRMC(dst []byte, f gps.Fix) []byte {
	t := fixTime(f)
	status := "V"
	if f.Mode >= gps.Fix2D {
		status = "A"
	}
	lat, ns := latLon(f.Lat, 2, "N", "S")
	lon, ew := latLon(f.Lon, 3, "E", "W")
	var date string
	if !t.IsZero() {
		date = fmt.Sprintf("%02d%02d%02d", t.Day(), int(t.Month()), t.Year()%100)
	}
	magVar, magDir := "", ""
	if !math.IsNaN(f.MagVar) {
		magVar, magDir = num(math.Abs(f.MagVar), 1), "E"
		if f.MagVar < 0 {
			magDir = "W"
		}
	}
	body := fmt.Sprintf("%sRMC,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,V", e.talker(), hhmmss(t), status,
		lat, ns, lon, ew, num(f.Speed/knotsToMPS, 3), num(f.Track, 2), date, magVar, magDir, modeIndicator(f))
	return stream.AppendNMEA(dst, body)
}

// AppendGGA appends the fix data sentence.
func (e Encoder) AppendGGA(dst []byte, f gps.Fix) []byte {
	lat, ns := latLon(f.Lat, 2, "N", "S")
	lon, ew := latLon(f.Lon, 3, "E", "W")
	sep := f.GeoidSep
	if math.IsNaN(sep) && !math.IsNaN(f.AltHAE) && !math.IsNaN(f.AltMSL) {
		sep = f.AltHAE - f.AltMSL
	}
	var used string
	if f.NumUsed > 0 {
		used = fmt.Sprintf("%02d", f.NumUsed)
	}
	alt, altUnit := num(f.AltMSL, 1), ""
	if alt != "" {
		altUnit = "M"
	}
	sepStr, sepUnit := num(sep, 1), ""
	if sepStr != "" {
		sepUnit = "M"
	}
	body := fmt.Sprintf("%sGGA,%s,%s,%s,%s,%s,%d,%s,%s,%s,%s,%s,%s,,", e.talker(), hhmmss(fixTime(f)),
		lat, ns, lon, ew, ggaQuality(f), used, num(f.HDOP, 2), alt, altUnit, sepStr, sepUnit)
	return stream.AppendNMEA(dst, body)
}

// AppendVTG appends the course and speed sentence.
func (e Encoder) AppendVTG(dst []byte, f gps.Fix) []byte {
	body := fmt.Sprintf("%sVTG,%s,T,,M,%s,N,%s,K,%s", e.talker(), num(f.Track, 2),
		num(f.Speed/knotsToMPS, 3), num(f.Speed/kphToMPS, 3), modeIndicator(f))
	return stream.AppendNMEA(dst, body)
}

// AppendZDA appends the time and date sentence, nothing if the fix has no time.
func (e Encoder) AppendZDA(dst []byte, f gps.Fix) []byte {
	t := fixTime(f)
	if t.IsZero() {
		return dst
	}
	body := fmt.Sprintf("%sZDA,%s,%02d,%02d,%04d,00,00", e.talker(), hhmmss(t), t.Day(), int(t.Month()), t.Year())
	return stream.AppendNMEA(dst, body)
}

// nmeaSystem is how a constellation appears in NMEA 4.10: its GSV talker, GSA system ID, and the
// satellite number for a u-blox svId.
type nmeaSystem struct {
	talker   string
	systemID int
	number   func(svid int) int
}

var nmeaSystems = map[gps.GNSS]nmeaSystem{
	gps.GPS:     {"GP", 1, func(n int) int { return n }},
	gps.SBAS:    {"GP", 1, func(n int) int { return n }}, // PRN 120-158, the u-blox extended numbering
	gps.GLONASS: {"GL", 2, func(n int) int { return n + 64 }},
	gps.Galileo: {"GA", 3, func(n int) int { return n }},
	gps.BeiDou:  {"GB", 4, func(n int) int { return n }},
	gps.QZSS:    {"GQ", 5, func(n int) int { return n }},
	gps.NavIC:   {"GI", 6, func(n int) int { return n }},
}

// systemOrder is the order constellations are listed in.
var systemOrder = []gps.GNSS{gps.GPS, gps.SBAS, gps.GLONASS, gps.Galileo, gps.BeiDou, gps.QZSS, gps.NavIC}

// AppendGSA appends the DOP and active satellites sentences: one per constellation with
// satellites used in sky, or one without satellites if none are.
func (e Encoder) AppendGSA(dst []byte, f gps.Fix, sky gps.SkyView) []byte {
	mode := 1
	switch f.Mode {
	case gps.Fix2D:
		mode = 2
	case gps.Fix3D:
		mode = 3
	}
	dops := num(f.PDOP, 2) + "," + num(f.HDOP, 2) + "," + num(f.VDOP, 2)
	byID := map[int][]int{}
	for _, s := range sky.Satellites {
		sys, ok := nmeaSystems[s.System]
		if ok && s.Used {
			byID[sys.systemID] = append(byID[sys.systemID], sys.number(s.SVID))
		}
	}
	if len(byID) == 0 {
		body := fmt.Sprintf("%sGSA,A,%d,,,,,,,,,,,,,%s", e.talker(), mode, dops)
		return stream.AppendNMEA(dst, body)
	}
	for id := 1; id <= 6; id++ {
		nums := byID[id]
		if len(nums) == 0 {
			continue
		}
		fields := make([]string, 12)
		for i, n := range nums[:min(len(nums), 12)] {
			fields[i] = fmt.Sprintf("%02d", n)
		}
		var body strings.Builder
		fmt.Fprintf(&body, "GNGSA,A,%d", mode)
		for _, f := range fields {
			body.WriteString("," + f)
		}
		fmt.Fprintf(&body, ",%s,%d", dops, id)
		dst = stream.AppendNMEA(dst, body.String())
	}
	return dst
}

// AppendGSV appends the satellites in view, a run of GSV sentences per constellation with four
// satellites each.
func (e Encoder) AppendGSV(dst []byte, sky gps.SkyView) []byte {
	groups := map[string][]gps.Satellite{}
	var talkers []string
	for _, sys := range systemOrder {
		for _, s := range sky.Satellites {
			if s.System != sys {
				continue
			}
			t := nmeaSystems[sys].talker
			if len(groups[t]) == 0 {
				talkers = append(talkers, t)
			}
			groups[t] = append(groups[t], s)
		}
	}
	for _, t := range talkers {
		sats := groups[t]
		total := (len(sats) + 3) / 4
		for i := range total {
			var body strings.Builder
			fmt.Fprintf(&body, "%sGSV,%d,%d,%02d", t, total, i+1, len(sats))
			for _, s := range sats[4*i : min(4*i+4, len(sats))] {
				fmt.Fprintf(&body, ",%02d,%s,%s,%s", nmeaSystems[s.System].number(s.SVID),
					intField(s.Elevation, 2), intField(s.Azimuth, 3), intField(s.SNR, 2))
			}
			dst = stream.AppendNMEA(dst, body.String())
		}
	}
	return dst
}

func intField(v float64, width int) string {
	if math.IsNaN(v) {
		return ""
	}
	return fmt.Sprintf("%0*d", width, int(math.Round(v)))
}

// Writer writes events as NMEA sentences: RMC, GGA, VTG, GSA, and ZDA for each fix, using the
// latest satellite view for GSA, and GSV for each satellite view.
type Writer struct {
	Encoder
	w   io.Writer
	sky gps.SkyView
	buf []byte
}

// NewWriter returns a Writer that writes to w.
func NewWriter(w io.Writer) *Writer {
	return &Writer{w: w}
}

// WriteEvent writes the sentences for one event; raw events write nothing.
func (w *Writer) WriteEvent(ev gps.Event) error {
	b := w.buf[:0]
	switch e := ev.(type) {
	case gps.FixEvent:
		b = w.AppendRMC(b, e.Fix)
		b = w.AppendGGA(b, e.Fix)
		b = w.AppendVTG(b, e.Fix)
		b = w.AppendGSA(b, e.Fix, w.sky)
		b = w.AppendZDA(b, e.Fix)
	case gps.SkyEvent:
		w.sky = e.Sky
		b = w.AppendGSV(b, e.Sky)
	}
	w.buf = b
	if len(b) == 0 {
		return nil
	}
	_, err := w.w.Write(b)
	return err
}
