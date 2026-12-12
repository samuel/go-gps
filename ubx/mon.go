package ubx

import "fmt"

// MonVer reports the receiver's software and hardware versions followed by
// extension strings (MOD, PROTVER, FWVER, and the like). The PROTVER
// extension identifies the protocol version, which picks the message forms
// other payloads come in; receivers before protocol version 15 do not send it,
// and u-blox-protocol clones answer the poll with an AckNak.
type MonVer struct {
	SW         string   // software version, 30 bytes
	HW         string   // hardware version, 10 bytes
	Extensions []string // 30-byte blocks after the versions
}

func (*MonVer) Class() byte { return ClassMON }
func (*MonVer) ID() byte    { return MsgMonVer }

func (m *MonVer) MarshalBinary() ([]byte, error) {
	b := make([]byte, 0, 40+30*len(m.Extensions))
	b = appendFixed(b, m.SW, 30)
	b = appendFixed(b, m.HW, 10)
	for _, e := range m.Extensions {
		b = appendFixed(b, e, 30)
	}
	return b, nil
}

func (m *MonVer) UnmarshalBinary(b []byte) error {
	if len(b) < 40 {
		return errShort("MON-VER", len(b), 40)
	}
	if n := (len(b) - 40) % 30; n != 0 {
		return fmt.Errorf("ubx: MON-VER has %d bytes of a 30-byte extension", n)
	}
	m.SW = cstr(b[0:30])
	m.HW = cstr(b[30:40])
	m.Extensions = m.Extensions[:0]
	for ext := b[40:]; len(ext) > 0; ext = ext[30:] {
		m.Extensions = append(m.Extensions, cstr(ext[:30]))
	}
	return nil
}

// appendFixed appends s NUL-padded to n bytes, or truncated if it is longer.
func appendFixed(b []byte, s string, n int) []byte {
	for i := range n {
		var c byte
		if i < len(s) {
			c = s[i]
		}
		b = append(b, c)
	}
	return b
}
