// Package gps defines the data model shared by GPS sources: fixes, satellites, and the events a
// source delivers. Implementations live in the nmea (serial NMEA receivers) and gpsd packages.
//
// Units are degrees for angles and positions, meters for distances, meters per second for speeds,
// and UTC for times. Floating-point fields are NaN when the source did not report them.
package gps

import (
	"math"
	"strconv"
	"time"
)

// FixMode is the dimension of a position fix. Values match gpsd's TPV mode.
type FixMode int

const (
	FixUnknown FixMode = iota // mode not reported
	FixNone                   // no fix
	Fix2D                     // latitude and longitude
	Fix3D                     // latitude, longitude, and altitude
)

func (m FixMode) String() string {
	switch m {
	case FixUnknown:
		return "unknown"
	case FixNone:
		return "no fix"
	case Fix2D:
		return "2D"
	case Fix3D:
		return "3D"
	}
	return "FixMode(" + strconv.Itoa(int(m)) + ")"
}

// FixStatus is the kind of solution behind a fix. Values match gpsd's TPV status.
type FixStatus int

const (
	StatusUnknown   FixStatus = iota // status not reported
	StatusGPS                        // standalone GNSS
	StatusDGPS                       // differential corrections (SBAS or DGPS)
	StatusRTKFixed                   // RTK with fixed integer ambiguities
	StatusRTKFloat                   // RTK with float ambiguities
	StatusDR                         // dead reckoning
	StatusGNSSDR                     // GNSS combined with dead reckoning
	StatusTimeOnly                   // surveyed-in time mode
	StatusSimulated                  // simulator
	StatusPY                         // P(Y) code
)

func (s FixStatus) String() string {
	switch s {
	case StatusUnknown:
		return "unknown"
	case StatusGPS:
		return "GPS"
	case StatusDGPS:
		return "DGPS"
	case StatusRTKFixed:
		return "RTK fixed"
	case StatusRTKFloat:
		return "RTK float"
	case StatusDR:
		return "DR"
	case StatusGNSSDR:
		return "GNSS+DR"
	case StatusTimeOnly:
		return "time only"
	case StatusSimulated:
		return "simulated"
	case StatusPY:
		return "P(Y)"
	}
	return "FixStatus(" + strconv.Itoa(int(s)) + ")"
}

// GNSS is a satellite constellation. Values are the u-blox and gpsd gnssId plus one, so the zero
// value is unknown.
type GNSS int

const (
	GNSSUnknown GNSS = iota
	GPS
	SBAS
	Galileo
	BeiDou
	IMES
	QZSS
	GLONASS
	NavIC
)

func (g GNSS) String() string {
	switch g {
	case GNSSUnknown:
		return "unknown"
	case GPS:
		return "GPS"
	case SBAS:
		return "SBAS"
	case Galileo:
		return "Galileo"
	case BeiDou:
		return "BeiDou"
	case IMES:
		return "IMES"
	case QZSS:
		return "QZSS"
	case GLONASS:
		return "GLONASS"
	case NavIC:
		return "NavIC"
	}
	return "GNSS(" + strconv.Itoa(int(g)) + ")"
}

// Fix is a navigation solution for one measurement epoch.
type Fix struct {
	// Time is the receiver's UTC time of the fix, zero if unknown.
	Time time.Time
	// Received is the local time the fix was assembled.
	Received time.Time
	Mode     FixMode
	Status   FixStatus

	Lat      float64 // degrees, positive north
	Lon      float64 // degrees, positive east
	AltMSL   float64 // meters above mean sea level
	AltHAE   float64 // meters above the WGS84 ellipsoid
	GeoidSep float64 // geoid height above the ellipsoid, meters
	Speed    float64 // meters per second over ground
	Track    float64 // course over ground, degrees true
	Climb    float64 // vertical speed, meters per second, positive up
	MagVar   float64 // magnetic variation, degrees, positive east

	HDOP float64
	VDOP float64
	PDOP float64

	// Estimated errors in meters at 95% confidence.
	EPX float64 // longitude
	EPY float64 // latitude
	EPH float64 // horizontal
	EPV float64 // vertical

	// NumUsed is the number of satellites used in the solution, 0 if unknown.
	NumUsed int
}

// NewFix returns a fix with every measurement unknown.
func NewFix() Fix {
	nan := math.NaN()
	return Fix{
		Lat: nan, Lon: nan, AltMSL: nan, AltHAE: nan, GeoidSep: nan,
		Speed: nan, Track: nan, Climb: nan, MagVar: nan,
		HDOP: nan, VDOP: nan, PDOP: nan,
		EPX: nan, EPY: nan, EPH: nan, EPV: nan,
	}
}

// HasPosition reports whether the fix has a latitude and longitude.
func (f Fix) HasPosition() bool {
	return f.Mode >= Fix2D && !math.IsNaN(f.Lat) && !math.IsNaN(f.Lon)
}

// Satellite is one tracked or visible satellite signal.
type Satellite struct {
	System GNSS
	// SVID is the satellite number within its constellation (u-blox svId numbering: SBAS uses
	// its PRN, 120-158).
	SVID      int
	Elevation float64 // degrees above the horizon, NaN if unknown
	Azimuth   float64 // degrees true, NaN if unknown
	SNR       float64 // carrier to noise density, dB-Hz, NaN if not tracked
	Used      bool    // used in the current solution
	// Signal is the source-specific signal identifier, 0 if unknown.
	Signal int
}

// SkyView is the set of satellites the receiver reports for one epoch.
type SkyView struct {
	// Time is the receiver's UTC time, zero if unknown.
	Time       time.Time
	Satellites []Satellite
}

// NumUsed returns the number of satellites used in the solution.
func (s SkyView) NumUsed() int {
	var n int
	for _, sat := range s.Satellites {
		if sat.Used {
			n++
		}
	}
	return n
}
