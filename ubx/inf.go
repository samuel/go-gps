package ubx

// Inf is a text notice from the receiver. The message ID carries the level:
// MsgInfError, MsgInfWarning, MsgInfNotice, MsgInfTest, MsgInfDebug, or
// MsgInfUser.
type Inf struct {
	Level byte
	Text  string
}

func (m *Inf) Class() byte { return ClassINF }
func (m *Inf) ID() byte    { return m.Level }

func (m *Inf) MarshalBinary() ([]byte, error) {
	b := make([]byte, 0, len(m.Text)+1)
	b = append(b, m.Text...)
	return append(b, 0), nil
}

func (m *Inf) UnmarshalBinary(b []byte) error {
	m.Text = cstr(b)
	return nil
}
