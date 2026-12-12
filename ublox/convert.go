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
	dop *ubx.NavDop // last NAV-DOP, applied to the NAV-PVT of the same epoch
	// Receivers send an epoch's messages in configuration order, so NAV-DOP may follow NAV-PVT.
	// Once it is seen to, each NAV-PVT fix is held until its NAV-DOP or a later epoch arrives.
	dopAfter bool
	held     *gps.Fix
	heldITOW uint32
	leapS    int8 // GPS-UTC from NAV-TIMEGPS, valid when hasLeap
	hasLeap  bool
	pvtITOW  uint32
	pvtTime  time.Time // UTC time of the last NAV-PVT, for the NAV-SAT of the same epoch
	lastPVT  time.Time
	pvtEvery time.Duration
	lastSat  time.Time
	satEvery time.Duration
}

func (n *navState) add(m ubx.Message, now time.Time) []gps.Event {
	var events []gps.Event
	if n.held != nil {
		if itow, ok := navITOW(m); ok && itow != n.heldITOW {
			// The epoch ended without its NAV-DOP.
			events = append(events, gps.FixEvent{Fix: *n.held})
			n.held, n.dopAfter = nil, false
		}
	}
	switch m := m.(type) {
	case *ubx.NavDop:
		n.dop = m
		switch {
		case n.held != nil && n.heldITOW == m.ITOW:
			applyDOP(n.held, m)
			events = append(events, gps.FixEvent{Fix: *n.held})
			n.held = nil
		case !n.lastPVT.IsZero() && n.pvtITOW == m.ITOW:
			n.dopAfter = true
		}
	case *ubx.NavPvt:
		n.pvtEvery, n.lastPVT = interval(n.lastPVT, now), now
		f := pvtFix(m, nil, now)
		n.pvtITOW, n.pvtTime = m.ITOW, f.Time
		if n.dop != nil && n.dop.ITOW == m.ITOW {
			applyDOP(&f, n.dop)
		} else if n.dopAfter {
			n.held, n.heldITOW = &f, m.ITOW
			break
		}
		events = append(events, gps.FixEvent{Fix: f})
	case *ubx.NavSat:
		n.satEvery, n.lastSat = interval(n.lastSat, now), now
		var t time.Time
		if !n.lastPVT.IsZero() && n.pvtITOW == m.ITOW {
			t = n.pvtTime
		}
		events = append(events, gps.SkyEvent{Sky: satSky(m, t)})
	case *ubx.NavTimeGPS:
		if m.Valid&ubx.TimeGPSValidLeapS != 0 {
			n.leapS, n.hasLeap = m.LeapS, true
		}
	case *ubx.TimTp:
		if mark, ok := n.pulseMark(m); ok {
			events = append(events, gps.TimeEvent{Mark: mark})
		}
	}
	return events
}

// finish returns the held fix when the stream ends.
func (n *navState) finish() []gps.Event {
	if n.held == nil {
		return nil
	}
	f := *n.held
	n.held = nil
	return []gps.Event{gps.FixEvent{Fix: f}}
}

// navITOW returns the epoch of a NAV message that carries one.
func navITOW(m ubx.Message) (uint32, bool) {
	switch m := m.(type) {
	case *ubx.NavPvt:
		return m.ITOW, true
	case *ubx.NavDop:
		return m.ITOW, true
	case *ubx.NavSat:
		return m.ITOW, true
	case *ubx.NavStatus:
		return m.ITOW, true
	case *ubx.NavTimeUTC:
		return m.ITOW, true
	case *ubx.NavTimeGPS:
		return m.ITOW, true
	}
	return 0, false
}

// pulseMark converts a TIM-TP. Its week and time of week count from the GPS epoch on either
// time base; GPS time needs the leap seconds from NAV-TIMEGPS. Other GNSS time references are
// left as raw messages.
func (n *navState) pulseMark(m *ubx.TimTp) (gps.TimeMark, bool) {
	t := ubx.GPSEpoch.Add(time.Duration(m.Week)*7*24*time.Hour + time.Duration(m.TowMS)*time.Millisecond +
		time.Duration(uint64(m.TowSubMS)*uint64(time.Millisecond)>>32))
	switch {
	case m.Flags&ubx.TimTpTimeBaseUTC != 0:
		if m.Flags&ubx.TimTpUTCAvailable == 0 {
			return gps.TimeMark{}, false
		}
	case m.RefInfo&0x0F == 0 && n.hasLeap: // GPS
		t = t.Add(-time.Duration(n.leapS) * time.Second)
	default:
		return gps.TimeMark{}, false
	}
	mark := gps.TimeMark{Kind: gps.TimePulse, Real: t}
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
		applyDOP(&f, dop)
	}
	return f
}

func applyDOP(f *gps.Fix, dop *ubx.NavDop) {
	f.HDOP = float64(dop.HDOP) * 0.01
	f.VDOP = float64(dop.VDOP) * 0.01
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
