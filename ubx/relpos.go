package ubx

// NavRelPosNED is the position of a moving base or rover relative to its reference station, in
// north, east, down coordinates. Version 0 (generation 8 high precision receivers) is 40 bytes;
// version 1 (generation 9) is 64 bytes and adds the baseline length and heading.
// MarshalBinary writes the form Version selects.
type NavRelPosNED struct {
	Version      uint8
	RefStationID uint16
	ITOW         uint32
	RelPosN      int32 // cm
	RelPosE      int32 // cm
	RelPosD      int32 // cm
	RelPosLength int32 // cm, version 1
	Heading      int32 // 1e-5 degrees, version 1
	RelPosHPN    int8  // 0.1 mm, added to RelPosN
	RelPosHPE    int8
	RelPosHPD    int8
	RelPosHPLen  int8   // version 1
	AccN         uint32 // 0.1 mm
	AccE         uint32
	AccD         uint32
	AccLength    uint32 // 0.1 mm, version 1
	AccHeading   uint32 // 1e-5 degrees, version 1
	Flags        uint32 // RelPos bits
}

// NavRelPosNED.Flags bits.
const (
	RelPosGNSSFixOK    uint32 = 1 << 0
	RelPosDiffSoln     uint32 = 1 << 1
	RelPosValid        uint32 = 1 << 2
	RelPosCarrSolnMask uint32 = 0x18 // bits 3..4: 1 float, 2 fixed
	RelPosIsMoving     uint32 = 1 << 5
	RelPosRefPosMiss   uint32 = 1 << 6
	RelPosRefObsMiss   uint32 = 1 << 7
	RelPosHeadingValid uint32 = 1 << 8
	RelPosNormalized   uint32 = 1 << 9
)

const (
	relPosCarrSolnShift = 3
	relPosV0Len         = 40
	relPosV1Len         = 64
)

// CarrierSolution returns 0 none, 1 float, or 2 fixed.
func (m *NavRelPosNED) CarrierSolution() uint8 {
	return uint8(m.Flags & RelPosCarrSolnMask >> relPosCarrSolnShift)
}

// North, East, and Down return the relative position in meters, high precision parts included.
func (m *NavRelPosNED) North() float64 { return float64(m.RelPosN)/100 + float64(m.RelPosHPN)/1e4 }
func (m *NavRelPosNED) East() float64  { return float64(m.RelPosE)/100 + float64(m.RelPosHPE)/1e4 }
func (m *NavRelPosNED) Down() float64  { return float64(m.RelPosD)/100 + float64(m.RelPosHPD)/1e4 }

func (*NavRelPosNED) Class() byte { return ClassNAV }
func (*NavRelPosNED) ID() byte    { return MsgNavRelPosNED }

func (m *NavRelPosNED) MarshalBinary() ([]byte, error) {
	if m.Version == 0 {
		b := make([]byte, relPosV0Len)
		p16(b, 2, m.RefStationID)
		p32(b, 4, m.ITOW)
		p32(b, 8, uint32(m.RelPosN))
		p32(b, 12, uint32(m.RelPosE))
		p32(b, 16, uint32(m.RelPosD))
		b[20], b[21], b[22] = byte(m.RelPosHPN), byte(m.RelPosHPE), byte(m.RelPosHPD)
		p32(b, 24, m.AccN)
		p32(b, 28, m.AccE)
		p32(b, 32, m.AccD)
		p32(b, 36, m.Flags)
		return b, nil
	}
	b := make([]byte, relPosV1Len)
	b[0] = m.Version
	p16(b, 2, m.RefStationID)
	p32(b, 4, m.ITOW)
	p32(b, 8, uint32(m.RelPosN))
	p32(b, 12, uint32(m.RelPosE))
	p32(b, 16, uint32(m.RelPosD))
	p32(b, 20, uint32(m.RelPosLength))
	p32(b, 24, uint32(m.Heading))
	b[32], b[33], b[34], b[35] = byte(m.RelPosHPN), byte(m.RelPosHPE), byte(m.RelPosHPD), byte(m.RelPosHPLen)
	p32(b, 36, m.AccN)
	p32(b, 40, m.AccE)
	p32(b, 44, m.AccD)
	p32(b, 48, m.AccLength)
	p32(b, 52, m.AccHeading)
	p32(b, 60, m.Flags)
	return b, nil
}

func (m *NavRelPosNED) UnmarshalBinary(b []byte) error {
	if len(b) < 1 {
		return errShort("NAV-RELPOSNED", 0, relPosV0Len)
	}
	*m = NavRelPosNED{Version: b[0]}
	if m.Version == 0 {
		if len(b) < relPosV0Len {
			return errShort("NAV-RELPOSNED", len(b), relPosV0Len)
		}
		m.RefStationID, m.ITOW = u16(b, 2), u32(b, 4)
		m.RelPosN, m.RelPosE, m.RelPosD = i32(b, 8), i32(b, 12), i32(b, 16)
		m.RelPosHPN, m.RelPosHPE, m.RelPosHPD = int8(b[20]), int8(b[21]), int8(b[22])
		m.AccN, m.AccE, m.AccD = u32(b, 24), u32(b, 28), u32(b, 32)
		m.Flags = u32(b, 36)
		return nil
	}
	if len(b) < relPosV1Len {
		return errShort("NAV-RELPOSNED", len(b), relPosV1Len)
	}
	m.RefStationID, m.ITOW = u16(b, 2), u32(b, 4)
	m.RelPosN, m.RelPosE, m.RelPosD = i32(b, 8), i32(b, 12), i32(b, 16)
	m.RelPosLength, m.Heading = i32(b, 20), i32(b, 24)
	m.RelPosHPN, m.RelPosHPE, m.RelPosHPD, m.RelPosHPLen = int8(b[32]), int8(b[33]), int8(b[34]), int8(b[35])
	m.AccN, m.AccE, m.AccD = u32(b, 36), u32(b, 40), u32(b, 44)
	m.AccLength, m.AccHeading = u32(b, 48), u32(b, 52)
	m.Flags = u32(b, 60)
	return nil
}

// TimTp describes the next time pulse: the time it marks and the quantization error of its
// edge. It arrives before the pulse it describes.
type TimTp struct {
	TowMS    uint32 // time pulse time of week, ms
	TowSubMS uint32 // sub-millisecond part, 2^-32 ms
	QErr     int32  // quantization error of the pulse, ps
	Week     uint16
	Flags    uint8 // TimTp bits
	RefInfo  uint8 // GNSS reference in bits 0..3, UTC standard in bits 4..7
}

// TimTp.Flags bits.
const (
	TimTpTimeBaseUTC  uint8 = 1 << 0 // otherwise GNSS time
	TimTpUTCAvailable uint8 = 1 << 1
	TimTpRAIMMask     uint8 = 0x0C   // bits 2..3
	TimTpQErrInvalid  uint8 = 1 << 4 // generation 9 and later
)

func (*TimTp) Class() byte { return ClassTIM }
func (*TimTp) ID() byte    { return MsgTimTp }

func (m *TimTp) MarshalBinary() ([]byte, error) {
	b := make([]byte, 16)
	p32(b, 0, m.TowMS)
	p32(b, 4, m.TowSubMS)
	p32(b, 8, uint32(m.QErr))
	p16(b, 12, m.Week)
	b[14], b[15] = m.Flags, m.RefInfo
	return b, nil
}

func (m *TimTp) UnmarshalBinary(b []byte) error {
	if len(b) < 16 {
		return errShort("TIM-TP", len(b), 16)
	}
	m.TowMS, m.TowSubMS, m.QErr = u32(b, 0), u32(b, 4), i32(b, 8)
	m.Week, m.Flags, m.RefInfo = u16(b, 12), b[14], b[15]
	return nil
}
