package serial

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"samuelks.com/gps/stream"
	"samuelks.com/serial"
)

// fakePort sends valid NMEA only at rate, and line noise at other rates.
type fakePort struct {
	rate        int
	unsupported int

	mu       sync.Mutex
	mode     serial.Mode
	deadline time.Time
	tried    []int
}

func (p *fakePort) Mode() serial.Mode {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mode
}

func (p *fakePort) SetMode(m serial.Mode) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m.BaudRate == p.unsupported {
		return &serial.PortError{Op: "set mode", Err: serial.ErrUnsupported}
	}
	p.mode = m
	p.tried = append(p.tried, m.BaudRate)
	return nil
}

func (p *fakePort) ResetInput() error { return nil }

func (p *fakePort) SetReadDeadline(t time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deadline = t
	return nil
}

func (p *fakePort) Read(b []byte) (int, error) {
	time.Sleep(time.Millisecond)
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.deadline.IsZero() && time.Now().After(p.deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	if p.mode.BaudRate == p.rate {
		return copy(b, stream.AppendNMEA(nil, "GPGLL,,,,,,V,N")), nil
	}
	// What a UART produces at the wrong rate: bytes with the high bit set.
	return copy(b, []byte{0xF8, 0x80, 0xFE, 0x98}), nil
}

func TestDetectBaud(t *testing.T) {
	p := &fakePort{rate: 38400, unsupported: 4800, mode: serial.Mode{BaudRate: 9600}}
	got, err := DetectBaud(t.Context(), p, WithDetectTimeout(20*time.Millisecond), WithRates(4800, 9600, 38400, 115200))
	if err != nil || got != 38400 {
		t.Fatalf("DetectBaud = %d, %v", got, err)
	}
	if p.mode.BaudRate != 38400 {
		t.Errorf("port left at %d", p.mode.BaudRate)
	}
	if !p.deadline.IsZero() {
		t.Error("read deadline not cleared")
	}
}

func TestDetectBaudNone(t *testing.T) {
	p := &fakePort{rate: 1200, mode: serial.Mode{BaudRate: 9600}}
	_, err := DetectBaud(t.Context(), p, WithDetectTimeout(10*time.Millisecond), WithRates(38400, 115200))
	if !errors.Is(err, ErrNoBaud) {
		t.Fatalf("err = %v, want ErrNoBaud", err)
	}
	if p.mode.BaudRate != 9600 {
		t.Errorf("port left at %d, want original 9600", p.mode.BaudRate)
	}
}

func TestDetectBaudContext(t *testing.T) {
	p := &fakePort{rate: 1200, mode: serial.Mode{BaudRate: 9600}}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	_, err := DetectBaud(ctx, p, WithDetectTimeout(time.Hour))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if p.mode.BaudRate != 9600 {
		t.Errorf("port left at %d, want original 9600", p.mode.BaudRate)
	}
}

func TestIdentify(t *testing.T) {
	tests := []struct {
		usb    *serial.USBInfo
		kind   Kind
		device string
	}{
		{&serial.USBInfo{VendorID: 0x1546, ProductID: 0x01A7}, KindReceiver, "u-blox"},
		{&serial.USBInfo{VendorID: 0x067B, ProductID: 0x2303}, KindBridge, "Prolific PL2303"},
		{&serial.USBInfo{VendorID: 0x10C4, ProductID: 0xEA60}, KindBridge, "Silicon Labs CP210x"},
		{&serial.USBInfo{VendorID: 0x1234, ProductID: 0x5678}, KindUnknown, ""},
		{nil, KindUnknown, ""},
	}
	for _, tt := range tests {
		got := identify(serial.PortInfo{Path: "/dev/x", USB: tt.usb})
		if got.Kind != tt.kind || got.Device != tt.device {
			t.Errorf("identify(%+v) = %s %q, want %s %q", tt.usb, got.Kind, got.Device, tt.kind, tt.device)
		}
	}
}
