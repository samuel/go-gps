package ubx

import "fmt"

// CfgMsg sets how often the receiver sends one message: a rate of 1 sends it
// at every navigation epoch, 0 never.
//
// The payload comes in three forms, chosen by the length of Rates: none is
// the poll for the message's current rate, one rate is the 3-byte form that
// sets the rate on the port the message arrives on (the only form some
// u-blox-protocol clones accept), and six rates is the 8-byte form, one per
// port in PortDDC order (the sixth entry is reserved).
type CfgMsg struct {
	MsgClass byte
	MsgID    byte
	Rates    []byte
}

func (*CfgMsg) Class() byte { return ClassCFG }
func (*CfgMsg) ID() byte    { return MsgCfgMsg }

func (m *CfgMsg) MarshalBinary() ([]byte, error) {
	b := []byte{m.MsgClass, m.MsgID}
	switch len(m.Rates) {
	case 0:
		return b, nil
	case 1:
		return append(b, m.Rates[0]), nil
	case 6:
		return append(b, m.Rates...), nil
	}
	return nil, fmt.Errorf("ubx: CFG-MSG needs 0 (poll), 1 (current port) or 6 (per port) rates, got %d", len(m.Rates))
}

func (m *CfgMsg) UnmarshalBinary(b []byte) error {
	if len(b) < 2 {
		return errShort("CFG-MSG", len(b), 2)
	}
	m.MsgClass, m.MsgID = b[0], b[1]
	switch {
	case len(b) < 3:
		m.Rates = nil
	case len(b) < 8:
		m.Rates = append(m.Rates[:0], b[2])
	default:
		m.Rates = append(m.Rates[:0], b[2:8]...)
	}
	return nil
}

// Protocol masks for CfgPrt.InProto and CfgPrt.OutProto.
const (
	ProtoUBX uint16 = 1 << iota
	ProtoNMEA
	ProtoRTCM2X
	_
	ProtoRTCM3X uint16 = 0x20
)

// CfgPrt configures one port. A payload naming only the port (the rest zero,
// as the zero value names PortDDC) is the poll for that port's settings. Mode
// and Flags carry different bits per port kind; for UART ports Mode is the
// serial format, UARTMode8N1 and its siblings, and Baud the bit rate.
type CfgPrt struct {
	PortID   byte // Port constants
	TXReady  uint16
	Mode     uint32
	Baud     uint32
	InProto  uint16 // Proto bits
	OutProto uint16
	Flags    uint16 // FlagExtTXTimeout on UART ports
}

// UART serial formats for CfgPrt.Mode.
const (
	UARTMode8N1 uint32 = 0x08D0
	UARTMode8E1 uint32 = 0x00D0
	UARTMode8O1 uint32 = 0x02D0
)

// CfgPrt.Flags bits.
const FlagExtTXTimeout uint16 = 0x0002

func (*CfgPrt) Class() byte { return ClassCFG }
func (*CfgPrt) ID() byte    { return MsgCfgPrt }

func (m *CfgPrt) MarshalBinary() ([]byte, error) {
	if m.TXReady == 0 && m.Mode == 0 && m.Baud == 0 && m.InProto == 0 && m.OutProto == 0 && m.Flags == 0 {
		return []byte{m.PortID}, nil
	}
	b := make([]byte, 20)
	b[0] = m.PortID
	p16(b, 2, m.TXReady)
	p32(b, 4, m.Mode)
	p32(b, 8, m.Baud)
	p16(b, 12, m.InProto)
	p16(b, 14, m.OutProto)
	p16(b, 16, m.Flags)
	return b, nil
}

func (m *CfgPrt) UnmarshalBinary(b []byte) error {
	if len(b) < 1 {
		return errShort("CFG-PRT", len(b), 1)
	}
	m.PortID = b[0]
	m.TXReady, m.Mode, m.Baud, m.InProto, m.OutProto, m.Flags = 0, 0, 0, 0, 0, 0
	if len(b) < 20 {
		return nil
	}
	m.TXReady = u16(b, 2)
	m.Mode = u32(b, 4)
	m.Baud = u32(b, 8)
	m.InProto = u16(b, 12)
	m.OutProto = u16(b, 14)
	m.Flags = u16(b, 16)
	return nil
}

// CfgRate sets the measurement and navigation rate. All values are in the
// units of the time reference, TimeRefUTC by default.
type CfgRate struct {
	MeasRate uint16 // ms between measurements
	NavRate  uint16 // measurements per navigation solution
	TimeRef  uint16 // TimeRef constants
}

// Time references for CfgRate.TimeRef.
const (
	TimeRefUTC uint16 = iota
	TimeRefGPS
	TimeRefGLONASS
	TimeRefBeiDou
	TimeRefGalileo
)

func (*CfgRate) Class() byte { return ClassCFG }
func (*CfgRate) ID() byte    { return MsgCfgRate }

func (m *CfgRate) MarshalBinary() ([]byte, error) {
	b := make([]byte, 6)
	p16(b, 0, m.MeasRate)
	p16(b, 2, m.NavRate)
	p16(b, 4, m.TimeRef)
	return b, nil
}

func (m *CfgRate) UnmarshalBinary(b []byte) error {
	if len(b) < 6 {
		return errShort("CFG-RATE", len(b), 6)
	}
	m.MeasRate = u16(b, 0)
	m.NavRate = u16(b, 2)
	m.TimeRef = u16(b, 4)
	return nil
}

// Configuration sections for CfgCfg masks.
const (
	CfgIOPort   uint32 = 1 << 0
	CfgMsgConf  uint32 = 1 << 1
	CfgInfMsg   uint32 = 1 << 2
	CfgNavConf  uint32 = 1 << 3
	CfgRxmConf  uint32 = 1 << 4
	CfgSenConf  uint32 = 1 << 8
	CfgRinvConf uint32 = 1 << 9
	CfgAntConf  uint32 = 1 << 10
	CfgLogConf  uint32 = 1 << 11
	CfgFtsConf  uint32 = 1 << 12
)

// CfgAll selects every section a receiver generation 6 through 8 stores.
const CfgAll uint32 = CfgIOPort | CfgMsgConf | CfgInfMsg | CfgNavConf | CfgRxmConf | CfgRinvConf | CfgAntConf

// Devices for CfgCfg.DeviceMask. A zero DeviceMask addresses the receiver's
// defaults and encodes the 12-byte generation 6 payload; setting it encodes
// the 13-byte payload of generation 8 and later.
const (
	DevBBR      byte = 1 << 0
	DevFlash    byte = 1 << 1
	DevEEPROM   byte = 1 << 2
	DevSpiFlash byte = 1 << 4
)

// CfgCfg clears, saves, or loads configuration sections in the receiver's
// devices. Clearing a section resets it to factory defaults; loading
// restores the last saved values. Deprecated in protocol version 28 in favor
// of the CfgVal messages.
type CfgCfg struct {
	ClearMask  uint32 // Cfg section bits
	SaveMask   uint32
	LoadMask   uint32
	DeviceMask byte // Dev bits
}

func (*CfgCfg) Class() byte { return ClassCFG }
func (*CfgCfg) ID() byte    { return MsgCfgCfg }

func (m *CfgCfg) MarshalBinary() ([]byte, error) {
	b := make([]byte, 12, 13)
	p32(b, 0, m.ClearMask)
	p32(b, 4, m.SaveMask)
	p32(b, 8, m.LoadMask)
	if m.DeviceMask != 0 {
		b = append(b, m.DeviceMask)
	}
	return b, nil
}

func (m *CfgCfg) UnmarshalBinary(b []byte) error {
	if len(b) < 12 {
		return errShort("CFG-CFG", len(b), 12)
	}
	m.ClearMask = u32(b, 0)
	m.SaveMask = u32(b, 4)
	m.LoadMask = u32(b, 8)
	m.DeviceMask = 0
	if len(b) >= 13 {
		m.DeviceMask = b[12]
	}
	return nil
}

// Battery-backed memory sections for CfgRst.NavBBRMask.
const (
	BBRHot  uint16 = 0x0000 // keep everything: hot start
	BBRWarm uint16 = 0x0001 // clear ephemerides: warm start
	BBRCold uint16 = 0xFFFF // clear everything: cold start

	BBREph    uint16 = 1 << 0
	BBRAlm    uint16 = 1 << 1
	BBRHealth uint16 = 1 << 2
	BBRKlob   uint16 = 1 << 3
	BBRPos    uint16 = 1 << 4
	BBRClockD uint16 = 1 << 5
	BBROsc    uint16 = 1 << 6
	BBRUTC    uint16 = 1 << 7
	BBRRTC    uint16 = 1 << 8
	BBRSFDR   uint16 = 1 << 11
	BBRVMon   uint16 = 1 << 12
	BBRTCT    uint16 = 1 << 13
	BBRAOP    uint16 = 1 << 15
)

// Reset modes for CfgRst.ResetMode.
const (
	ResetHardware          byte = 0x00 // immediate hardware reset
	ResetSoftware          byte = 0x01 // controlled software reset
	ResetSoftwareGNSS      byte = 0x02 // controlled software reset of the GNSS engine only
	ResetHardwareAfterStop byte = 0x04 // hardware reset after a controlled shutdown
	ResetGNSSStop          byte = 0x08 // controlled GNSS stop
	ResetGNSSStart         byte = 0x09 // controlled GNSS start
	ResetHardwarePWSEQ     byte = 0x0A // hardware reset through the power sequence
)

// CfgRst resets the receiver, clearing NavBBRMask sections from the
// battery-backed memory on the way.
type CfgRst struct {
	NavBBRMask uint16 // BBR constants
	ResetMode  byte   // Reset constants
}

func (*CfgRst) Class() byte { return ClassCFG }
func (*CfgRst) ID() byte    { return MsgCfgRst }

func (m *CfgRst) MarshalBinary() ([]byte, error) {
	b := make([]byte, 4)
	p16(b, 0, m.NavBBRMask)
	b[2] = m.ResetMode
	return b, nil
}

func (m *CfgRst) UnmarshalBinary(b []byte) error {
	if len(b) < 4 {
		return errShort("CFG-RST", len(b), 4)
	}
	m.NavBBRMask = u16(b, 0)
	m.ResetMode = b[2]
	return nil
}

// CfgNav5 masks: the sections the receiver applies from a CfgNav5 message.
const (
	Nav5Dyn            uint16 = 1 << 0
	Nav5MinEl          uint16 = 1 << 1
	Nav5PosFixMode     uint16 = 1 << 2
	Nav5DRLim          uint16 = 1 << 3
	Nav5PosMask        uint16 = 1 << 4
	Nav5TimeMask       uint16 = 1 << 5
	Nav5StaticHoldMask uint16 = 1 << 6
	Nav5DgpsMask       uint16 = 1 << 7
	Nav5CNOThreshold   uint16 = 1 << 8
	Nav5UTC            uint16 = 1 << 10
)

// Dynamic platform models for CfgNav5.DynModel.
const (
	DynPortable   uint8 = 0
	DynStationary uint8 = 2
	DynPedestrian uint8 = 3
	DynAutomotive uint8 = 4
	DynSea        uint8 = 5
	DynAirborne1G uint8 = 6
	DynAirborne2G uint8 = 7
	DynAirborne4G uint8 = 8
	DynWristwatch uint8 = 9
	DynBike       uint8 = 10
)

// Position fixing modes for CfgNav5.FixMode.
const (
	NavFix2DOnly uint8 = 1
	NavFix3DOnly uint8 = 2
	NavFixAuto   uint8 = 3
)

// CfgNav5 sets navigation engine parameters; Mask selects which of them the
// receiver applies. Deprecated in protocol version 23 in favor of the CfgVal
// messages.
type CfgNav5 struct {
	Mask              uint16 // Nav5 bits
	DynModel          uint8  // Dyn constants
	FixMode           uint8  // NavFix constants
	FixedAlt          int32  // 0.01 m, used when FixMode is NavFix2DOnly
	FixedAltVar       uint32 // 0.0001 m²
	MinElev           int8   // degrees
	DRLimit           uint8  // seconds of dead reckoning, reserved in current firmware
	PDOP              uint16 // 0.1 mask
	TDOP              uint16 // 0.1 mask
	PAcc              uint16 // m
	TAcc              uint16 // m
	StaticHoldThresh  uint8  // cm/s
	DGNssTimeOut      uint8  // s
	CNOThreshNumSVs   uint8
	CNOThresh         uint8  // dB-Hz
	StaticHoldMaxDist uint16 // m
	UTCStandard       uint8
}

func (*CfgNav5) Class() byte { return ClassCFG }
func (*CfgNav5) ID() byte    { return MsgCfgNav5 }

func (m *CfgNav5) MarshalBinary() ([]byte, error) {
	b := make([]byte, 36)
	p16(b, 0, m.Mask)
	b[2], b[3] = m.DynModel, m.FixMode
	p32(b, 4, uint32(m.FixedAlt))
	p32(b, 8, m.FixedAltVar)
	b[12], b[13] = byte(m.MinElev), m.DRLimit
	p16(b, 14, m.PDOP)
	p16(b, 16, m.TDOP)
	p16(b, 18, m.PAcc)
	p16(b, 20, m.TAcc)
	b[22], b[23], b[24], b[25] = m.StaticHoldThresh, m.DGNssTimeOut, m.CNOThreshNumSVs, m.CNOThresh
	p16(b, 28, m.StaticHoldMaxDist)
	b[30] = m.UTCStandard
	return b, nil
}

func (m *CfgNav5) UnmarshalBinary(b []byte) error {
	if len(b) < 36 {
		return errShort("CFG-NAV5", len(b), 36)
	}
	m.Mask = u16(b, 0)
	m.DynModel, m.FixMode = b[2], b[3]
	m.FixedAlt = i32(b, 4)
	m.FixedAltVar = u32(b, 8)
	m.MinElev = int8(b[12])
	m.DRLimit = b[13]
	m.PDOP = u16(b, 14)
	m.TDOP = u16(b, 16)
	m.PAcc = u16(b, 18)
	m.TAcc = u16(b, 20)
	m.StaticHoldThresh, m.DGNssTimeOut, m.CNOThreshNumSVs, m.CNOThresh = b[22], b[23], b[24], b[25]
	m.StaticHoldMaxDist = u16(b, 28)
	m.UTCStandard = b[30]
	return nil
}

// GnssEnable turns a constellation on in a CfgGnss block's Flags; the other
// bits select its signals.
const GnssEnable uint32 = 0x01

// Signal selection bits in CfgGnss Flags, above the enable bit. What each bit
// means depends on the constellation: GnssSigL1 is GPS/QZSS L1 C/A, SBAS L1
// C/A, Galileo E1, BeiDou B1I, or GLONASS L1.
const (
	GnssSigL1  uint32 = 1 << 16
	GnssSigL1S uint32 = 1 << 18 // QZSS L1S
	GnssSigL2  uint32 = 1 << 20 // GPS/QZSS L2C, Galileo E5a, BeiDou B2I, GLONASS L2
	GnssSigL5  uint32 = 1 << 21 // GPS/QZSS L5, Galileo E5b
	GnssSigB2A uint32 = 1 << 23
)

// GnssBlock configures one constellation of a CfgGnss message.
type GnssBlock struct {
	GNSSID   byte   // GNSSID constants
	ResTrkCh byte   // channels reserved for the constellation
	MaxTrkCh byte   // channels it may use at most
	Flags    uint32 // GnssEnable and GnssSig bits
}

// CfgGnss configures which constellations the receiver tracks and how the
// channels are shared between them. NumTrkChUse is 0xFF for "all available".
// Deprecated in protocol version 23 in favor of the CfgVal messages.
type CfgGnss struct {
	MsgVer      byte
	NumTrkChHw  byte // hardware channel limit, read only
	NumTrkChUse byte
	Blocks      []GnssBlock // one per constellation
}

func (*CfgGnss) Class() byte { return ClassCFG }
func (*CfgGnss) ID() byte    { return MsgCfgGnss }

func (m *CfgGnss) MarshalBinary() ([]byte, error) {
	b := make([]byte, 4, 4+8*len(m.Blocks))
	b[0], b[1], b[2], b[3] = m.MsgVer, m.NumTrkChHw, m.NumTrkChUse, byte(len(m.Blocks))
	for _, blk := range m.Blocks {
		b = append(b, blk.GNSSID, blk.ResTrkCh, blk.MaxTrkCh, 0)
		b = append(b, byte(blk.Flags), byte(blk.Flags>>8), byte(blk.Flags>>16), byte(blk.Flags>>24))
	}
	return b, nil
}

func (m *CfgGnss) UnmarshalBinary(b []byte) error {
	if len(b) < 4 || (len(b)-4)%8 != 0 {
		return fmt.Errorf("ubx: CFG-GNSS payload is %d bytes, want 4 plus 8-byte blocks", len(b))
	}
	m.MsgVer, m.NumTrkChHw, m.NumTrkChUse = b[0], b[1], b[2]
	n := int(b[3])
	if 4+8*n > len(b) {
		return fmt.Errorf("ubx: CFG-GNSS lists %d constellations, payload holds %d", n, (len(b)-4)/8)
	}
	m.Blocks = m.Blocks[:0]
	for i := range n {
		off := 4 + 8*i
		m.Blocks = append(m.Blocks, GnssBlock{
			GNSSID:   b[off],
			ResTrkCh: b[off+1],
			MaxTrkCh: b[off+2],
			Flags:    u32(b, off+4),
		})
	}
	return nil
}

// Protocols for CfgInf.ProtocolID.
const (
	InfProtoUBX  byte = 0
	InfProtoNMEA byte = 1 // INF messages sent as NMEA TXT sentences
)

// INF level bits for CfgInf.Masks.
const (
	InfMaskError   byte = 1 << 0
	InfMaskWarning byte = 1 << 1
	InfMaskNotice  byte = 1 << 2
	InfMaskTest    byte = 1 << 3
	InfMaskDebug   byte = 1 << 4
)

// CfgInf selects which INF levels the receiver sends in one protocol, per
// port. Masks has no entries in the poll and six in a set, one per port in
// PortDDC order (the sixth is reserved). Setting every NMEA mask to zero turns
// off TXT sentences.
type CfgInf struct {
	ProtocolID byte // InfProto constants
	Masks      []byte
}

func (*CfgInf) Class() byte { return ClassCFG }
func (*CfgInf) ID() byte    { return MsgCfgInf }

func (m *CfgInf) MarshalBinary() ([]byte, error) {
	switch len(m.Masks) {
	case 0:
		return []byte{m.ProtocolID}, nil
	case 6:
		b := make([]byte, 4, 10)
		b[0] = m.ProtocolID
		return append(b, m.Masks...), nil
	}
	return nil, fmt.Errorf("ubx: CFG-INF needs 0 (poll) or 6 (per port) masks, got %d", len(m.Masks))
}

// UnmarshalBinary decodes the first protocol block of a response; receivers
// answer a poll with one block for the polled protocol.
func (m *CfgInf) UnmarshalBinary(b []byte) error {
	if len(b) < 1 {
		return errShort("CFG-INF", len(b), 1)
	}
	m.ProtocolID = b[0]
	m.Masks = nil
	if len(b) >= 10 {
		m.Masks = append([]byte(nil), b[4:10]...)
	}
	return nil
}

// Low power modes for CfgRxm.LPMode.
const (
	RxmContinuous byte = 0
	RxmPowerSave  byte = 1
)

// CfgRxm selects the power mode of generation 6 through 8 receivers.
type CfgRxm struct {
	LPMode byte // Rxm constants
}

func (*CfgRxm) Class() byte { return ClassCFG }
func (*CfgRxm) ID() byte    { return MsgCfgRxm }

func (m *CfgRxm) MarshalBinary() ([]byte, error) {
	// The first byte is reserved and must be 8.
	return []byte{8, m.LPMode}, nil
}

func (m *CfgRxm) UnmarshalBinary(b []byte) error {
	if len(b) < 2 {
		return errShort("CFG-RXM", len(b), 2)
	}
	m.LPMode = b[1]
	return nil
}

// CfgItfm.Config bits. The rest of Config and Config2 hold thresholds and
// reserved bits the receiver expects unchanged, so set the enable bit on a
// polled value or start from the defaults.
const (
	ItfmEnable         uint32 = 1 << 31
	ItfmDefaultConfig  uint32 = 0x2D62ACF3 // thresholds and reserved bits, disabled
	ItfmDefaultConfig2 uint32 = 0x0000031E
)

// CfgItfm configures jamming and interference monitoring.
type CfgItfm struct {
	Config  uint32 // ItfmEnable and thresholds
	Config2 uint32 // antenna setting and reserved bits
}

func (*CfgItfm) Class() byte { return ClassCFG }
func (*CfgItfm) ID() byte    { return MsgCfgItfm }

func (m *CfgItfm) MarshalBinary() ([]byte, error) {
	b := make([]byte, 8)
	p32(b, 0, m.Config)
	p32(b, 4, m.Config2)
	return b, nil
}

func (m *CfgItfm) UnmarshalBinary(b []byte) error {
	if len(b) < 8 {
		return errShort("CFG-ITFM", len(b), 8)
	}
	m.Config = u32(b, 0)
	m.Config2 = u32(b, 4)
	return nil
}

// NMEA protocol versions for CfgNmea.NMEAVersion.
const (
	NMEAVersion21  byte = 0x21
	NMEAVersion23  byte = 0x23
	NMEAVersion40  byte = 0x40
	NMEAVersion41  byte = 0x41
	NMEAVersion411 byte = 0x4B
)

// CfgNmea configures the receiver's NMEA output. The payload is 4 bytes on
// generation 6, 12 on generation 7, and 20 on generation 8; Form holds the
// length decoded and picks the one encoded, 20 when zero. Change a polled
// value rather than build one so the receiver gets the form it knows.
type CfgNmea struct {
	Form         int // payload length: 4, 12, or 20
	Filter       byte
	NMEAVersion  byte // NMEAVersion constants
	NumSV        byte // satellites per GSV run, 0 for no limit
	Flags        byte
	GNSSToFilter uint32
	SVNumbering  byte
	MainTalkerID byte
	GSVTalkerID  byte
	BdsTalkerID  [2]byte
}

func (*CfgNmea) Class() byte { return ClassCFG }
func (*CfgNmea) ID() byte    { return MsgCfgNmea }

func (m *CfgNmea) MarshalBinary() ([]byte, error) {
	form := m.Form
	if form == 0 {
		form = 20
	}
	if form != 4 && form != 12 && form != 20 {
		return nil, fmt.Errorf("ubx: CFG-NMEA form is 4, 12, or 20 bytes, not %d", form)
	}
	b := make([]byte, form)
	b[0], b[1], b[2], b[3] = m.Filter, m.NMEAVersion, m.NumSV, m.Flags
	if form >= 12 {
		p32(b, 4, m.GNSSToFilter)
		b[8], b[9], b[10] = m.SVNumbering, m.MainTalkerID, m.GSVTalkerID
	}
	if form == 20 {
		b[11] = 1 // message version
		b[12], b[13] = m.BdsTalkerID[0], m.BdsTalkerID[1]
	}
	return b, nil
}

func (m *CfgNmea) UnmarshalBinary(b []byte) error {
	if len(b) < 4 {
		return errShort("CFG-NMEA", len(b), 4)
	}
	*m = CfgNmea{Form: 4, Filter: b[0], NMEAVersion: b[1], NumSV: b[2], Flags: b[3]}
	if len(b) >= 12 {
		m.Form = 12
		m.GNSSToFilter = u32(b, 4)
		m.SVNumbering, m.MainTalkerID, m.GSVTalkerID = b[8], b[9], b[10]
	}
	if len(b) >= 20 {
		m.Form = 20
		m.BdsTalkerID = [2]byte{b[12], b[13]}
	}
	return nil
}
