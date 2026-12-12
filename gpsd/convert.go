package gpsd

import (
	"math"
	"time"

	"samuelks.com/gps"
)

func setFloat(dst *float64, v *float64) {
	if v != nil {
		*dst = *v
	}
}

// toFix converts a TPV report to a fix. DOPs and the satellite count come from sky, which may be nil.
func toFix(t *TPV, sky *Sky, received time.Time) gps.Fix {
	f := gps.NewFix()
	f.Received = received
	if t.Time != nil {
		f.Time = t.Time.UTC()
	}
	f.Mode = t.Mode
	if t.Status != nil {
		f.Status = *t.Status
	} else if f.Mode >= gps.Fix2D {
		f.Status = gps.StatusGPS
	}
	setFloat(&f.Lat, t.Lat)
	setFloat(&f.Lon, t.Lon)
	setFloat(&f.AltMSL, t.Alt)
	setFloat(&f.AltMSL, t.AltMSL)
	setFloat(&f.AltHAE, t.AltHAE)
	setFloat(&f.GeoidSep, t.GeoidSep)
	setFloat(&f.Speed, t.Speed)
	setFloat(&f.Track, t.Track)
	setFloat(&f.Climb, t.Climb)
	setFloat(&f.MagVar, t.MagVar)
	setFloat(&f.EPX, t.EPX)
	setFloat(&f.EPY, t.EPY)
	setFloat(&f.EPH, t.EPH)
	setFloat(&f.EPV, t.EPV)
	if sky != nil {
		setFloat(&f.HDOP, sky.HDop)
		setFloat(&f.VDOP, sky.VDop)
		setFloat(&f.PDOP, sky.PDop)
		if sky.USat != nil {
			f.NumUsed = *sky.USat
		} else {
			for _, s := range sky.Satellites {
				if s.Used {
					f.NumUsed++
				}
			}
		}
	}
	return f
}

func toSkyView(s *Sky) gps.SkyView {
	v := gps.SkyView{Satellites: make([]gps.Satellite, 0, len(s.Satellites))}
	if s.Time != nil {
		v.Time = s.Time.UTC()
	}
	for _, sat := range s.Satellites {
		out := gps.Satellite{
			Elevation: math.NaN(),
			Azimuth:   math.NaN(),
			SNR:       math.NaN(),
			Used:      sat.Used,
		}
		if sat.GnssID != nil && sat.SvID != nil {
			out.System = gps.GNSS(*sat.GnssID + 1)
			out.SVID = *sat.SvID
		} else {
			out.System, out.SVID = prnToSatellite(sat.PRN)
		}
		setFloat(&out.Elevation, sat.El)
		setFloat(&out.Azimuth, sat.Az)
		setFloat(&out.SNR, sat.SS)
		if sat.SigID != nil {
			out.Signal = *sat.SigID
		}
		v.Satellites = append(v.Satellites, out)
	}
	return v
}

// prnToSatellite maps gpsd's PRN numbering, used when gnssid/svid are absent.
func prnToSatellite(prn int) (gps.GNSS, int) {
	switch {
	case prn >= 1 && prn <= 63:
		return gps.GPS, prn
	case prn >= 65 && prn <= 96:
		return gps.GLONASS, prn - 64
	case prn >= 120 && prn <= 158:
		return gps.SBAS, prn
	case prn >= 193 && prn <= 202:
		return gps.QZSS, prn - 192
	case prn >= 201 && prn <= 263:
		return gps.BeiDou, prn - 200
	case prn >= 301 && prn <= 336:
		return gps.Galileo, prn - 300
	case prn >= 401 && prn <= 463:
		return gps.BeiDou, prn - 400
	}
	return gps.GNSSUnknown, prn
}

func (t timingFields) times() (rt, clock time.Time) {
	return time.Unix(int64(t.RealSec), int64(t.RealNSec)).UTC(), time.Unix(int64(t.ClockSec), int64(t.ClockNSec))
}

func toffMark(m *Toff) gps.TimeMark {
	rt, clock := m.times()
	return gps.TimeMark{Kind: gps.TimeOffset, Device: m.Device, Real: rt, Clock: clock}
}

func ppsMark(m *PPS) gps.TimeMark {
	rt, clock := m.times()
	mark := gps.TimeMark{Kind: gps.TimePPS, Device: m.Device, Real: rt, Clock: clock, Precision: int(m.Precision)}
	if m.QErr != nil {
		mark.QErr = time.Duration(*m.QErr) * time.Nanosecond / 1000 // gpsd reports picoseconds
	}
	return mark
}
