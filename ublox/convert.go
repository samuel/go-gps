package ublox

import (
	"math"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/ubx"
)

// navState turns UBX navigation messages into events and tracks whether they arrive, so NMEA
// fixes and views are used only while they do not.
type navState struct {
	dop      *ubx.NavDop // last NAV-DOP, applied to the NAV-PVT of the same epoch
	pvtITOW  uint32
	pvtTime  time.Time // UTC time of the last NAV-PVT, for the NAV-SAT of the same epoch
	lastPVT  time.Time
	pvtEvery time.Duration
	lastSat  time.Time
	satEvery time.Duration
}

func (n *navState) add(m ubx.Message, now time.Time) []gps.Event {
	switch m := m.(type) {
	case *ubx.NavDop:
		n.dop = m
	case *ubx.NavPvt:
		n.pvtEvery, n.lastPVT = interval(n.lastPVT, now), now
		var dop *ubx.NavDop
		if n.dop != nil && n.dop.ITOW == m.ITOW {
			dop = n.dop
		}
		f := pvtFix(m, dop, now)
		n.pvtITOW, n.pvtTime = m.ITOW, f.Time
		return []gps.Event{gps.FixEvent{Fix: f}}
	case *ubx.NavSat:
		n.satEvery, n.lastSat = interval(n.lastSat, now), now
		var t time.Time
		if !n.lastPVT.IsZero() && n.pvtITOW == m.ITOW {
			t = n.pvtTime
		}
		return []gps.Event{gps.SkyEvent{Sky: satSky(m, t)}}
	case *ubx.TimTp:
		if mark, ok := pulseMark(m); ok {
			return []gps.Event{gps.TimeEvent{Mark: mark}}
		}
	}
	return nil
}

// gpsEpoch is the start of GPS week 0. TIM-TP weeks on the UTC time base count from it too.
var gpsEpoch = time.Date(1980, 1, 6, 0, 0, 0, 0, time.UTC)

// pulseMark converts a TIM-TP on the UTC time base; a GNSS time base would need the leap
// seconds, so it stays a raw message.
func pulseMark(m *ubx.TimTp) (gps.TimeMark, bool) {
	if m.Flags&ubx.TimTpTimeBaseUTC == 0 || m.Flags&ubx.TimTpUTCAvailable == 0 {
		return gps.TimeMark{}, false
	}
	sub := time.Duration(uint64(m.TowSubMS) * uint64(time.Millisecond) >> 32)
	rt := gpsEpoch.Add(time.Duration(m.Week)*7*24*time.Hour + time.Duration(m.TowMS)*time.Millisecond + sub)
	mark := gps.TimeMark{Kind: gps.TimePulse, Real: rt}
	if m.Flags&ubx.TimTpQErrInvalid == 0 {
		mark.QErr = time.Duration(m.QErr) * time.Nanosecond / 1000 // picoseconds
	}
	return mark, true
}

func interval(last, now time.Time) time.Duration {
	if last.IsZero() {
		return 0
	}
	return now.Sub(last)
}

// fresh reports whether a message last seen at last, arriving every every, is still arriving.
func fresh(last time.Time, every time.Duration, now time.Time) bool {
	return !last.IsZero() && now.Sub(last) < max(minStale, 2*every)
}

func (n *navState) pvtFresh(now time.Time) bool { return fresh(n.lastPVT, n.pvtEvery, now) }
func (n *navState) satFresh(now time.Time) bool { return fresh(n.lastSat, n.satEvery, now) }

// pvtFix converts a NAV-PVT, with the NAV-DOP of the same epoch if there is one. The receiver's
// accuracy estimates (hAcc, vAcc) become EPH and EPV as reported, as gpsd does.
func pvtFix(m *ubx.NavPvt, dop *ubx.NavDop, now time.Time) gps.Fix {
	f := gps.NewFix()
	f.Received = now
	const dateTime = ubx.PVTValidDate | ubx.PVTValidTime
	if m.Valid&dateTime == dateTime {
		f.Time = ubx.Time(m.Year, m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Nano)
	}
	f.NumUsed = int(m.NumSV)

	switch m.FixType {
	case ubx.Fix2D:
		f.Mode, f.Status = gps.Fix2D, gps.StatusGPS
	case ubx.Fix3D:
		f.Mode, f.Status = gps.Fix3D, gps.StatusGPS
	case ubx.FixDeadReckoning:
		f.Mode, f.Status = gps.Fix2D, gps.StatusDR
	case ubx.FixGNSSDR:
		f.Mode, f.Status = gps.Fix3D, gps.StatusGNSSDR
	case ubx.FixTimeOnly:
		f.Mode, f.Status = gps.FixNone, gps.StatusTimeOnly
	default:
		f.Mode = gps.FixNone
	}
	if f.Mode >= gps.Fix2D && m.Flags&ubx.PVTFlagsFixOK == 0 {
		// Outside the DOP and accuracy masks: the receiver does not vouch for the position.
		f.Mode, f.Status = gps.FixNone, gps.StatusUnknown
	}
	if f.Status == gps.StatusGPS {
		switch (m.Flags & ubx.PVTFlagsCarrSolnMask) >> 6 {
		case 1:
			f.Status = gps.StatusRTKFloat
		case 2:
			f.Status = gps.StatusRTKFixed
		default:
			if m.Flags&ubx.PVTFlagsDiffSoln != 0 {
				f.Status = gps.StatusDGPS
			}
		}
	}

	if f.Mode >= gps.Fix2D && m.Flags3&ubx.PVTFlags3InvalidLLH == 0 {
		f.Lat = float64(m.Lat) * 1e-7
		f.Lon = float64(m.Lon) * 1e-7
		f.EPH = float64(m.HAcc) / 1000
		f.Speed = float64(m.GSpeed) / 1000
		f.Track = float64(m.HeadMot) * 1e-5
	}
	if f.Mode == gps.Fix3D && m.Flags3&ubx.PVTFlags3InvalidLLH == 0 {
		f.AltHAE = float64(m.Height) / 1000
		f.AltMSL = float64(m.HMSL) / 1000
		f.GeoidSep = float64(m.Height-m.HMSL) / 1000
		f.EPV = float64(m.VAcc) / 1000
		f.Climb = -float64(m.VelD) / 1000
	}
	if m.Valid&ubx.PVTValidMag != 0 {
		f.MagVar = float64(m.MagDec) * 0.01
	}
	f.PDOP = float64(m.PDOP) * 0.01
	if dop != nil {
		f.HDOP = float64(dop.HDOP) * 0.01
		f.VDOP = float64(dop.VDOP) * 0.01
	}
	return f
}

// satSky converts a NAV-SAT. u-blox svId numbering is the model's numbering.
func satSky(m *ubx.NavSat, t time.Time) gps.SkyView {
	sky := gps.SkyView{Time: t, Satellites: make([]gps.Satellite, 0, len(m.Sats))}
	for _, s := range m.Sats {
		sat := gps.Satellite{
			SVID:      int(s.SVID),
			Elevation: math.NaN(),
			Azimuth:   math.NaN(),
			SNR:       math.NaN(),
			Used:      s.Flags&ubx.SatUsed != 0,
		}
		if s.GNSSID <= ubx.GNSSIDNavIC {
			sat.System = gps.GNSS(s.GNSSID) + 1
		}
		// Out-of-range elevation marks an unknown position.
		if s.Elev >= -90 && s.Elev <= 90 {
			sat.Elevation = float64(s.Elev)
			sat.Azimuth = float64(s.Azim)
		}
		if s.CNO > 0 {
			sat.SNR = float64(s.CNO)
		}
		sky.Satellites = append(sky.Satellites, sat)
	}
	return sky
}
