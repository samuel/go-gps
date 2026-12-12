package ubx

import "fmt"

// HnrPvt is the high rate navigation solution of dead reckoning receivers (generation 8 ADR and
// UDR modules), output at the CFG-HNR rate between regular navigation epochs.
type HnrPvt struct {
	ITOW    uint32 // ms
	Year    uint16
	Month   uint8
	Day     uint8
	Hour    uint8
	Min     uint8
	Sec     uint8
	Valid   uint8 // PVTValid bits
	Nano    int32 // ns
	GPSFix  uint8 // Fix constants
	Flags   uint8 // HNRFlags bits
	Lon     int32 // 1e-7 degrees
	Lat     int32 // 1e-7 degrees
	Height  int32 // mm above the ellipsoid
	HMSL    int32 // mm above mean sea level
	GSpeed  int32 // mm/s over ground
	Speed   int32 // mm/s, 3D
	HeadMot int32 // 1e-5 degrees
	HeadVeh int32 // 1e-5 degrees
	HAcc    uint32
	VAcc    uint32
	SAcc    uint32 // mm/s
	HeadAcc uint32 // 1e-5 degrees
}

// HnrPvt.Flags bits.
const (
	HNRFlagsGNSSFixOK    uint8 = 1 << 0
	HNRFlagsDiffSoln     uint8 = 1 << 1
	HNRFlagsWeekSet      uint8 = 1 << 2
	HNRFlagsTOWSet       uint8 = 1 << 3
	HNRFlagsHeadVehValid uint8 = 1 << 4
)

func (*HnrPvt) Class() byte { return ClassHNR }
func (*HnrPvt) ID() byte    { return MsgHnrPvt }

func (m *HnrPvt) MarshalBinary() ([]byte, error) {
	b := make([]byte, 72)
	p32(b, 0, m.ITOW)
	p16(b, 4, m.Year)
	b[6], b[7], b[8], b[9], b[10], b[11] = m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Valid
	p32(b, 12, uint32(m.Nano))
	b[16], b[17] = m.GPSFix, m.Flags
	for i, v := range []int32{m.Lon, m.Lat, m.Height, m.HMSL, m.GSpeed, m.Speed, m.HeadMot, m.HeadVeh} {
		p32(b, 20+4*i, uint32(v))
	}
	for i, v := range []uint32{m.HAcc, m.VAcc, m.SAcc, m.HeadAcc} {
		p32(b, 52+4*i, v)
	}
	return b, nil
}

func (m *HnrPvt) UnmarshalBinary(b []byte) error {
	if len(b) < 72 {
		return errShort("HNR-PVT", len(b), 72)
	}
	m.ITOW = u32(b, 0)
	m.Year = u16(b, 4)
	m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Valid = b[6], b[7], b[8], b[9], b[10], b[11]
	m.Nano = i32(b, 12)
	m.GPSFix, m.Flags = b[16], b[17]
	m.Lon, m.Lat = i32(b, 20), i32(b, 24)
	m.Height, m.HMSL = i32(b, 28), i32(b, 32)
	m.GSpeed, m.Speed = i32(b, 36), i32(b, 40)
	m.HeadMot, m.HeadVeh = i32(b, 44), i32(b, 48)
	m.HAcc, m.VAcc, m.SAcc, m.HeadAcc = u32(b, 52), u32(b, 56), u32(b, 60), u32(b, 64)
	return nil
}

// HnrAtt is the high rate vehicle attitude.
type HnrAtt struct {
	ITOW       uint32
	Version    uint8
	Roll       int32  // 1e-5 degrees
	Pitch      int32  // 1e-5 degrees
	Heading    int32  // 1e-5 degrees
	AccRoll    uint32 // 1e-5 degrees
	AccPitch   uint32
	AccHeading uint32
}

func (*HnrAtt) Class() byte { return ClassHNR }
func (*HnrAtt) ID() byte    { return MsgHnrAtt }

func (m *HnrAtt) MarshalBinary() ([]byte, error) {
	b := make([]byte, 32)
	p32(b, 0, m.ITOW)
	b[4] = m.Version
	p32(b, 8, uint32(m.Roll))
	p32(b, 12, uint32(m.Pitch))
	p32(b, 16, uint32(m.Heading))
	p32(b, 20, m.AccRoll)
	p32(b, 24, m.AccPitch)
	p32(b, 28, m.AccHeading)
	return b, nil
}

func (m *HnrAtt) UnmarshalBinary(b []byte) error {
	if len(b) < 32 {
		return errShort("HNR-ATT", len(b), 32)
	}
	m.ITOW, m.Version = u32(b, 0), b[4]
	m.Roll, m.Pitch, m.Heading = i32(b, 8), i32(b, 12), i32(b, 16)
	m.AccRoll, m.AccPitch, m.AccHeading = u32(b, 20), u32(b, 24), u32(b, 28)
	return nil
}

// CfgHnr sets the HNR output rate on generation 8 dead reckoning receivers.
type CfgHnr struct {
	Rate uint8 // Hz
}

func (*CfgHnr) Class() byte { return ClassCFG }
func (*CfgHnr) ID() byte    { return MsgCfgHnr }

func (m *CfgHnr) MarshalBinary() ([]byte, error) {
	return []byte{m.Rate, 0, 0, 0}, nil
}

func (m *CfgHnr) UnmarshalBinary(b []byte) error {
	if len(b) < 4 {
		return errShort("CFG-HNR", len(b), 4)
	}
	m.Rate = b[0]
	return nil
}

// EsfIns is the vehicle's compensated angular rates and accelerations from sensor fusion.
type EsfIns struct {
	Bitfield0 uint32 // version in bits 0..7, then ESFInsValid bits
	ITOW      uint32
	XAngRate  int32 // 1e-3 degrees/s
	YAngRate  int32
	ZAngRate  int32
	XAccel    int32 // 1e-2 m/s²
	YAccel    int32
	ZAccel    int32
}

// EsfIns.Bitfield0 validity bits.
const (
	ESFInsXAngRateValid uint32 = 1 << (8 + iota)
	ESFInsYAngRateValid
	ESFInsZAngRateValid
	ESFInsXAccelValid
	ESFInsYAccelValid
	ESFInsZAccelValid
)

func (*EsfIns) Class() byte { return ClassESF }
func (*EsfIns) ID() byte    { return MsgEsfIns }

func (m *EsfIns) MarshalBinary() ([]byte, error) {
	b := make([]byte, 36)
	p32(b, 0, m.Bitfield0)
	p32(b, 8, m.ITOW)
	for i, v := range []int32{m.XAngRate, m.YAngRate, m.ZAngRate, m.XAccel, m.YAccel, m.ZAccel} {
		p32(b, 12+4*i, uint32(v))
	}
	return b, nil
}

func (m *EsfIns) UnmarshalBinary(b []byte) error {
	if len(b) < 36 {
		return errShort("ESF-INS", len(b), 36)
	}
	m.Bitfield0, m.ITOW = u32(b, 0), u32(b, 8)
	m.XAngRate, m.YAngRate, m.ZAngRate = i32(b, 12), i32(b, 16), i32(b, 20)
	m.XAccel, m.YAccel, m.ZAccel = i32(b, 24), i32(b, 28), i32(b, 32)
	return nil
}

// ESF fusion modes.
const (
	FusionInit      uint8 = 0
	FusionActive    uint8 = 1
	FusionSuspended uint8 = 2
	FusionDisabled  uint8 = 3
)

// EsfSensor is one sensor in an EsfStatus report.
type EsfSensor struct {
	Status1 uint8 // sensor type in bits 0..5, used bit 6, ready bit 7
	Status2 uint8 // calibration status in bits 0..1, time tag status in bits 2..3
	Freq    uint8 // Hz
	Faults  uint8 // bad measurement 0, bad time tag 1, missing measurement 2, noisy 3
}

// Type returns the sensor data type, the same numbering as EsfMeasData.Type.
func (s EsfSensor) Type() uint8 { return s.Status1 & 0x3F }

// Used reports whether fusion uses the sensor.
func (s EsfSensor) Used() bool { return s.Status1&0x40 != 0 }

// Ready reports whether the sensor is set up.
func (s EsfSensor) Ready() bool { return s.Status1&0x80 != 0 }

// Calibration returns 0 not calibrated, 1 calibrating, 2 or 3 calibrated.
func (s EsfSensor) Calibration() uint8 { return s.Status2 & 0x03 }

// EsfStatus reports the sensor fusion state and each sensor's status.
type EsfStatus struct {
	ITOW       uint32
	Version    uint8
	FusionMode uint8 // Fusion constants
	Sensors    []EsfSensor
}

func (*EsfStatus) Class() byte { return ClassESF }
func (*EsfStatus) ID() byte    { return MsgEsfStatus }

func (m *EsfStatus) MarshalBinary() ([]byte, error) {
	b := make([]byte, 16+4*len(m.Sensors))
	p32(b, 0, m.ITOW)
	b[4] = m.Version
	b[12] = m.FusionMode
	b[15] = uint8(len(m.Sensors))
	for i, s := range m.Sensors {
		o := 16 + 4*i
		b[o], b[o+1], b[o+2], b[o+3] = s.Status1, s.Status2, s.Freq, s.Faults
	}
	return b, nil
}

func (m *EsfStatus) UnmarshalBinary(b []byte) error {
	if len(b) < 16 {
		return errShort("ESF-STATUS", len(b), 16)
	}
	n := int(b[15])
	if len(b) < 16+4*n {
		return errShort("ESF-STATUS", len(b), 16+4*n)
	}
	m.ITOW, m.Version, m.FusionMode = u32(b, 0), b[4], b[12]
	m.Sensors = make([]EsfSensor, n)
	for i := range n {
		o := 16 + 4*i
		m.Sensors[i] = EsfSensor{b[o], b[o+1], b[o+2], b[o+3]}
	}
	return nil
}

// EsfMeasData is one sensor measurement.
type EsfMeasData struct {
	Type  uint8 // such as 5 gyroscope Z, 11 rear left wheel ticks, 12 speed ticks, 14 gyroscope Y
	Value int32 // 24-bit signed value; units depend on Type
}

// EsfMeas carries external sensor measurements, from the receiver or sent to it.
type EsfMeas struct {
	TimeTag   uint32 // sensor time tag, ms, or ITOW when sent to the receiver
	Flags     uint16 // time mark bits 0..2; the measurement count and calibration bit follow Data and CalibTTag
	Provider  uint16 // provider ID
	Data      []EsfMeasData
	CalibTTag *uint32 // receiver local time of the time mark, ms, when present
}

const esfCalibTTagValid uint16 = 1 << 3

func (*EsfMeas) Class() byte { return ClassESF }
func (*EsfMeas) ID() byte    { return MsgEsfMeas }

func (m *EsfMeas) MarshalBinary() ([]byte, error) {
	n := len(m.Data)
	if n > 31 {
		return nil, fmt.Errorf("ubx: ESF-MEAS has %d measurements, at most 31 fit", n)
	}
	size := 8 + 4*n
	flags := m.Flags&0x07 | uint16(n)<<11
	if m.CalibTTag != nil {
		size += 4
		flags |= esfCalibTTagValid
	}
	b := make([]byte, size)
	p32(b, 0, m.TimeTag)
	p16(b, 4, flags)
	p16(b, 6, m.Provider)
	for i, d := range m.Data {
		p32(b, 8+4*i, uint32(d.Value)&0xFFFFFF|uint32(d.Type&0x3F)<<24)
	}
	if m.CalibTTag != nil {
		p32(b, 8+4*n, *m.CalibTTag)
	}
	return b, nil
}

func (m *EsfMeas) UnmarshalBinary(b []byte) error {
	if len(b) < 8 {
		return errShort("ESF-MEAS", len(b), 8)
	}
	flags := u16(b, 4)
	n := int(flags >> 11)
	want := 8 + 4*n
	if flags&esfCalibTTagValid != 0 {
		want += 4
	}
	if len(b) < want {
		return errShort("ESF-MEAS", len(b), want)
	}
	m.TimeTag, m.Flags, m.Provider = u32(b, 0), flags&0x07, u16(b, 6)
	m.Data = make([]EsfMeasData, n)
	for i := range n {
		v := u32(b, 8+4*i)
		m.Data[i] = EsfMeasData{Type: uint8(v>>24) & 0x3F, Value: int32(v<<8) >> 8}
	}
	m.CalibTTag = nil
	if flags&esfCalibTTagValid != 0 {
		t := u32(b, 8+4*n)
		m.CalibTTag = &t
	}
	return nil
}
