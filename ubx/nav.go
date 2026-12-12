package ubx

import (
	"fmt"
	"time"
)

// Fix types, shared by NavPvt.FixType and NavStatus.GPSFix.
const (
	FixDeadReckoning uint8 = 1
	Fix2D            uint8 = 2
	Fix3D            uint8 = 3
	FixGNSSDR        uint8 = 4 // GNSS combined with dead reckoning
	FixTimeOnly      uint8 = 5
)

// NavPvt is the combined navigation position velocity time solution. Protocol
// version 14 (generation 6 with GLONASS) carries the first 84 bytes; version 15
// and later, and this package's MarshalBinary, use all 92.
type NavPvt struct {
	ITOW  uint32 // GPS time of week of the navigation epoch, ms
	Year  uint16 // UTC year
	Month uint8  // 1..12
	Day   uint8  // 1..31
	Hour  uint8  // 0..23
	Min   uint8  // 0..59
	Sec   uint8  // 0..60
	Valid uint8  // PVTValid bits
	TAcc  uint32 // time accuracy estimate, ns
	Nano  int32  // nanoseconds between Sec and the resolved UTC time, may be negative

	FixType uint8
	Flags   uint8 // PVTFlags bits
	Flags2  uint8 // PVTFlags2 bits
	NumSV   uint8 // satellites used in the solution

	Lon    int32  // 1e-7 degrees, positive east
	Lat    int32  // 1e-7 degrees, positive north
	Height int32  // mm above the WGS84 ellipsoid
	HMSL   int32  // mm above mean sea level
	HAcc   uint32 // mm, horizontal
	VAcc   uint32 // mm, vertical

	VelN    int32  // mm/s
	VelE    int32  // mm/s
	VelD    int32  // mm/s
	GSpeed  int32  // mm/s over ground
	HeadMot int32  // 1e-5 degrees
	SAcc    uint32 // mm/s
	HeadAcc uint32 // 1e-5 degrees

	PDOP    uint16 // 0.01
	Flags3  uint16 // PVTFlags3 bits; the high byte is reserved before generation 9
	HeadVeh int32  // 1e-5 degrees
	MagDec  int16  // 0.01 degrees, positive east
	MagAcc  uint16 // 0.01 degrees
}

// NavPvt.Valid bits.
const (
	PVTValidDate          uint8 = 1 << iota // year, month, and day are valid
	PVTValidTime                            // hour, min, and sec are valid
	PVTValidFullyResolved                   // time is fully resolved
	PVTValidMag                             // MagDec and MagAcc are valid
)

// NavPvt.Flags bits.
const (
	PVTFlagsFixOK        uint8 = 0x01
	PVTFlagsDiffSoln     uint8 = 0x02
	PVTFlagsPSMStateMask uint8 = 0x1C // bits 2..4: power save mode state
	PVTFlagsHeadVehValid uint8 = 0x20
	PVTFlagsCarrSolnMask uint8 = 0xC0 // bits 6..7: 1 float, 2 fixed carrier phase solution
)

// NavPvt.Flags2 bits.
const (
	PVTFlags2ConfirmedAvai uint8 = 0x20
	PVTFlags2ConfirmedDate uint8 = 0x40
	PVTFlags2ConfirmedTime uint8 = 0x80
)

// NavPvt.Flags3 bits. Generation 8 and earlier define only the low byte and
// may fill the high byte with garbage, so test AuthTime and NMAFixStatus only
// on receivers that report them.
const (
	PVTFlags3InvalidLLH      uint16 = 1 << 0
	PVTFlags3LastCorrAgeMask uint16 = 0x1E
	PVTFlags3AuthTime        uint16 = 1 << 13
	PVTFlags3NMAFixStatus    uint16 = 1 << 14
)

func (*NavPvt) Class() byte { return ClassNAV }
func (*NavPvt) ID() byte    { return MsgNavPvt }

func (m *NavPvt) MarshalBinary() ([]byte, error) {
	b := make([]byte, 92)
	p32(b, 0, m.ITOW)
	p16(b, 4, m.Year)
	b[6], b[7], b[8], b[9], b[10], b[11] = m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Valid
	p32(b, 12, m.TAcc)
	p32(b, 16, uint32(m.Nano))
	b[20], b[21], b[22], b[23] = m.FixType, m.Flags, m.Flags2, m.NumSV
	p32(b, 24, uint32(m.Lon))
	p32(b, 28, uint32(m.Lat))
	p32(b, 32, uint32(m.Height))
	p32(b, 36, uint32(m.HMSL))
	p32(b, 40, m.HAcc)
	p32(b, 44, m.VAcc)
	p32(b, 48, uint32(m.VelN))
	p32(b, 52, uint32(m.VelE))
	p32(b, 56, uint32(m.VelD))
	p32(b, 60, uint32(m.GSpeed))
	p32(b, 64, uint32(m.HeadMot))
	p32(b, 68, m.SAcc)
	p32(b, 72, m.HeadAcc)
	p16(b, 76, m.PDOP)
	p16(b, 78, m.Flags3)
	p32(b, 84, uint32(m.HeadVeh))
	p16(b, 88, uint16(m.MagDec))
	p16(b, 90, m.MagAcc)
	return b, nil
}

func (m *NavPvt) UnmarshalBinary(b []byte) error {
	if len(b) < 84 {
		return errShort("NAV-PVT", len(b), 84)
	}
	m.ITOW = u32(b, 0)
	m.Year = u16(b, 4)
	m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Valid = b[6], b[7], b[8], b[9], b[10], b[11]
	m.TAcc = u32(b, 12)
	m.Nano = i32(b, 16)
	m.FixType, m.Flags, m.Flags2, m.NumSV = b[20], b[21], b[22], b[23]
	m.Lon, m.Lat = i32(b, 24), i32(b, 28)
	m.Height, m.HMSL = i32(b, 32), i32(b, 36)
	m.HAcc, m.VAcc = u32(b, 40), u32(b, 44)
	m.VelN, m.VelE, m.VelD = i32(b, 48), i32(b, 52), i32(b, 56)
	m.GSpeed = i32(b, 60)
	m.HeadMot = i32(b, 64)
	m.SAcc, m.HeadAcc = u32(b, 68), u32(b, 72)
	m.PDOP = u16(b, 76)
	m.Flags3 = u16(b, 78)
	m.HeadVeh, m.MagDec, m.MagAcc = 0, 0, 0
	if len(b) >= 92 {
		m.HeadVeh = i32(b, 84)
		m.MagDec = i16(b, 88)
		m.MagAcc = u16(b, 90)
	}
	return nil
}

// NavSat lists the satellites the receiver tracks, one block per satellite. It
// replaced NavSVInfo in protocol version 15.
type NavSat struct {
	ITOW    uint32
	Version uint8
	Sats    []Sat
}

// Sat is one satellite in a NavSat message.
type Sat struct {
	GNSSID byte   // u-blox gnssId, GNSSID constants
	SVID   byte   // satellite number within its constellation
	CNO    byte   // carrier to noise density, dB-Hz
	Elev   int8   // degrees above the horizon
	Azim   int16  // degrees true
	PRRes  int16  // pseudo-range residual, 0.1 m
	Flags  uint32 // SatQuality mask, SatUsed, SatHealth mask, and availability bits
}

// NavSat satellite flags.
const (
	SatQualityMask uint32 = 0x07 // 0 none, 1 searching, 2 acquired, 3 unusable, 4 code lock, 5..7 carrier lock
	SatUsed        uint32 = 0x08
	SatHealthMask  uint32 = 0x30 // 0 unknown, 1 healthy, 2 unhealthy
	SatDiffCorr    uint32 = 0x40

	SatEphAvail uint32 = 0x0800
	SatAlmAvail uint32 = 0x1000
	SatAnoAvail uint32 = 0x2000
	SatAopAvail uint32 = 0x4000
)

func (*NavSat) Class() byte { return ClassNAV }
func (*NavSat) ID() byte    { return MsgNavSat }

func (m *NavSat) MarshalBinary() ([]byte, error) {
	b := make([]byte, 8, 8+12*len(m.Sats))
	p32(b, 0, m.ITOW)
	b[4] = m.Version
	b[5] = byte(len(m.Sats))
	for _, s := range m.Sats {
		b = append(b, s.GNSSID, s.SVID, s.CNO, byte(s.Elev))
		b = append(b, byte(s.Azim), byte(s.Azim>>8), byte(s.PRRes), byte(s.PRRes>>8))
		b = append(b, byte(s.Flags), byte(s.Flags>>8), byte(s.Flags>>16), byte(s.Flags>>24))
	}
	return b, nil
}

func (m *NavSat) UnmarshalBinary(b []byte) error {
	if len(b) < 8 {
		return errShort("NAV-SAT", len(b), 8)
	}
	m.ITOW = u32(b, 0)
	m.Version = b[4]
	n := int(b[5])
	if 8+12*n > len(b) {
		return fmt.Errorf("ubx: NAV-SAT lists %d satellites, payload holds %d", n, (len(b)-8)/12)
	}
	m.Sats = m.Sats[:0]
	for i := range n {
		off := 8 + 12*i
		m.Sats = append(m.Sats, Sat{
			GNSSID: b[off],
			SVID:   b[off+1],
			CNO:    b[off+2],
			Elev:   int8(b[off+3]),
			Azim:   i16(b, off+4),
			PRRes:  i16(b, off+6),
			Flags:  u32(b, off+8),
		})
	}
	return nil
}

// NavStatus reports the status of the navigation engine.
type NavStatus struct {
	ITOW    uint32
	GPSFix  uint8  // Fix constants
	Flags   uint8  // StatFixOK, StatDiffSoln, StatWKNSet, StatTOWSet
	FixStat uint8  // StatDiffCorr, StatCarrSolnValid
	Flags2  uint8  // bits 0..1 power save state, 3..4 spoofing detection state, 6..7 carrier solution
	TTFF    uint32 // ms from the last start to the first fix, 0 if there was none
	MSSS    uint32 // ms since the receiver start
}

// NavStatus.Flags bits.
const (
	StatFixOK    uint8 = 0x01
	StatDiffSoln uint8 = 0x02
	StatWKNSet   uint8 = 0x04
	StatTOWSet   uint8 = 0x08
)

// NavStatus.FixStat bits.
const (
	StatDiffCorr      uint8 = 0x01
	StatCarrSolnValid uint8 = 0x02
)

func (*NavStatus) Class() byte { return ClassNAV }
func (*NavStatus) ID() byte    { return MsgNavStatus }

func (m *NavStatus) MarshalBinary() ([]byte, error) {
	b := make([]byte, 16)
	p32(b, 0, m.ITOW)
	b[4], b[5], b[6], b[7] = m.GPSFix, m.Flags, m.FixStat, m.Flags2
	p32(b, 8, m.TTFF)
	p32(b, 12, m.MSSS)
	return b, nil
}

func (m *NavStatus) UnmarshalBinary(b []byte) error {
	if len(b) < 16 {
		return errShort("NAV-STATUS", len(b), 16)
	}
	m.ITOW = u32(b, 0)
	m.GPSFix, m.Flags, m.FixStat, m.Flags2 = b[4], b[5], b[6], b[7]
	m.TTFF = u32(b, 8)
	m.MSSS = u32(b, 12)
	return nil
}

// NavDop reports the dilution of precision for one measurement epoch.
type NavDop struct {
	ITOW uint32
	GDOP uint16 // 0.01, geometric
	PDOP uint16 // 0.01, position 3D
	TDOP uint16 // 0.01, time
	VDOP uint16 // 0.01, vertical
	HDOP uint16 // 0.01, horizontal
	NDOP uint16 // 0.01, northing
	EDOP uint16 // 0.01, easting
}

func (*NavDop) Class() byte { return ClassNAV }
func (*NavDop) ID() byte    { return MsgNavDop }

func (m *NavDop) MarshalBinary() ([]byte, error) {
	b := make([]byte, 18)
	p32(b, 0, m.ITOW)
	p16(b, 4, m.GDOP)
	p16(b, 6, m.PDOP)
	p16(b, 8, m.TDOP)
	p16(b, 10, m.VDOP)
	p16(b, 12, m.HDOP)
	p16(b, 14, m.NDOP)
	p16(b, 16, m.EDOP)
	return b, nil
}

func (m *NavDop) UnmarshalBinary(b []byte) error {
	if len(b) < 18 {
		return errShort("NAV-DOP", len(b), 18)
	}
	m.ITOW = u32(b, 0)
	m.GDOP = u16(b, 4)
	m.PDOP = u16(b, 6)
	m.TDOP = u16(b, 8)
	m.VDOP = u16(b, 10)
	m.HDOP = u16(b, 12)
	m.NDOP = u16(b, 14)
	m.EDOP = u16(b, 16)
	return nil
}

// NavTimeUTC reports the receiver's UTC time and the accuracy of its time
// sources.
type NavTimeUTC struct {
	ITOW  uint32
	TAcc  uint32 // ns
	Nano  int32  // ns between Sec and UTC, may be negative
	Year  uint16
	Month uint8
	Day   uint8
	Hour  uint8
	Min   uint8
	Sec   uint8
	Valid uint8 // UTCValid bits; bits 4..7 hold the UTC standard
}

// NavTimeUTC.Valid bits.
const (
	UTCValidTOW uint8 = 1 << iota
	UTCValidWKN
	UTCValidUTC
	UTCValidAuthStatus
)

func (*NavTimeUTC) Class() byte { return ClassNAV }
func (*NavTimeUTC) ID() byte    { return MsgNavTimeUTC }

func (m *NavTimeUTC) MarshalBinary() ([]byte, error) {
	b := make([]byte, 20)
	p32(b, 0, m.ITOW)
	p32(b, 4, m.TAcc)
	p32(b, 8, uint32(m.Nano))
	p16(b, 12, m.Year)
	b[14], b[15], b[16], b[17], b[18], b[19] = m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Valid
	return b, nil
}

func (m *NavTimeUTC) UnmarshalBinary(b []byte) error {
	if len(b) < 20 {
		return errShort("NAV-TIMEUTC", len(b), 20)
	}
	m.ITOW = u32(b, 0)
	m.TAcc = u32(b, 4)
	m.Nano = i32(b, 8)
	m.Year = u16(b, 12)
	m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Valid = b[14], b[15], b[16], b[17], b[18], b[19]
	return nil
}

// Time builds the UTC time of a NAV message from its date and time fields.
// A receiver without a fix reports a zero year, which yields the zero time.
// Components are normalized as time.Date does, so a negative Nano borrows from
// Sec the way a receiver reports the last second before a leap second.
func Time(year uint16, month, day, hour, minute, sec uint8, nano int32) time.Time {
	if year < 1000 {
		return time.Time{}
	}
	return time.Date(int(year), time.Month(month), int(day), int(hour), int(minute), int(sec), int(nano), time.UTC)
}
