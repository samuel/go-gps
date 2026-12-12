package ublox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/stream"
	"samuelks.com/gps/ubx"
	"samuelks.com/serial"
)

// device simulates a receiver on the far end of a pipe. Every UBX message it receives is recorded
// and passed to handle, whose answers it sends back. Polls with an empty payload that the ubx
// package cannot decode arrive as *ubx.Raw.
type device struct {
	t      *testing.T
	conn   net.Conn
	handle func(m ubx.Message) []ubx.Message

	mu   sync.Mutex
	got  []ubx.Message
	baud int // receiver's rate; answers are lost when the host's differs
	host *hostConn
}

// hostConn is the receiver's end of the pipe, tunable like a serial port.
type hostConn struct {
	net.Conn
	mu   sync.Mutex
	mode serial.Mode
}

func (c *hostConn) Mode() serial.Mode {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mode
}

func (c *hostConn) SetMode(m serial.Mode) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mode = m
	return nil
}

func newDevice(t *testing.T, handle func(m ubx.Message) []ubx.Message) (*device, *hostConn) {
	t.Helper()
	a, b := net.Pipe()
	host := &hostConn{Conn: a, mode: serial.Mode{BaudRate: 9600}}
	d := &device{t: t, conn: b, handle: handle, baud: 9600, host: host}
	go d.run()
	t.Cleanup(func() { _ = b.Close() }) // The pipe may already be closed.
	return d, host
}

func (d *device) run() {
	fr := stream.NewReader(d.conn)
	for {
		f, err := fr.Next()
		if err != nil {
			return
		}
		if f.Protocol != stream.UBX {
			continue
		}
		cls, id, payload := f.UBX()
		payload = append([]byte(nil), payload...)
		m, err := ubx.Decode(cls, id, payload)
		if err != nil {
			m = &ubx.Raw{ClsID: cls, MsgID: id, Payload: payload}
		}
		d.mu.Lock()
		d.got = append(d.got, m)
		lost := d.host.Mode().BaudRate != d.baud
		d.mu.Unlock()
		if lost {
			continue
		}
		for _, out := range d.handle(m) {
			if err := d.send(out); err != nil {
				return
			}
		}
	}
}

func (d *device) send(m ubx.Message) error {
	frame, err := ubx.Append(nil, m)
	if err != nil {
		d.t.Errorf("encode %T: %v", m, err)
		return err
	}
	_, err = d.conn.Write(frame)
	return err
}

func (d *device) received() []ubx.Message {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]ubx.Message(nil), d.got...)
}

func (d *device) setBaud(b int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.baud = b
}

func ack(m ubx.Message) *ubx.AckAck { return &ubx.AckAck{ClsID: m.Class(), MsgID: m.ID()} }
func nak(m ubx.Message) *ubx.AckNak { return &ubx.AckNak{ClsID: m.Class(), MsgID: m.ID()} }

func isPoll(m ubx.Message) bool {
	_, ok := m.(*ubx.Raw)
	return ok
}

func newReceiver(t *testing.T, conn io.ReadWriteCloser, opts ...Option) *Receiver {
	t.Helper()
	r := New(conn, append([]Option{WithTimeout(500 * time.Millisecond)}, opts...)...)
	t.Cleanup(func() { _ = r.Close() }) // Tests may close it themselves.
	return r
}

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

var monVer8 = &ubx.MonVer{
	SW: "ROM CORE 3.01 (107888)",
	HW: "00080000",
	Extensions: []string{
		"FWVER=SPG 3.01",
		"PROTVER=18.00",
		"GPS;GLO;GAL;BDS",
		"MOD=NEO-M8N-0",
	},
}

var monVer9 = &ubx.MonVer{
	SW:         "EXT CORE 1.00 (3fda8e)",
	HW:         "00190000",
	Extensions: []string{"FWVER=SPG 4.04", "PROTVER=32.01", "MOD=NEO-M9N"},
}

func TestPollAndSend(t *testing.T) {
	_, host := newDevice(t, func(m ubx.Message) []ubx.Message {
		switch m := m.(type) {
		case *ubx.CfgMsg:
			if len(m.Rates) == 0 { // poll: the answer, then an ACK
				return []ubx.Message{&ubx.CfgMsg{MsgClass: m.MsgClass, MsgID: m.MsgID, Rates: []byte{0, 1, 0, 1, 0, 0}}, ack(m)}
			}
			return []ubx.Message{nak(m)}
		case *ubx.CfgRate:
			// An ACK for something else first must not answer the request.
			return []ubx.Message{&ubx.AckAck{ClsID: ubx.ClassCFG, MsgID: ubx.MsgCfgMsg}, ack(m)}
		}
		return nil
	})
	r := newReceiver(t, host)
	ctx := ctxT(t)

	m, err := r.Poll(ctx, &ubx.CfgMsg{MsgClass: ubx.ClassNMEA, MsgID: ubx.MsgNmeaGGA})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.(*ubx.CfgMsg); got.MsgID != ubx.MsgNmeaGGA || !bytes.Equal(got.Rates, []byte{0, 1, 0, 1, 0, 0}) {
		t.Errorf("Poll = %+v", got)
	}
	// The poll's trailing ACK must not be taken as this set's answer.
	err = r.Send(ctx, &ubx.CfgMsg{MsgClass: ubx.ClassNMEA, MsgID: ubx.MsgNmeaGGA, Rates: []byte{1}})
	if !errors.Is(err, ErrNAK) {
		t.Errorf("Send = %v, want ErrNAK", err)
	}
	if err := r.Send(ctx, &ubx.CfgRate{MeasRate: 1000, NavRate: 1}); err != nil {
		t.Errorf("Send CFG-RATE = %v", err)
	}
	if err := r.Send(ctx, &ubx.RxmPMReq{}); err == nil {
		t.Error("Send accepted an unacknowledged message")
	}
	if _, err := r.Poll(ctx, &ubx.NavPvt{}); !errors.Is(err, ErrTimeout) {
		t.Errorf("Poll of a silent message = %v, want ErrTimeout", err)
	}
}

func TestPollAckWithoutResponse(t *testing.T) {
	// The uConsole module acknowledges CFG-MSG polls without answering them.
	_, host := newDevice(t, func(m ubx.Message) []ubx.Message { return []ubx.Message{ack(m)} })
	r := newReceiver(t, host)
	_, err := r.Poll(ctxT(t), &ubx.CfgMsg{MsgClass: ubx.ClassNMEA, MsgID: ubx.MsgNmeaGGA})
	if !errors.Is(err, ErrNoResponse) {
		t.Errorf("Poll = %v, want ErrNoResponse", err)
	}
}

func TestPollRetriesLostAnswer(t *testing.T) {
	// The first answer is lost on the line; its ACK arrives.
	var polls atomic.Int32
	_, host := newDevice(t, func(m ubx.Message) []ubx.Message {
		if polls.Add(1) == 1 {
			return []ubx.Message{ack(m)}
		}
		return []ubx.Message{&ubx.CfgRate{MeasRate: 1000, NavRate: 1, TimeRef: 1}, ack(m)}
	})
	r := newReceiver(t, host)
	m, err := r.Poll(ctxT(t), &ubx.CfgRate{})
	if err != nil || m.(*ubx.CfgRate).MeasRate != 1000 || polls.Load() != 2 {
		t.Errorf("Poll = %+v, %v after %d polls", m, err, polls.Load())
	}
}

func TestRequestAfterClose(t *testing.T) {
	_, host := newDevice(t, func(ubx.Message) []ubx.Message { return nil })
	r := newReceiver(t, host, WithTimeout(10*time.Second))
	errc := make(chan error, 1)
	go func() {
		_, err := r.Poll(t.Context(), &ubx.MonVer{})
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if !errors.Is(err, gps.ErrClosed) && !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("Poll after Close = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Poll did not return after Close")
	}
}

func TestIdentify(t *testing.T) {
	_, host := newDevice(t, func(m ubx.Message) []ubx.Message {
		if m.Class() == ubx.ClassMON {
			return []ubx.Message{monVer8}
		}
		return nil
	})
	r := newReceiver(t, host)
	info, err := r.Identify(ctxT(t))
	if err != nil {
		t.Fatal(err)
	}
	if info.Generation != 8 || info.Protocol != (Version{18, 0}) || info.Firmware != "SPG 3.01" || info.Model != "NEO-M8N-0" {
		t.Errorf("Info = %+v", info)
	}
	if info.UsesKeys() {
		t.Error("generation 8 uses keys")
	}

	// A clone rejects MON-VER.
	_, host = newDevice(t, func(m ubx.Message) []ubx.Message { return []ubx.Message{nak(m)} })
	r = newReceiver(t, host)
	info, err = r.Identify(ctxT(t))
	if err != nil || info.Generation != 0 {
		t.Errorf("clone Info = %+v, %v", info, err)
	}
}

func TestParseMonVer(t *testing.T) {
	for _, tc := range []struct {
		m    *ubx.MonVer
		gen  int
		prot Version
	}{
		{monVer8, 8, Version{18, 0}},
		{monVer9, 9, Version{32, 1}},
		{&ubx.MonVer{HW: "00070000", Extensions: []string{"PROTVER 14.00"}}, 7, Version{14, 0}},
		{&ubx.MonVer{HW: "00040007"}, 6, Version{}},
		{&ubx.MonVer{HW: "FFFFFFFF", Extensions: []string{"PROTVER=34.10"}}, 10, Version{34, 10}},
	} {
		info := parseMonVer(tc.m)
		if info.Generation != tc.gen || info.Protocol != tc.prot {
			t.Errorf("HW %s: generation %d protocol %v, want %d %v", tc.m.HW, info.Generation, info.Protocol, tc.gen, tc.prot)
		}
	}
}

// legacyDevice acknowledges every CFG set and answers the polls a generation 8 receiver answers.
// CFG-NMEA polls return the last CFG-NMEA set.
func legacyDevice(m ubx.Message) []ubx.Message {
	switch m.Class() {
	case ubx.ClassMON:
		return []ubx.Message{monVer8}
	case ubx.ClassCFG:
		if !isPoll(m) {
			if n, ok := m.(*ubx.CfgNmea); ok {
				legacyNMEA.Store(n)
			}
			return []ubx.Message{ack(m)}
		}
		switch m.ID() {
		case ubx.MsgCfgPrt:
			return []ubx.Message{&ubx.CfgPrt{PortID: ubx.PortUART1, Mode: ubx.UARTMode8N1, Baud: 9600,
				InProto: ubx.ProtoUBX, OutProto: ubx.ProtoUBX}, ack(m)}
		case ubx.MsgCfgGnss:
			return []ubx.Message{&ubx.CfgGnss{NumTrkChHw: 32, NumTrkChUse: 32, Blocks: []ubx.GnssBlock{
				{GNSSID: ubx.GNSSIDGPS, ResTrkCh: 8, MaxTrkCh: 16, Flags: ubx.GnssEnable | ubx.GnssSigL1},
				{GNSSID: ubx.GNSSIDGLONASS, ResTrkCh: 8, MaxTrkCh: 14, Flags: ubx.GnssSigL1},
			}}, ack(m)}
		case ubx.MsgCfgNmea:
			n := legacyNMEA.Load()
			if n == nil {
				n = &ubx.CfgNmea{Form: 20, NMEAVersion: ubx.NMEAVersion40, NumSV: 12}
			}
			return []ubx.Message{n, ack(m)}
		}
		return []ubx.Message{nak(m)}
	}
	return nil
}

var legacyNMEA atomic.Pointer[ubx.CfgNmea]

func TestLegacyConfig(t *testing.T) {
	legacyNMEA.Store(nil)
	d, host := newDevice(t, legacyDevice)
	r := newReceiver(t, host)
	ctx := ctxT(t)

	if err := r.SetMessageRate(ctx, ubx.ClassNMEA, ubx.MsgNmeaGSV, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.SetProtocols(ctx, ubx.ProtoUBX|ubx.ProtoNMEA, ubx.ProtoNMEA); err != nil {
		t.Fatal(err)
	}
	if err := r.SetGNSS(ctx, gps.GPS, gps.GLONASS); err != nil {
		t.Fatal(err)
	}
	if err := r.SetGNSS(ctx, gps.Galileo); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SetGNSS(Galileo) = %v, want ErrUnsupported", err)
	}
	if err := r.SetNMEAVersion(ctx, ubx.NMEAVersion41); err != nil {
		t.Fatal(err)
	}
	if err := r.SetJammingDetection(ctx, true); err != nil {
		t.Fatal(err)
	}

	sets := map[byte]ubx.Message{}
	for _, m := range d.received() {
		if m.Class() == ubx.ClassCFG && !isPoll(m) {
			sets[m.ID()] = m
		}
	}
	if m := sets[ubx.MsgCfgMsg].(*ubx.CfgMsg); m.MsgID != ubx.MsgNmeaGSV || !bytes.Equal(m.Rates, []byte{0}) {
		t.Errorf("CFG-MSG = %+v, want the 3-byte form", m)
	}
	if m := sets[ubx.MsgCfgPrt].(*ubx.CfgPrt); m.PortID != ubx.PortUART1 || m.Baud != 9600 ||
		m.InProto != ubx.ProtoUBX|ubx.ProtoNMEA || m.OutProto != ubx.ProtoNMEA {
		t.Errorf("CFG-PRT = %+v", m)
	}
	if m := sets[ubx.MsgCfgGnss].(*ubx.CfgGnss); m.Blocks[1].Flags&ubx.GnssEnable == 0 || m.NumTrkChUse != 32 {
		t.Errorf("CFG-GNSS = %+v", m)
	}
	if m := sets[ubx.MsgCfgNmea].(*ubx.CfgNmea); m.NMEAVersion != ubx.NMEAVersion41 || m.NumSV != 12 {
		t.Errorf("CFG-NMEA = %+v", m)
	}
	// CFG-ITFM poll is rejected, so the defaults are used.
	if m := sets[ubx.MsgCfgItfm].(*ubx.CfgItfm); m.Config != ubx.ItfmDefaultConfig|ubx.ItfmEnable {
		t.Errorf("CFG-ITFM = %+v", m)
	}
}

func TestNMEAVersionFallback(t *testing.T) {
	// A u-blox 7 acknowledges NMEA 4.0 and keeps 2.1.
	_, host := newDevice(t, func(m ubx.Message) []ubx.Message {
		if n, ok := m.(*ubx.CfgNmea); ok && !isPoll(m) && n.NMEAVersion == ubx.NMEAVersion40 {
			c := *n
			c.NMEAVersion = ubx.NMEAVersion21
			legacyNMEA.Store(&c)
			return []ubx.Message{ack(m)}
		}
		return legacyDevice(m)
	})
	legacyNMEA.Store(&ubx.CfgNmea{Form: 12, NMEAVersion: ubx.NMEAVersion23})
	r := newReceiver(t, host)
	if err := r.SetNMEAVersion(ctxT(t), ubx.NMEAVersion40); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SetNMEAVersion(4.0) = %v, want ErrUnsupported", err)
	}
	if err := r.SetNMEAVersion(ctxT(t), ubx.NMEAVersion21); err != nil {
		t.Errorf("SetNMEAVersion(2.1) = %v", err)
	}
}

func TestKeyConfig(t *testing.T) {
	d, host := newDevice(t, func(m ubx.Message) []ubx.Message {
		switch {
		case m.Class() == ubx.ClassMON:
			return []ubx.Message{monVer9}
		case m.ID() == ubx.MsgCfgValget:
			req := m.(*ubx.CfgValget)
			resp := &ubx.CfgValget{Layer: req.Layer}
			for _, k := range req.Keys {
				resp.Items = append(resp.Items, ubx.Item{Key: k, Value: uint64(k) & 0xFF})
			}
			return []ubx.Message{resp, ack(m)}
		case m.Class() == ubx.ClassCFG:
			return []ubx.Message{ack(m)}
		}
		return nil
	})
	r := newReceiver(t, host, WithPort(ubx.PortUSB))
	ctx := ctxT(t)
	if err := r.SetMessageRate(ctx, ubx.ClassNAV, ubx.MsgNavPvt, 1); err != nil {
		t.Fatal(err)
	}
	if err := r.SetMessageRate(ctx, ubx.ClassNMEA, ubx.MsgNmeaTXT, 1); !errors.Is(err, ErrUnsupported) {
		t.Errorf("TXT rate = %v, want ErrUnsupported", err)
	}
	if err := r.SetGNSS(ctx, gps.GPS, gps.Galileo); err != nil {
		t.Fatal(err)
	}
	keys := make([]ubx.Key, 70) // more than one VALGET holds
	for i := range keys {
		keys[i] = ubx.Key(0x10000000 | i)
	}
	items, err := r.GetKeys(ctx, ubx.ValGetRAM, keys...)
	if err != nil || len(items) != 70 || items[69].Value != 69 {
		t.Errorf("GetKeys = %d items, %v", len(items), err)
	}
	var sets []*ubx.CfgValset
	for _, m := range d.received() {
		if v, ok := m.(*ubx.CfgValset); ok {
			sets = append(sets, v)
		}
	}
	if len(sets) != 2 {
		t.Fatalf("got %d VALSETs, want 2", len(sets))
	}
	want, _ := ubx.KeyMsgOut(ubx.ClassNAV, ubx.MsgNavPvt, ubx.PortUSB)
	if it := sets[0].Items; len(it) != 1 || it[0] != (ubx.Item{Key: want, Value: 1}) || sets[0].Layers != ubx.LayerRAM {
		t.Errorf("rate VALSET = %+v", sets[0])
	}
	enabled := map[ubx.Key]uint64{}
	for _, it := range sets[1].Items {
		enabled[it.Key] = it.Value
	}
	if enabled[ubx.KeySignalGPSEna] != 1 || enabled[ubx.KeySignalGalEna] != 1 || enabled[ubx.KeySignalGloEna] != 0 {
		t.Errorf("GNSS VALSET = %+v", sets[1].Items)
	}
	if _, ok := enabled[ubx.KeySignalNavICEna]; ok {
		t.Error("GNSS VALSET touched NavIC")
	}
}

func TestRestoreNMEAOnClone(t *testing.T) {
	// A clone that rejects CFG-PRT polls but accepts sets.
	d, host := newDevice(t, func(m ubx.Message) []ubx.Message {
		if isPoll(m) || m.Class() != ubx.ClassCFG {
			return []ubx.Message{nak(m)}
		}
		return []ubx.Message{ack(m)}
	})
	r := newReceiver(t, host)
	if err := r.RestoreNMEA(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	var prt *ubx.CfgPrt
	var rates []byte
	for _, m := range d.received() {
		switch m := m.(type) {
		case *ubx.CfgPrt:
			prt = m
		case *ubx.CfgMsg:
			rates = append(rates, m.MsgID)
		}
	}
	if prt == nil || prt.PortID != ubx.PortUART1 || prt.Baud != 9600 || prt.Mode != ubx.UARTMode8N1 ||
		prt.OutProto != ubx.ProtoUBX|ubx.ProtoNMEA {
		t.Errorf("CFG-PRT = %+v", prt)
	}
	if want := []byte{ubx.MsgNmeaGGA, ubx.MsgNmeaGSA, ubx.MsgNmeaGSV, ubx.MsgNmeaRMC, ubx.MsgNmeaVTG}; !bytes.Equal(rates, want) {
		t.Errorf("CFG-MSG IDs = % X, want % X", rates, want)
	}
	for _, m := range d.received() {
		if _, ok := m.(*ubx.CfgCfg); ok {
			t.Error("RestoreNMEA saved the configuration")
		}
	}
}

func TestRestoreNMEAWithoutCfgPrt(t *testing.T) {
	// The uConsole module rejects CFG-PRT entirely; the sentence rates still go through.
	d, host := newDevice(t, func(m ubx.Message) []ubx.Message {
		if isPoll(m) || m.Class() != ubx.ClassCFG || m.ID() == ubx.MsgCfgPrt {
			return []ubx.Message{nak(m)}
		}
		return []ubx.Message{ack(m)}
	})
	r := newReceiver(t, host)
	if err := r.RestoreNMEA(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	var rates int
	for _, m := range d.received() {
		if _, ok := m.(*ubx.CfgMsg); ok {
			rates++
		}
	}
	if rates != 5 {
		t.Errorf("sent %d CFG-MSG, want 5", rates)
	}
}

func TestLowPowerPreset(t *testing.T) {
	d, host := newDevice(t, func(m ubx.Message) []ubx.Message {
		if m.ID() == ubx.MsgCfgRxm { // power save unsupported
			return []ubx.Message{nak(m)}
		}
		return legacyDevice(m)
	})
	r := newReceiver(t, host)
	if err := r.ApplyLowPowerPreset(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range d.received() {
		if m.Class() == ubx.ClassCFG && !isPoll(m) {
			names = append(names, ubx.MessageName(m.Class(), m.ID()))
		}
	}
	want := "CFG-INF CFG-ITFM CFG-RATE CFG-MSG CFG-MSG CFG-MSG CFG-MSG CFG-MSG CFG-MSG CFG-RXM CFG-NMEA CFG-CFG"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("sets:\n got %s\nwant %s", got, want)
	}
}

func TestSetBaud(t *testing.T) {
	d, host := newDevice(t, nil)
	d.handle = func(m ubx.Message) []ubx.Message {
		if p, ok := m.(*ubx.CfgPrt); ok && p.Baud != 0 {
			d.setBaud(int(p.Baud)) // switches without acknowledging
			return nil
		}
		return legacyDevice(m)
	}
	r := newReceiver(t, host)
	if err := r.SetBaud(ctxT(t), 115200); err != nil {
		t.Fatal(err)
	}
	if got := host.Mode().BaudRate; got != 115200 {
		t.Errorf("connection at %d baud", got)
	}

	// A receiver that ignores the change leaves the connection at the old rate.
	d.handle = func(m ubx.Message) []ubx.Message {
		if p, ok := m.(*ubx.CfgPrt); ok && p.Baud != 0 {
			return nil
		}
		return legacyDevice(m)
	}
	if err := r.SetBaud(ctxT(t), 230400); !errors.Is(err, ErrTimeout) {
		t.Errorf("SetBaud = %v, want ErrTimeout", err)
	}
	if got := host.Mode().BaudRate; got != 115200 {
		t.Errorf("connection at %d baud after failure, want 115200", got)
	}

	// The uConsole module rejects the change at the old rate; the connection stays put.
	d.handle = func(m ubx.Message) []ubx.Message {
		if _, ok := m.(*ubx.CfgPrt); ok {
			return []ubx.Message{nak(m)}
		}
		return legacyDevice(m)
	}
	if err := r.SetBaud(ctxT(t), 230400); !errors.Is(err, ErrNAK) {
		t.Errorf("SetBaud = %v, want ErrNAK", err)
	}
	if got := host.Mode().BaudRate; got != 115200 {
		t.Errorf("connection at %d baud after NAK, want 115200", got)
	}
}

type readOnly struct{ io.Reader }

func (readOnly) Write(p []byte) (int, error) { return len(p), nil }
func (readOnly) Close() error                { return nil }

func frames(t *testing.T, msgs ...ubx.Message) []byte {
	t.Helper()
	var b []byte
	for _, m := range msgs {
		var err error
		if b, err = ubx.Append(b, m); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func nmeaLines(bodies ...string) []byte {
	var b []byte
	for _, body := range bodies {
		b = stream.AppendNMEA(b, body)
	}
	return b
}

func drain(t *testing.T, r *Receiver) []gps.Event {
	t.Helper()
	var events []gps.Event
	for {
		ev, err := r.Next(ctxT(t))
		if errors.Is(err, io.EOF) {
			return events
		}
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
	}
}

var testPVT = &ubx.NavPvt{
	ITOW: 1000, Year: 2026, Month: 12, Day: 12, Hour: 4, Min: 32, Sec: 56, Nano: -5,
	Valid:   ubx.PVTValidDate | ubx.PVTValidTime | ubx.PVTValidFullyResolved,
	FixType: ubx.Fix3D, Flags: ubx.PVTFlagsFixOK | ubx.PVTFlagsDiffSoln, NumSV: 9,
	Lon: -1403909000, Lat: 302058000, Height: 34400, HMSL: 59800,
	HAcc: 2500, VAcc: 4000, VelD: -100, GSpeed: 5144, HeadMot: 9000000, PDOP: 150,
}

func TestUBXEvents(t *testing.T) {
	data := frames(t,
		&ubx.NavDop{ITOW: 1000, HDOP: 82, VDOP: 120},
		testPVT,
		&ubx.NavSat{ITOW: 1000, Sats: []ubx.Sat{
			{GNSSID: ubx.GNSSIDGPS, SVID: 5, CNO: 40, Elev: 45, Azim: 120, Flags: ubx.SatUsed},
			{GNSSID: ubx.GNSSIDSBAS, SVID: 131, CNO: 0, Elev: -91},
		}},
	)
	// NMEA alongside NAV-PVT and NAV-SAT is ignored.
	data = append(data, nmeaLines(
		"GPRMC,043257.00,A,3012.3456,N,14023.4567,W,10.0,90.0,121226,,,A",
		"GPGGA,043257.00,3012.3456,N,14023.4567,W,1,08,0.82,59.8,M,-25.4,M,,",
		"GPGSV,1,1,01,05,45,120,40",
		"GPRMC,043258.00,A,3012.3456,N,14023.4567,W,10.0,90.0,121226,,,A",
	)...)
	r := newReceiver(t, readOnly{bytes.NewReader(data)})
	events := drain(t, r)
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}
	f := events[0].(gps.FixEvent).Fix
	if want := time.Date(2026, 12, 12, 4, 32, 55, 999999995, time.UTC); !f.Time.Equal(want) {
		t.Errorf("Time = %v, want %v", f.Time, want)
	}
	for _, c := range []struct {
		name      string
		got, want float64
	}{
		{"lat", f.Lat, 30.2058}, {"lon", f.Lon, -140.3909},
		{"altMSL", f.AltMSL, 59.8}, {"altHAE", f.AltHAE, 34.4}, {"geoid", f.GeoidSep, -25.4},
		{"speed", f.Speed, 5.144}, {"track", f.Track, 90}, {"climb", f.Climb, 0.1},
		{"eph", f.EPH, 2.5}, {"epv", f.EPV, 4}, {"pdop", f.PDOP, 1.5}, {"hdop", f.HDOP, 0.82}, {"vdop", f.VDOP, 1.2},
	} {
		if math.Abs(c.got-c.want) > 1e-9 {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
	if f.Mode != gps.Fix3D || f.Status != gps.StatusDGPS || f.NumUsed != 9 || !math.IsNaN(f.MagVar) {
		t.Errorf("Fix = %+v", f)
	}

	sky := events[1].(gps.SkyEvent).Sky
	if !sky.Time.Equal(f.Time) || len(sky.Satellites) != 2 {
		t.Fatalf("Sky = %+v", sky)
	}
	if s := sky.Satellites[0]; s.System != gps.GPS || s.SVID != 5 || s.SNR != 40 || s.Elevation != 45 || s.Azimuth != 120 || !s.Used {
		t.Errorf("satellite 0 = %+v", s)
	}
	if s := sky.Satellites[1]; s.System != gps.SBAS || s.SVID != 131 || !math.IsNaN(s.SNR) || !math.IsNaN(s.Elevation) || s.Used {
		t.Errorf("satellite 1 = %+v", s)
	}
	if got, ok := r.Fix(); !ok || got.Lat != f.Lat {
		t.Errorf("Fix() = %+v, %v", got, ok)
	}
	if st := r.Stats(); st.UBX != 3 || st.Sentences != 4 {
		t.Errorf("Stats = %+v", st)
	}
}

func TestNMEAFallback(t *testing.T) {
	data := nmeaLines(
		"GPRMC,043256.00,A,3012.3456,N,14023.4567,W,10.0,90.0,121226,,,A",
		"GPGGA,043256.00,3012.3456,N,14023.4567,W,1,08,0.82,59.8,M,-25.4,M,,",
		"GPRMC,043257.00,A,3012.3456,N,14023.4567,W,10.0,90.0,121226,,,A",
		"GPGGA,043257.00,3012.3456,N,14023.4567,W,1,08,0.82,59.8,M,-25.4,M,,",
	)
	// The uConsole module's NAV-SOL is not used for fixes.
	data = append(data, frames(t, &ubx.Raw{ClsID: ubx.ClassNAV, MsgID: ubx.MsgNavSol, Payload: make([]byte, 52)})...)
	r := newReceiver(t, readOnly{bytes.NewReader(data)}, WithRawEvents())
	var fixes, raws int
	for _, ev := range drain(t, r) {
		switch ev.(type) {
		case gps.FixEvent:
			fixes++
		case gps.RawEvent:
			raws++
		}
	}
	if fixes != 2 || raws != 5 {
		t.Errorf("got %d fixes and %d raw events, want 2 and 5", fixes, raws)
	}
}

func TestPVTModes(t *testing.T) {
	for _, tc := range []struct {
		fixType, flags uint8
		mode           gps.FixMode
		status         gps.FixStatus
	}{
		{0, 0, gps.FixNone, gps.StatusUnknown},
		{ubx.Fix3D, 0, gps.FixNone, gps.StatusUnknown}, // not FixOK
		{ubx.Fix2D, ubx.PVTFlagsFixOK, gps.Fix2D, gps.StatusGPS},
		{ubx.Fix3D, ubx.PVTFlagsFixOK | 2<<6, gps.Fix3D, gps.StatusRTKFixed},
		{ubx.Fix3D, ubx.PVTFlagsFixOK | 1<<6, gps.Fix3D, gps.StatusRTKFloat},
		{ubx.FixDeadReckoning, ubx.PVTFlagsFixOK, gps.Fix2D, gps.StatusDR},
		{ubx.FixGNSSDR, ubx.PVTFlagsFixOK, gps.Fix3D, gps.StatusGNSSDR},
		{ubx.FixTimeOnly, ubx.PVTFlagsFixOK, gps.FixNone, gps.StatusTimeOnly},
	} {
		f := pvtFix(&ubx.NavPvt{FixType: tc.fixType, Flags: tc.flags, Lat: 1}, nil, time.Now())
		if f.Mode != tc.mode || f.Status != tc.status {
			t.Errorf("fixType %d flags %#x: %v %v, want %v %v", tc.fixType, tc.flags, f.Mode, f.Status, tc.mode, tc.status)
		}
		if f.HasPosition() != (tc.mode >= gps.Fix2D) {
			t.Errorf("fixType %d: HasPosition = %v", tc.fixType, f.HasPosition())
		}
	}
}
