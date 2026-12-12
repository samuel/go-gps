// Package ubx encodes and decodes u-blox binary (UBX) protocol messages.
//
// A UBX frame is sync bytes 0xB5 0x62, a class, a message ID, a 2-byte payload
// length, the payload, and an 8-bit Fletcher checksum. The stream package
// splits a byte stream into verified frames; this package turns payloads into
// typed messages and back. It does no I/O: reading frames from a port and
// writing them is stream plus the sources, and interactive device control is
// the ublox package.
//
// The protocol varies across receiver generations. Where payloads differ, the
// types encode and decode every form: CFG-MSG is 3 bytes on generation 6 and
// 8 bytes on generation 8 and later, CFG-CFG is 12 or 13 bytes, NAV-PVT is
// 84 or 92 bytes, RXM-PMREQ is 8 or 16 bytes. Choose a form by the protocol
// version the receiver reports (MON-VER's PROTVER extension) or by probing.
package ubx

import (
	"encoding"
	"encoding/binary"
	"fmt"

	"samuelks.com/gps/stream"
)

// Message is a UBX message. MarshalBinary returns the payload without sync
// bytes, length, or checksum; Append wraps a payload in a complete frame.
type Message interface {
	Class() byte
	ID() byte
	encoding.BinaryMarshaler
	encoding.BinaryUnmarshaler
}

var (
	_ Message = (*Raw)(nil)
	_ Message = (*AckAck)(nil)
	_ Message = (*AckNak)(nil)
	_ Message = (*Inf)(nil)
	_ Message = (*MonVer)(nil)
	_ Message = (*NavDop)(nil)
	_ Message = (*NavPvt)(nil)
	_ Message = (*NavSat)(nil)
	_ Message = (*NavStatus)(nil)
	_ Message = (*NavTimeGPS)(nil)
	_ Message = (*NavTimeUTC)(nil)
	_ Message = (*CfgCfg)(nil)
	_ Message = (*CfgGnss)(nil)
	_ Message = (*CfgInf)(nil)
	_ Message = (*CfgItfm)(nil)
	_ Message = (*CfgMsg)(nil)
	_ Message = (*CfgNav5)(nil)
	_ Message = (*CfgNmea)(nil)
	_ Message = (*CfgPrt)(nil)
	_ Message = (*CfgRate)(nil)
	_ Message = (*CfgRst)(nil)
	_ Message = (*CfgRxm)(nil)
	_ Message = (*CfgValdel)(nil)
	_ Message = (*CfgValget)(nil)
	_ Message = (*CfgValset)(nil)
	_ Message = (*RxmPMReq)(nil)
	_ Message = (*NavRelPosNED)(nil)
	_ Message = (*TimTp)(nil)
	_ Message = (*HnrPvt)(nil)
	_ Message = (*HnrAtt)(nil)
	_ Message = (*CfgHnr)(nil)
	_ Message = (*EsfIns)(nil)
	_ Message = (*EsfStatus)(nil)
	_ Message = (*EsfMeas)(nil)
)

// Raw is a message without a typed form, or a hand-built payload. Payload
// shares the caller's buffer: UnmarshalBinary does not copy it.
type Raw struct {
	ClsID   byte
	MsgID   byte
	Payload []byte
}

func (m *Raw) Class() byte                    { return m.ClsID }
func (m *Raw) ID() byte                       { return m.MsgID }
func (m *Raw) MarshalBinary() ([]byte, error) { return m.Payload, nil }
func (m *Raw) UnmarshalBinary(b []byte) error { m.Payload = b; return nil }

// Append appends the complete UBX frame for msg to dst: sync bytes, class,
// ID, length, payload, and checksum. Payloads are not copied into a fixed
// buffer, so any size up to stream.MaxUBXPayload encodes.
func Append(dst []byte, msg Message) ([]byte, error) {
	payload, err := msg.MarshalBinary()
	if err != nil {
		return dst, err
	}
	return stream.AppendUBX(dst, msg.Class(), msg.ID(), payload)
}

// Decode unmarshals a verified payload into the typed message for its class
// and ID; messages without a typed form decode to Raw. Fixed-length payloads
// may carry extra bytes, which the receivers add across firmware versions
// and this package ignores, but not too few.
func Decode(cls, id byte, payload []byte) (Message, error) {
	msg := message(cls, id)
	if err := msg.UnmarshalBinary(payload); err != nil {
		return nil, err
	}
	return msg, nil
}

// message returns the zero message for a class and ID, Raw when unknown.
func message(cls, id byte) Message {
	switch cls {
	case ClassACK:
		switch id {
		case MsgAckAck:
			return &AckAck{}
		case MsgAckNak:
			return &AckNak{}
		}
	case ClassCFG:
		switch id {
		case MsgCfgCfg:
			return &CfgCfg{}
		case MsgCfgGnss:
			return &CfgGnss{}
		case MsgCfgHnr:
			return &CfgHnr{}
		case MsgCfgInf:
			return &CfgInf{}
		case MsgCfgItfm:
			return &CfgItfm{}
		case MsgCfgMsg:
			return &CfgMsg{}
		case MsgCfgNav5:
			return &CfgNav5{}
		case MsgCfgNmea:
			return &CfgNmea{}
		case MsgCfgPrt:
			return &CfgPrt{}
		case MsgCfgRate:
			return &CfgRate{}
		case MsgCfgRst:
			return &CfgRst{}
		case MsgCfgRxm:
			return &CfgRxm{}
		case MsgCfgValdel:
			return &CfgValdel{}
		case MsgCfgValget:
			return &CfgValget{}
		case MsgCfgValset:
			return &CfgValset{}
		}
	case ClassINF:
		return &Inf{Level: id}
	case ClassMON:
		if id == MsgMonVer {
			return &MonVer{}
		}
	case ClassNAV:
		switch id {
		case MsgNavDop:
			return &NavDop{}
		case MsgNavPvt:
			return &NavPvt{}
		case MsgNavSat:
			return &NavSat{}
		case MsgNavStatus:
			return &NavStatus{}
		case MsgNavTimeGPS:
			return &NavTimeGPS{}
		case MsgNavTimeUTC:
			return &NavTimeUTC{}
		case MsgNavRelPosNED:
			return &NavRelPosNED{}
		}
	case ClassTIM:
		if id == MsgTimTp {
			return &TimTp{}
		}
	case ClassHNR:
		switch id {
		case MsgHnrPvt:
			return &HnrPvt{}
		case MsgHnrAtt:
			return &HnrAtt{}
		}
	case ClassESF:
		switch id {
		case MsgEsfIns:
			return &EsfIns{}
		case MsgEsfStatus:
			return &EsfStatus{}
		case MsgEsfMeas:
			return &EsfMeas{}
		}
	case ClassRXM:
		if id == MsgRxmPMReq {
			return &RxmPMReq{}
		}
	}
	return &Raw{ClsID: cls, MsgID: id}
}

// Poll returns the request that queries the current value of msg: the same
// class and ID with the selector payload the protocol requires, which is none
// for most messages, the message key for CFG-MSG, the port ID for CFG-PRT, and
// the protocol for CFG-INF.
func Poll(msg Message) *Raw {
	var payload []byte
	switch m := msg.(type) {
	case *CfgMsg:
		payload = []byte{m.MsgClass, m.MsgID}
	case *CfgPrt:
		payload = []byte{m.PortID}
	case *CfgInf:
		payload = []byte{m.ProtocolID}
	}
	return &Raw{ClsID: msg.Class(), MsgID: msg.ID(), Payload: payload}
}

// Message classes.
const (
	ClassNAV = 0x01 // navigation results: position, velocity, time, satellites
	ClassRXM = 0x02 // receiver management
	ClassINF = 0x04 // text notices
	ClassACK = 0x05 // acknowledgements to CFG input messages
	ClassCFG = 0x06 // configuration input
	ClassMON = 0x0A // monitoring
	ClassAID = 0x0B // AssistNow aiding, removed in generation 9
	ClassTIM = 0x0D // timing products
	ClassESF = 0x10 // external sensor fusion, dead reckoning
	ClassLOG = 0x21 // logging
	ClassSEC = 0x27 // security
	ClassHNR = 0x28 // high rate navigation

	// ClassNMEA is not the class of a frame: CFG-MSG and the generation 9
	// and later message rate keys address NMEA sentences through it.
	ClassNMEA = 0xF0
)

// Message IDs.
const (
	MsgAckAck byte = 0x01
	MsgAckNak byte = 0x00

	MsgCfgPrt    byte = 0x00
	MsgCfgMsg    byte = 0x01
	MsgCfgInf    byte = 0x02
	MsgCfgRst    byte = 0x04
	MsgCfgRate   byte = 0x08
	MsgCfgCfg    byte = 0x09
	MsgCfgRxm    byte = 0x11
	MsgCfgNmea   byte = 0x17
	MsgCfgNav5   byte = 0x24
	MsgCfgItfm   byte = 0x39
	MsgCfgGnss   byte = 0x3E
	MsgCfgHnr    byte = 0x5C
	MsgCfgValset byte = 0x8A
	MsgCfgValget byte = 0x8B
	MsgCfgValdel byte = 0x8C

	MsgInfError   byte = 0x00
	MsgInfWarning byte = 0x01
	MsgInfNotice  byte = 0x02
	MsgInfTest    byte = 0x03
	MsgInfDebug   byte = 0x04
	MsgInfUser    byte = 0x05

	MsgMonVer byte = 0x04

	MsgNavPosecef   byte = 0x01
	MsgNavPosllh    byte = 0x02
	MsgNavStatus    byte = 0x03
	MsgNavDop       byte = 0x04
	MsgNavSol       byte = 0x06
	MsgNavPvt       byte = 0x07
	MsgNavVelecef   byte = 0x11
	MsgNavVelned    byte = 0x12
	MsgNavTimeGPS   byte = 0x20
	MsgNavTimeUTC   byte = 0x21
	MsgNavClock     byte = 0x22
	MsgNavSVInfo    byte = 0x30
	MsgNavSat       byte = 0x35
	MsgNavRelPosNED byte = 0x3C

	MsgTimTp byte = 0x01

	MsgEsfMeas   byte = 0x02
	MsgEsfStatus byte = 0x10
	MsgEsfIns    byte = 0x15

	MsgHnrPvt byte = 0x00
	MsgHnrAtt byte = 0x01

	MsgRxmPMReq byte = 0x41

	// NMEA sentence IDs for ClassNMEA.
	MsgNmeaGGA byte = 0x00
	MsgNmeaGLL byte = 0x01
	MsgNmeaGSA byte = 0x02
	MsgNmeaGSV byte = 0x03
	MsgNmeaRMC byte = 0x04
	MsgNmeaVTG byte = 0x05
	MsgNmeaGST byte = 0x07
	MsgNmeaZDA byte = 0x08
	MsgNmeaGBS byte = 0x09
	MsgNmeaTXT byte = 0x41
)

// GNSSID values, used by NavSat satellites and CfgGnss blocks.
const (
	GNSSIDGPS     byte = 0
	GNSSIDSBAS    byte = 1
	GNSSIDGalileo byte = 2
	GNSSIDBeiDou  byte = 3
	GNSSIDIMES    byte = 4
	GNSSIDQZSS    byte = 5
	GNSSIDGLONASS byte = 6
	GNSSIDNavIC   byte = 7
)

// Ports, used by CfgPrt and the message rate keys.
const (
	PortDDC   = 0 // I2C, the license-free name in the u-blox documents
	PortUART1 = 1
	PortUART2 = 2
	PortUSB   = 3
	PortSPI   = 4
)

func errShort(name string, got, want int) error {
	return fmt.Errorf("ubx: %s payload is %d bytes, want at least %d", name, got, want)
}

func u16(b []byte, off int) uint16 { return binary.LittleEndian.Uint16(b[off:]) }
func i16(b []byte, off int) int16  { return int16(binary.LittleEndian.Uint16(b[off:])) }
func u32(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off:]) }
func i32(b []byte, off int) int32  { return int32(binary.LittleEndian.Uint32(b[off:])) }

func p16(b []byte, off int, v uint16) { binary.LittleEndian.PutUint16(b[off:], v) }
func p32(b []byte, off int, v uint32) { binary.LittleEndian.PutUint32(b[off:], v) }

// cstr returns b up to its first NUL byte.
func cstr(b []byte) string {
	if i := indexNul(b); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

func indexNul(b []byte) int {
	for i, c := range b {
		if c == 0 {
			return i
		}
	}
	return -1
}
