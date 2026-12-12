package serial

import (
	"cmp"
	"slices"

	"samuelks.com/serial"
)

// Kind is how likely a port is to have a GNSS receiver on it.
type Kind int

const (
	KindUnknown  Kind = iota // nothing identifies the device
	KindBridge               // a USB-serial bridge chip commonly used on GNSS modules
	KindReceiver             // a GNSS receiver's own USB interface
)

func (k Kind) String() string {
	switch k {
	case KindUnknown:
		return "unknown"
	case KindBridge:
		return "USB-serial bridge"
	case KindReceiver:
		return "GNSS receiver"
	}
	return "Kind(?)"
}

// PortInfo is a serial port with a guess at what is attached.
type PortInfo struct {
	serial.PortInfo
	Kind Kind
	// Device names the identified device, such as "u-blox" or "Prolific PL2303". Empty when Kind
	// is KindUnknown.
	Device string
}

type usbID struct {
	vendor, product uint16
}

// anyProduct matches every product of a vendor.
const anyProduct = 0xFFFF

var knownDevices = map[usbID]struct {
	kind Kind
	name string
}{
	{0x1546, anyProduct}: {KindReceiver, "u-blox"},
	{0x067B, 0x2303}:     {KindBridge, "Prolific PL2303"},
	{0x067B, 0x23A3}:     {KindBridge, "Prolific PL2303GC"},
	{0x10C4, 0xEA60}:     {KindBridge, "Silicon Labs CP210x"},
	{0x1A86, 0x7523}:     {KindBridge, "WCH CH340"},
	{0x1A86, 0x55D4}:     {KindBridge, "WCH CH9102"},
	{0x0403, 0x6001}:     {KindBridge, "FTDI FT232R"},
	{0x0403, 0x6015}:     {KindBridge, "FTDI FT231X"},
}

func identify(p serial.PortInfo) PortInfo {
	info := PortInfo{PortInfo: p}
	if p.USB == nil {
		return info
	}
	for _, id := range []usbID{{p.USB.VendorID, p.USB.ProductID}, {p.USB.VendorID, anyProduct}} {
		if d, ok := knownDevices[id]; ok {
			info.Kind = d.kind
			info.Device = d.name
			break
		}
	}
	return info
}

// Ports lists the system's serial ports, receivers first, then bridges, then the rest, each
// group in path order.
func Ports() ([]PortInfo, error) {
	ports, err := serial.Ports()
	if err != nil {
		return nil, err
	}
	out := make([]PortInfo, len(ports))
	for i, p := range ports {
		out[i] = identify(p)
	}
	slices.SortStableFunc(out, func(a, b PortInfo) int { return cmp.Compare(b.Kind, a.Kind) })
	return out, nil
}
