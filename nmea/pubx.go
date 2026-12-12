package nmea

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	gonmea "github.com/adrianmo/go-nmea"
)

// TypePUBX is the go-nmea sentence type of u-blox proprietary $PUBX sentences: go-nmea splits a
// proprietary prefix into the talker "P" and the type "UBX". The first field selects the message.
const TypePUBX = "UBX"

// NewParser returns a go-nmea parser that also parses GST and the u-blox PUBX sentences.
func NewParser() gonmea.SentenceParser {
	return gonmea.SentenceParser{
		CustomParsers: map[string]gonmea.ParserFunc{
			TypeGST:  parseGST,
			TypePUBX: parsePUBX,
		},
	}
}

// PUBXPosition is $PUBX,00: the u-blox position report.
type PUBXPosition struct {
	gonmea.BaseSentence
	Time      gonmea.Time
	Latitude  float64 // degrees, positive north
	Longitude float64 // degrees, positive east
	AltRef    float64 // meters above the user datum ellipsoid
	NavStat   string  // NF, DR, G2, G3, D2, D3, RK (dead reckoning and GNSS), or TT (time only)
	HAcc      float64 // horizontal accuracy estimate, meters
	VAcc      float64 // vertical accuracy estimate, meters
	SOG       float64 // speed over ground, km/h
	COG       float64 // course over ground, degrees
	VVel      float64 // vertical velocity, m/s, positive down
	AgeC      float64 // age of differential corrections, seconds; NaN if none
	HDOP      float64
	VDOP      float64
	TDOP      float64
	NumSV     int64 // satellites used in the solution
}

// PUBXSatellite is one satellite in a $PUBX,03 report.
type PUBXSatellite struct {
	SVID    int64  // u-blox NMEA numbering
	Status  string // "-" not used, "U" used, "e" ephemeris available but not used
	Azimuth int64  // degrees, -1 if unknown
	Elev    int64  // degrees, -1 if unknown
	CNO     int64  // dB-Hz
	Lock    int64  // carrier lock time, seconds
}

// PUBXSatellites is $PUBX,03: the satellites the receiver tracks.
type PUBXSatellites struct {
	gonmea.BaseSentence
	Satellites []PUBXSatellite
}

// PUBXTime is $PUBX,04: time of day and clock information.
type PUBXTime struct {
	gonmea.BaseSentence
	Time        gonmea.Time
	Date        gonmea.Date
	TOW         float64 // UTC time of week, seconds
	Week        int64   // UTC week number
	LeapSeconds int64   // GPS-UTC
	LeapDefault bool    // LeapSeconds is the firmware default, not yet received from the satellites
	ClockBias   int64   // receiver clock bias, ns
	ClockDrift  float64 // receiver clock drift, ns/s
	Granularity int64   // time pulse granularity, ns
}

func parsePUBX(s gonmea.BaseSentence) (gonmea.Sentence, error) {
	if len(s.Fields) == 0 {
		return nil, errors.New("nmea: PUBX without a message ID")
	}
	p := gonmea.NewParser(s)
	switch s.Fields[0] {
	case "00":
		m := PUBXPosition{
			BaseSentence: s,
			Time:         p.Time(1, "time"),
			Latitude:     p.LatLong(2, 3, "latitude"),
			Longitude:    p.LatLong(4, 5, "longitude"),
			AltRef:       p.Float64(6, "altitude"),
			NavStat:      p.String(7, "navigation status"),
			HAcc:         p.Float64(8, "horizontal accuracy"),
			VAcc:         p.Float64(9, "vertical accuracy"),
			SOG:          p.Float64(10, "speed"),
			COG:          p.Float64(11, "course"),
			VVel:         p.Float64(12, "vertical velocity"),
			AgeC:         optFloat(p, s, 13, "correction age"),
			HDOP:         p.Float64(14, "HDOP"),
			VDOP:         p.Float64(15, "VDOP"),
			TDOP:         p.Float64(16, "TDOP"),
			NumSV:        p.Int64(17, "satellites"),
		}
		return m, p.Err()
	case "03":
		n := p.Int64(1, "satellite count")
		if err := p.Err(); err != nil {
			return nil, err
		}
		if int(n)*6+2 > len(s.Fields) {
			return nil, fmt.Errorf("nmea: PUBX,03 lists %d satellites in %d fields", n, len(s.Fields))
		}
		m := PUBXSatellites{BaseSentence: s, Satellites: make([]PUBXSatellite, 0, n)}
		for i := range int(n) {
			f := 2 + 6*i
			m.Satellites = append(m.Satellites, PUBXSatellite{
				SVID:    p.Int64(f, "satellite"),
				Status:  p.String(f+1, "status"),
				Azimuth: optInt(p, s, f+2, "azimuth"),
				Elev:    optInt(p, s, f+3, "elevation"),
				CNO:     p.Int64(f+4, "C/N0"),
				Lock:    p.Int64(f+5, "lock time"),
			})
		}
		return m, p.Err()
	case "04":
		m := PUBXTime{
			BaseSentence: s,
			Time:         p.Time(1, "time"),
			Date:         p.Date(2, "date"),
			TOW:          p.Float64(3, "time of week"),
			Week:         p.Int64(4, "week"),
			ClockBias:    p.Int64(6, "clock bias"),
			ClockDrift:   p.Float64(7, "clock drift"),
			Granularity:  p.Int64(8, "granularity"),
		}
		if len(s.Fields) > 5 {
			leap := s.Fields[5]
			m.LeapDefault = strings.HasSuffix(leap, "D")
			v, err := strconv.ParseInt(strings.TrimSuffix(leap, "D"), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("nmea: PUBX,04 leap seconds %q: %w", leap, err)
			}
			m.LeapSeconds = v
		}
		return m, p.Err()
	}
	return nil, fmt.Errorf("nmea: unsupported PUBX message %q", s.Fields[0])
}

// optFloat parses a field that is empty when unknown, as NaN.
func optFloat(p *gonmea.Parser, s gonmea.BaseSentence, i int, name string) float64 {
	if i >= len(s.Fields) || s.Fields[i] == "" {
		return math.NaN()
	}
	return p.Float64(i, name)
}

// optInt parses a field that is empty when unknown, as -1.
func optInt(p *gonmea.Parser, s gonmea.BaseSentence, i int, name string) int64 {
	if i >= len(s.Fields) || s.Fields[i] == "" {
		return -1
	}
	return p.Int64(i, name)
}

// PUBXPoll returns the sentence body that polls PUBX message id (0, 3, or 4).
func PUBXPoll(id int) string {
	return fmt.Sprintf("PUBX,%02d", id)
}

// PUBXRates returns the PUBX,40 body that sets an NMEA sentence's rate on each port, in u-blox
// port order: DDC, UART1, UART2, USB, SPI. msg is the sentence type, such as "GSV".
func PUBXRates(msg string, rates [5]int) string {
	return fmt.Sprintf("PUBX,40,%s,%d,%d,%d,%d,%d,0", msg, rates[0], rates[1], rates[2], rates[3], rates[4])
}

// PUBX,41 protocol masks.
const (
	PUBXProtoUBX  = 1 << 0
	PUBXProtoNMEA = 1 << 1
	PUBXProtoRTCM = 1 << 2
)

// PUBXPort returns the PUBX,41 body that sets a port's protocols (PUBXProto masks) and baud rate.
// It is the NMEA way to reach a receiver that has UBX input turned off.
func PUBXPort(port, in, out, baud int, autobauding bool) string {
	auto := 0
	if autobauding {
		auto = 1
	}
	return fmt.Sprintf("PUBX,41,%d,%04X,%04X,%d,%d", port, in, out, baud, auto)
}
