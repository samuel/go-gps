package ubx

import "time"

// GPSEpoch is the start of GPS week 0.
var GPSEpoch = time.Date(1980, 1, 6, 0, 0, 0, 0, time.UTC)

// NavTimeGPS reports GPS time: week and time of week, without leap seconds, and the current
// GPS-UTC leap second offset. The time is that of the navigation epoch, which is the last time
// pulse edge when the epochs are aligned to it (the default).
type NavTimeGPS struct {
	ITOW  uint32 // GPS time of week, ms
	FTOW  int32  // fraction of ITOW, ns, -500000..500000
	Week  int16  // GPS week number since GPSEpoch, not modulo 1024
	LeapS int8   // GPS-UTC, seconds
	Valid uint8  // TimeGPSValid bits
	TAcc  uint32 // time accuracy estimate, ns
}

// NavTimeGPS.Valid bits.
const (
	TimeGPSValidTOW   uint8 = 1 << 0
	TimeGPSValidWeek  uint8 = 1 << 1
	TimeGPSValidLeapS uint8 = 1 << 2
)

// TOW returns the time of week with its nanosecond fraction.
func (m *NavTimeGPS) TOW() time.Duration {
	return time.Duration(m.ITOW)*time.Millisecond + time.Duration(m.FTOW)
}

// GPSTime returns the GPS time as a time.Time counted from GPSEpoch, without leap seconds: it is
// ahead of UTC by LeapS. Use it only for GPS time arithmetic.
func (m *NavTimeGPS) GPSTime() time.Time {
	return GPSEpoch.Add(time.Duration(m.Week)*7*24*time.Hour + m.TOW())
}

// UTC returns the UTC time of the epoch. ok is false unless time of week, week, and leap seconds
// are all valid.
func (m *NavTimeGPS) UTC() (t time.Time, ok bool) {
	all := TimeGPSValidTOW | TimeGPSValidWeek | TimeGPSValidLeapS
	return m.GPSTime().Add(-time.Duration(m.LeapS) * time.Second), m.Valid&all == all
}

func (*NavTimeGPS) Class() byte { return ClassNAV }
func (*NavTimeGPS) ID() byte    { return MsgNavTimeGPS }

func (m *NavTimeGPS) MarshalBinary() ([]byte, error) {
	b := make([]byte, 16)
	p32(b, 0, m.ITOW)
	p32(b, 4, uint32(m.FTOW))
	p16(b, 8, uint16(m.Week))
	b[10], b[11] = byte(m.LeapS), m.Valid
	p32(b, 12, m.TAcc)
	return b, nil
}

func (m *NavTimeGPS) UnmarshalBinary(b []byte) error {
	if len(b) < 16 {
		return errShort("NAV-TIMEGPS", len(b), 16)
	}
	m.ITOW, m.FTOW, m.Week = u32(b, 0), i32(b, 4), i16(b, 8)
	m.LeapS, m.Valid, m.TAcc = int8(b[10]), b[11], u32(b, 12)
	return nil
}
