package ubx

// AckAck reports that the receiver accepted the CFG message named by ClsID and
// MsgID. Receivers acknowledge CFG inputs, and u-blox-protocol clones reject
// messages they do not implement with an AckNak instead.
type AckAck struct {
	ClsID byte
	MsgID byte
}

func (*AckAck) Class() byte { return ClassACK }
func (*AckAck) ID() byte    { return MsgAckAck }

func (m *AckAck) MarshalBinary() ([]byte, error) {
	return []byte{m.ClsID, m.MsgID}, nil
}

func (m *AckAck) UnmarshalBinary(b []byte) error {
	if len(b) < 2 {
		return errShort("ACK-ACK", len(b), 2)
	}
	m.ClsID, m.MsgID = b[0], b[1]
	return nil
}

// AckNak reports that the receiver rejected the CFG message named by ClsID and
// MsgID.
type AckNak struct {
	ClsID byte
	MsgID byte
}

func (*AckNak) Class() byte { return ClassACK }
func (*AckNak) ID() byte    { return MsgAckNak }

func (m *AckNak) MarshalBinary() ([]byte, error) {
	return []byte{m.ClsID, m.MsgID}, nil
}

func (m *AckNak) UnmarshalBinary(b []byte) error {
	if len(b) < 2 {
		return errShort("ACK-NAK", len(b), 2)
	}
	m.ClsID, m.MsgID = b[0], b[1]
	return nil
}
