package ubx

// PMReq flags.
const (
	PMReqBackup uint32 = 1 << 1 // enter backup mode for Duration
	PMReqForce  uint32 = 1 << 2 // enter backup even while USB is connected
)

// Wake-up sources for the 16-byte form of RxmPMReq.
const (
	PMReqWakeupUartRx  uint32 = 1 << 3
	PMReqWakeupExtInt0 uint32 = 1 << 5
	PMReqWakeupExtInt1 uint32 = 1 << 6
	PMReqWakeupSpiCS   uint32 = 1 << 7
)

// RxmPMReq puts the receiver into a low power state for Duration ms, or until
// a further request when Duration is 0. MarshalBinary emits the 8-byte form
// unless Wakeup is set, which requires the 16-byte form of generation 8 and
// later.
type RxmPMReq struct {
	Duration uint32 // ms
	Flags    uint32 // PMReq bits
	Wakeup   uint32 // PMReqWakeup bits
}

func (*RxmPMReq) Class() byte { return ClassRXM }
func (*RxmPMReq) ID() byte    { return MsgRxmPMReq }

func (m *RxmPMReq) MarshalBinary() ([]byte, error) {
	if m.Wakeup == 0 {
		b := make([]byte, 8)
		p32(b, 0, m.Duration)
		p32(b, 4, m.Flags)
		return b, nil
	}
	b := make([]byte, 16) // version 0, 3 reserved bytes
	p32(b, 4, m.Duration)
	p32(b, 8, m.Flags)
	p32(b, 12, m.Wakeup)
	return b, nil
}

func (m *RxmPMReq) UnmarshalBinary(b []byte) error {
	switch {
	case len(b) < 8:
		if len(b) < 4 {
			return errShort("RXM-PMREQ", len(b), 4)
		}
		m.Duration, m.Flags, m.Wakeup = u32(b, 0), 0, 0
		return nil
	case len(b) < 16:
		m.Duration, m.Flags = u32(b, 0), u32(b, 4)
		m.Wakeup = 0
		return nil
	}
	m.Duration = u32(b, 4)
	m.Flags = u32(b, 8)
	m.Wakeup = u32(b, 12)
	return nil
}
