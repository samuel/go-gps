package ubx

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Item is one configuration item: a generation 9 and later key and its raw
// little-endian value. The key encodes the value size, so a bit key carries
// 0 or 1 in one byte.
type Item struct {
	Key   Key
	Value uint64
}

// nextItem decodes one key-value pair and returns what follows it.
func nextItem(b []byte) (Item, []byte, error) {
	if len(b) < 4 {
		return Item{}, nil, errShort("CFG-VALSET item", len(b), 4)
	}
	key := Key(u32(b, 0))
	size := key.Size()
	if size == 0 {
		return Item{}, nil, fmt.Errorf("ubx: item key %#08x has an unknown value size", uint32(key))
	}
	if len(b) < 4+size {
		return Item{}, nil, errShort("CFG-VALSET item", len(b), 4+size)
	}
	var v uint64
	switch size {
	case 1:
		v = uint64(b[4])
	case 2:
		v = uint64(u16(b, 4))
	case 4:
		v = uint64(u32(b, 4))
	case 8:
		v = binary.LittleEndian.Uint64(b[4:])
	}
	return Item{Key: key, Value: v}, b[4+size:], nil
}

func appendItem(b []byte, it Item) ([]byte, error) {
	b = binary.LittleEndian.AppendUint32(b, uint32(it.Key))
	switch it.Key.Size() {
	case 1:
		return append(b, byte(it.Value)), nil
	case 2:
		return binary.LittleEndian.AppendUint16(b, uint16(it.Value)), nil
	case 4:
		return binary.LittleEndian.AppendUint32(b, uint32(it.Value)), nil
	case 8:
		return binary.LittleEndian.AppendUint64(b, it.Value), nil
	}
	return nil, fmt.Errorf("ubx: item key %#08x has an unknown value size", uint32(it.Key))
}

// Layers for CfgValset and CfgValdel (a bitmask).
const (
	LayerRAM byte = 1 << iota
	LayerBBR
	LayerFlash
)

// Layers for CfgValget (an index, not a bitmask).
const (
	ValGetRAM     byte = 0
	ValGetBBR     byte = 1
	ValGetFlash   byte = 2
	ValGetDefault byte = 7
)

// Transaction modes for CfgValset and CfgValdel. A receiver applies a
// multi-message transaction atomically.
const (
	TransactionNone     byte = 0
	TransactionStart    byte = 1
	TransactionContinue byte = 2
	TransactionEnd      byte = 3
)

// CfgValset sets configuration items by key on the layers in Layers. Version
// 0x01 enables transactions on generation 10 receivers; earlier ones take 0.
type CfgValset struct {
	Version     byte
	Layers      byte // Layer bits
	Transaction byte // Transaction constants
	Items       []Item
}

func (*CfgValset) Class() byte { return ClassCFG }
func (*CfgValset) ID() byte    { return MsgCfgValset }

func (m *CfgValset) MarshalBinary() ([]byte, error) {
	b := make([]byte, 4, 4+12*len(m.Items))
	b[0], b[1], b[2], b[3] = m.Version, m.Layers, m.Transaction, 0
	var err error
	for _, it := range m.Items {
		if b, err = appendItem(b, it); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func (m *CfgValset) UnmarshalBinary(b []byte) error {
	if len(b) < 4 {
		return errShort("CFG-VALSET", len(b), 4)
	}
	m.Version, m.Layers, m.Transaction = b[0], b[1], b[2]
	m.Items = m.Items[:0]
	rest := b[4:]
	for len(rest) > 0 {
		it, tail, err := nextItem(rest)
		if err != nil {
			return err
		}
		m.Items = append(m.Items, it)
		rest = tail
	}
	return nil
}

// CfgValget reads configuration items by key. A request carries Keys, all
// from one Layer, starting at Position (0 unless continuing an earlier
// answer); the response carries Items instead. A receiver acknowledges a
// request for unknown keys with an AckNak.
type CfgValget struct {
	Layer    byte   // ValGet constants
	Position uint16 // offset to continue a response from
	Keys     []Key  // request
	Items    []Item // response
}

func (*CfgValget) Class() byte { return ClassCFG }
func (*CfgValget) ID() byte    { return MsgCfgValget }

func (m *CfgValget) MarshalBinary() ([]byte, error) {
	if len(m.Items) > 0 && len(m.Keys) > 0 {
		return nil, errors.New("ubx: CFG-VALGET carries keys in a request or items in a response, not both")
	}
	var b []byte
	if len(m.Items) > 0 {
		b = make([]byte, 4, 4+12*len(m.Items))
		b[0], b[1] = 1, m.Layer
		p16(b, 2, m.Position)
		var err error
		for _, it := range m.Items {
			if b, err = appendItem(b, it); err != nil {
				return nil, err
			}
		}
		return b, nil
	}
	b = make([]byte, 4, 4+4*len(m.Keys))
	b[0], b[1] = 0, m.Layer
	p16(b, 2, m.Position)
	for _, k := range m.Keys {
		b = binary.LittleEndian.AppendUint32(b, uint32(k))
	}
	return b, nil
}

func (m *CfgValget) UnmarshalBinary(b []byte) error {
	if len(b) < 4 {
		return errShort("CFG-VALGET", len(b), 4)
	}
	m.Layer = b[1]
	m.Position = u16(b, 2)
	m.Keys, m.Items = m.Keys[:0], m.Items[:0]
	switch b[0] {
	case 0:
		if (len(b)-4)%4 != 0 {
			return fmt.Errorf("ubx: CFG-VALGET payload is %d bytes, want 4 plus 4-byte keys", len(b))
		}
		for rest := b[4:]; len(rest) > 0; rest = rest[4:] {
			m.Keys = append(m.Keys, Key(u32(rest, 0)))
		}
		return nil
	case 1:
		rest := b[4:]
		for len(rest) > 0 {
			it, tail, err := nextItem(rest)
			if err != nil {
				return err
			}
			m.Items = append(m.Items, it)
			rest = tail
		}
		return nil
	}
	return fmt.Errorf("ubx: CFG-VALGET version %d is neither a request (0) nor a response (1)", b[0])
}

// CfgValdel deletes configuration items from the layers in Layers, restoring
// their defaults. Generation 10 receivers take version 0x01, earlier ones 0.
type CfgValdel struct {
	Version     byte
	Layers      byte // Layer bits
	Transaction byte // Transaction constants
	Keys        []Key
}

func (*CfgValdel) Class() byte { return ClassCFG }
func (*CfgValdel) ID() byte    { return MsgCfgValdel }

func (m *CfgValdel) MarshalBinary() ([]byte, error) {
	b := make([]byte, 4, 4+4*len(m.Keys))
	b[0], b[1], b[2], b[3] = m.Version, m.Layers, m.Transaction, 0
	for _, k := range m.Keys {
		b = binary.LittleEndian.AppendUint32(b, uint32(k))
	}
	return b, nil
}

func (m *CfgValdel) UnmarshalBinary(b []byte) error {
	if len(b) < 4 || (len(b)-4)%4 != 0 {
		return fmt.Errorf("ubx: CFG-VALDEL payload is %d bytes, want 4 plus 4-byte keys", len(b))
	}
	m.Version, m.Layers, m.Transaction = b[0], b[1], b[2]
	m.Keys = m.Keys[:0]
	for rest := b[4:]; len(rest) > 0; rest = rest[4:] {
		m.Keys = append(m.Keys, Key(u32(rest, 0)))
	}
	return nil
}
