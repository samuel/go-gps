package ublox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/ubx"
	"samuelks.com/serial"
)

// Configuration changes apply to the receiver's working (RAM) configuration and are lost at power
// off unless saved with Save.

// Tunable is a connection whose line speed can be changed; *serial.Port implements it.
type Tunable interface {
	Mode() serial.Mode
	SetMode(serial.Mode) error
}

// ErrNotTunable is returned by SetBaud when the connection's line speed cannot be changed.
var ErrNotTunable = errors.New("ublox: connection is not a Tunable serial port")

// ErrUnsupported is returned when the receiver has no way to make a change, such as a message
// without a rate key.
var ErrUnsupported = errors.New("ublox: not supported by this receiver")

// setKeys writes configuration keys to the RAM layer.
func (r *Receiver) setKeys(ctx context.Context, items ...ubx.Item) error {
	return r.SetKeys(ctx, ubx.LayerRAM, items...)
}

func boolValue(on bool) uint64 {
	if on {
		return 1
	}
	return 0
}

// portKeys are the per-port configuration keys.
type portKeys struct {
	baud                      ubx.Key // 0 when the port has no baud rate
	inUBX, inNMEA, inRTCM3    ubx.Key
	outUBX, outNMEA, outRTCM3 ubx.Key
	infNMEA                   ubx.Key
}

var portKeyTable = map[int]portKeys{
	ubx.PortDDC: {0, ubx.KeyI2CInProtUBX, ubx.KeyI2CInProtNMEA, ubx.KeyI2CInProtRTCM3X,
		ubx.KeyI2COutProtUBX, ubx.KeyI2COutProtNMEA, ubx.KeyI2COutProtRTCM3X, ubx.KeyInfmsgNMEAI2C},
	ubx.PortUART1: {ubx.KeyUart1Baudrate, ubx.KeyUart1InProtUBX, ubx.KeyUart1InProtNMEA, ubx.KeyUart1InProtRTCM3X,
		ubx.KeyUart1OutProtUBX, ubx.KeyUart1OutProtNMEA, ubx.KeyUart1OutProtRTCM3X, ubx.KeyInfmsgNMEAUart1},
	ubx.PortUART2: {ubx.KeyUart2Baudrate, ubx.KeyUart2InProtUBX, ubx.KeyUart2InProtNMEA, ubx.KeyUart2InProtRTCM3X,
		ubx.KeyUart2OutProtUBX, ubx.KeyUart2OutProtNMEA, ubx.KeyUart2OutProtRTCM3X, ubx.KeyInfmsgNMEAUart2},
	ubx.PortUSB: {0, ubx.KeyUsbInProtUBX, ubx.KeyUsbInProtNMEA, ubx.KeyUsbInProtRTCM3X,
		ubx.KeyUsbOutProtUBX, ubx.KeyUsbOutProtNMEA, ubx.KeyUsbOutProtRTCM3X, ubx.KeyInfmsgNMEAUsb},
	ubx.PortSPI: {0, ubx.KeySpiInProtUBX, ubx.KeySpiInProtNMEA, ubx.KeySpiInProtRTCM3X,
		ubx.KeySpiOutProtUBX, ubx.KeySpiOutProtNMEA, ubx.KeySpiOutProtRTCM3X, ubx.KeyInfmsgNMEASpi},
}

func (r *Receiver) portKeys() (portKeys, error) {
	k, ok := portKeyTable[r.port]
	if !ok {
		return portKeys{}, fmt.Errorf("ublox: unknown port %d", r.port)
	}
	return k, nil
}

// currentPort polls the settings of the port the connection is attached to. Receivers that do not
// answer (u-blox-protocol clones reject the poll) are assumed to be on UART1, 8N1 at the
// connection's current rate, with UBX and NMEA in and out; without a Tunable connection the poll
// error is returned.
func (r *Receiver) currentPort(ctx context.Context) (*ubx.CfgPrt, error) {
	// An empty CFG-PRT poll asks for the port the poll arrives on.
	m, err := r.request(ctx, &ubx.Raw{ClsID: ubx.ClassCFG, MsgID: ubx.MsgCfgPrt}, func(m ubx.Message) bool {
		p, ok := m.(*ubx.CfgPrt)
		return ok && (p.Mode != 0 || p.InProto != 0 || p.OutProto != 0)
	})
	if err == nil {
		return m.(*ubx.CfgPrt), nil
	}
	t, ok := r.conn.(Tunable)
	if !ok || ctx.Err() != nil {
		return nil, err
	}
	r.log.Debug("Receiver did not report its port; assuming UART1", slog.Any("error", err))
	return &ubx.CfgPrt{
		PortID:   ubx.PortUART1,
		Mode:     ubx.UARTMode8N1,
		Baud:     uint32(t.Mode().BaudRate),
		InProto:  ubx.ProtoUBX | ubx.ProtoNMEA,
		OutProto: ubx.ProtoUBX | ubx.ProtoNMEA,
	}, nil
}

// SetBaud changes the receiver's baud rate and then the connection's, and checks that the
// receiver answers at the new rate; if it does not, the connection goes back to the old rate. The
// connection must be a Tunable. No other request may run concurrently.
func (r *Receiver) SetBaud(ctx context.Context, baud int) error {
	t, ok := r.conn.(Tunable)
	if !ok {
		return ErrNotTunable
	}
	if baud <= 0 {
		return fmt.Errorf("ublox: invalid baud rate %d", baud)
	}
	var msg ubx.Message
	if r.identity(ctx).UsesKeys() {
		k, err := r.portKeys()
		if err != nil {
			return err
		}
		if k.baud == 0 {
			return fmt.Errorf("%w: port %d has no baud rate", ErrUnsupported, r.port)
		}
		msg = &ubx.CfgValset{Layers: ubx.LayerRAM, Items: []ubx.Item{{Key: k.baud, Value: uint64(baud)}}}
	} else {
		prt, err := r.currentPort(ctx)
		if err != nil {
			return err
		}
		if prt.PortID != ubx.PortUART1 && prt.PortID != ubx.PortUART2 {
			return fmt.Errorf("%w: port %d has no baud rate", ErrUnsupported, prt.PortID)
		}
		prt.Baud = uint32(baud)
		msg = prt
	}

	// The receiver may acknowledge at either rate or not at all, so only a NAK at the old rate
	// is an answer; waiting for it also lets the frame leave the UART before the rate changes.
	// Clones answer at their next navigation epoch, so the wait is the full request timeout.
	old := t.Mode()
	_, err := r.request(ctx, msg, nil)
	switch {
	case errors.Is(err, ErrNAK):
		return err
	case err != nil && !errors.Is(err, ErrTimeout):
		return err
	}
	mode := old
	mode.BaudRate = baud
	if err := t.SetMode(mode); err != nil {
		return fmt.Errorf("ublox: set connection to %d baud: %w", baud, err)
	}
	// Any answer, even a NAK, shows the link works at the new rate.
	if _, err := r.Poll(ctx, &ubx.MonVer{}); err != nil && !errors.Is(err, ErrNAK) {
		if rerr := t.SetMode(old); rerr != nil {
			r.log.Warn("Failed to restore the connection's baud rate", slog.Any("error", rerr))
		}
		return fmt.Errorf("ublox: receiver silent at %d baud: %w", baud, err)
	}
	return nil
}

// SetRate sets the measurement period, one navigation solution per measurement, on GPS time.
func (r *Receiver) SetRate(ctx context.Context, period time.Duration) error {
	ms := period.Milliseconds()
	if ms < 1 || ms > 0xFFFF {
		return fmt.Errorf("ublox: invalid measurement period %v", period)
	}
	if r.identity(ctx).UsesKeys() {
		return r.setKeys(ctx,
			ubx.Item{Key: ubx.KeyRateMeas, Value: uint64(ms)},
			ubx.Item{Key: ubx.KeyRateNav, Value: 1},
		)
	}
	return r.Send(ctx, &ubx.CfgRate{MeasRate: uint16(ms), NavRate: 1, TimeRef: ubx.TimeRefGPS})
}

// SetMessageRate sets how often the receiver sends a message on this connection's port: every
// rate navigation solutions, never when 0. cls and id name a UBX message, or an NMEA sentence
// with ubx.ClassNMEA.
func (r *Receiver) SetMessageRate(ctx context.Context, cls, id, rate byte) error {
	if r.identity(ctx).UsesKeys() {
		k, ok := ubx.KeyMsgOut(cls, id, r.port)
		if !ok {
			return fmt.Errorf("%w: no rate key for %s", ErrUnsupported, ubx.MessageName(cls, id))
		}
		return r.setKeys(ctx, ubx.Item{Key: k, Value: uint64(rate)})
	}
	// The 3-byte form sets the rate on the port it arrives on; every generation accepts it.
	return r.Send(ctx, &ubx.CfgMsg{MsgClass: cls, MsgID: id, Rates: []byte{rate}})
}

// SetProtocols sets the protocols the receiver accepts and sends on this connection's port, as
// ubx.Proto masks.
func (r *Receiver) SetProtocols(ctx context.Context, in, out uint16) error {
	if r.identity(ctx).UsesKeys() {
		k, err := r.portKeys()
		if err != nil {
			return err
		}
		return r.setKeys(ctx,
			ubx.Item{Key: k.inUBX, Value: boolValue(in&ubx.ProtoUBX != 0)},
			ubx.Item{Key: k.inNMEA, Value: boolValue(in&ubx.ProtoNMEA != 0)},
			ubx.Item{Key: k.inRTCM3, Value: boolValue(in&ubx.ProtoRTCM3X != 0)},
			ubx.Item{Key: k.outUBX, Value: boolValue(out&ubx.ProtoUBX != 0)},
			ubx.Item{Key: k.outNMEA, Value: boolValue(out&ubx.ProtoNMEA != 0)},
			ubx.Item{Key: k.outRTCM3, Value: boolValue(out&ubx.ProtoRTCM3X != 0)},
		)
	}
	prt, err := r.currentPort(ctx)
	if err != nil {
		return err
	}
	prt.InProto, prt.OutProto = in, out
	return r.Send(ctx, prt)
}

// SetDynamicModel sets the platform model the navigation filter assumes, one of the ubx Dyn
// constants.
func (r *Receiver) SetDynamicModel(ctx context.Context, model uint8) error {
	if r.identity(ctx).UsesKeys() {
		return r.setKeys(ctx, ubx.Item{Key: ubx.KeyNavspgDynmodel, Value: uint64(model)})
	}
	return r.Send(ctx, &ubx.CfgNav5{Mask: ubx.Nav5Dyn, DynModel: model})
}

var gnssEnableKeys = map[gps.GNSS]ubx.Key{
	gps.GPS:     ubx.KeySignalGPSEna,
	gps.SBAS:    ubx.KeySignalSBASEna,
	gps.Galileo: ubx.KeySignalGalEna,
	gps.BeiDou:  ubx.KeySignalBdsEna,
	gps.QZSS:    ubx.KeySignalQzssEna,
	gps.GLONASS: ubx.KeySignalGloEna,
	gps.NavIC:   ubx.KeySignalNavICEna,
}

// SetGNSS enables the listed constellations and disables the others the receiver supports. On
// legacy receivers the constellations come from polling CFG-GNSS, so one the receiver does not
// list cannot be enabled. Many receivers restart their GNSS engine after this change.
func (r *Receiver) SetGNSS(ctx context.Context, systems ...gps.GNSS) error {
	want := make(map[gps.GNSS]bool, len(systems))
	for _, s := range systems {
		want[s] = true
	}
	if r.identity(ctx).UsesKeys() {
		var items []ubx.Item
		for _, g := range []gps.GNSS{gps.GPS, gps.SBAS, gps.Galileo, gps.BeiDou, gps.QZSS, gps.GLONASS, gps.NavIC} {
			// NavIC is only on some receivers; leave its key alone unless asked for.
			if g == gps.NavIC && !want[g] {
				continue
			}
			items = append(items, ubx.Item{Key: gnssEnableKeys[g], Value: boolValue(want[g])})
			delete(want, g)
		}
		for g := range want {
			return fmt.Errorf("%w: cannot enable %s", ErrUnsupported, g)
		}
		return r.setKeys(ctx, items...)
	}
	m, err := r.Poll(ctx, &ubx.CfgGnss{})
	if err != nil {
		return err
	}
	cfg := m.(*ubx.CfgGnss)
	for i := range cfg.Blocks {
		b := &cfg.Blocks[i]
		g := gps.GNSS(b.GNSSID) + 1
		if want[g] {
			b.Flags |= ubx.GnssEnable
			if b.Flags&0x00FF0000 == 0 {
				b.Flags |= ubx.GnssSigL1
			}
		} else {
			b.Flags &^= ubx.GnssEnable
		}
		delete(want, g)
	}
	for g := range want {
		return fmt.Errorf("%w: receiver does not list %s", ErrUnsupported, g)
	}
	return r.Send(ctx, cfg)
}

// SetPowerSave turns the receiver's power save mode on or off.
func (r *Receiver) SetPowerSave(ctx context.Context, on bool) error {
	if r.identity(ctx).UsesKeys() {
		var mode uint64 // full power
		if on {
			mode = 2 // cyclic tracking
		}
		return r.setKeys(ctx, ubx.Item{Key: ubx.KeyPMOperateMode, Value: mode})
	}
	m := &ubx.CfgRxm{LPMode: ubx.RxmContinuous}
	if on {
		m.LPMode = ubx.RxmPowerSave
	}
	return r.Send(ctx, m)
}

// SetJammingDetection turns jamming and interference monitoring on or off. On legacy receivers
// the thresholds come from polling CFG-ITFM, or the u-blox defaults if the poll fails.
func (r *Receiver) SetJammingDetection(ctx context.Context, on bool) error {
	if r.identity(ctx).UsesKeys() {
		return r.setKeys(ctx, ubx.Item{Key: ubx.KeyItfmEnable, Value: boolValue(on)})
	}
	cfg := &ubx.CfgItfm{Config: ubx.ItfmDefaultConfig, Config2: ubx.ItfmDefaultConfig2}
	if m, err := r.Poll(ctx, &ubx.CfgItfm{}); err == nil {
		cfg = m.(*ubx.CfgItfm)
	} else if ctx.Err() != nil {
		return err
	}
	if on {
		cfg.Config |= ubx.ItfmEnable
	} else {
		cfg.Config &^= ubx.ItfmEnable
	}
	return r.Send(ctx, cfg)
}

// keyNMEAVersions maps CFG-NMEA versions to CFG-NMEA-PROTVER values.
var keyNMEAVersions = map[byte]uint64{
	ubx.NMEAVersion21:  21,
	ubx.NMEAVersion23:  23,
	ubx.NMEAVersion40:  40,
	ubx.NMEAVersion41:  41,
	ubx.NMEAVersion411: 42,
}

// SetNMEAVersion sets the NMEA protocol version, one of the ubx NMEAVersion constants. Legacy
// receivers are polled first so the rest of their NMEA settings are kept, and polled again after:
// some acknowledge a version they lack and fall back to another (a u-blox 7 takes 4.0 as 2.1),
// which returns ErrUnsupported.
func (r *Receiver) SetNMEAVersion(ctx context.Context, version byte) error {
	v, ok := keyNMEAVersions[version]
	if !ok {
		return fmt.Errorf("ublox: unknown NMEA version %#02x", version)
	}
	if r.identity(ctx).UsesKeys() {
		return r.setKeys(ctx, ubx.Item{Key: ubx.KeyNMEAProtVer, Value: v})
	}
	m, err := r.Poll(ctx, &ubx.CfgNmea{})
	if err != nil {
		return err
	}
	cfg := m.(*ubx.CfgNmea)
	cfg.NMEAVersion = version
	if err := r.Send(ctx, cfg); err != nil {
		return err
	}
	if m, err = r.Poll(ctx, &ubx.CfgNmea{}); err != nil {
		return err
	}
	if got := m.(*ubx.CfgNmea).NMEAVersion; got != version {
		return fmt.Errorf("%w: NMEA version %#02x, receiver kept %#02x", ErrUnsupported, version, got)
	}
	return nil
}

// SetTextLevels sets which INF levels the receiver sends as NMEA TXT sentences, as ubx.InfMask
// bits; 0 turns TXT off. Legacy receivers apply it to every port.
func (r *Receiver) SetTextLevels(ctx context.Context, mask byte) error {
	if r.identity(ctx).UsesKeys() {
		k, err := r.portKeys()
		if err != nil {
			return err
		}
		return r.setKeys(ctx, ubx.Item{Key: k.infNMEA, Value: uint64(mask)})
	}
	masks := []byte{mask, mask, mask, mask, mask, 0}
	return r.Send(ctx, &ubx.CfgInf{ProtocolID: ubx.InfProtoNMEA, Masks: masks})
}

// Save stores the working configuration sections in mask (ubx.Cfg bits; ubx.CfgAll for all) in
// the receiver's battery-backed memory and flash.
func (r *Receiver) Save(ctx context.Context, mask uint32) error {
	return r.Send(ctx, &ubx.CfgCfg{SaveMask: mask})
}

// Load replaces the working configuration sections in mask with the saved ones.
func (r *Receiver) Load(ctx context.Context, mask uint32) error {
	return r.Send(ctx, &ubx.CfgCfg{LoadMask: mask})
}

// ResetToDefaults erases the saved configuration and loads the factory defaults. Changing the
// port settings may change the baud rate.
func (r *Receiver) ResetToDefaults(ctx context.Context) error {
	return r.Send(ctx, &ubx.CfgCfg{ClearMask: ubx.CfgAll, LoadMask: ubx.CfgAll})
}

// Start is the kind of GNSS restart Restart performs.
type Start int

const (
	HotStart  Start = iota // keep all navigation data
	WarmStart              // discard ephemerides
	ColdStart              // discard all navigation data
)

// Restart restarts the receiver's GNSS engine. Only the GNSS engine restarts, so USB
// connections stay up. The receiver does not acknowledge it.
func (r *Receiver) Restart(ctx context.Context, start Start) error {
	m := &ubx.CfgRst{ResetMode: ubx.ResetSoftwareGNSS}
	switch start {
	case HotStart:
		m.NavBBRMask = ubx.BBRHot
	case WarmStart:
		m.NavBBRMask = ubx.BBRWarm
	case ColdStart:
		m.NavBBRMask = ubx.BBRCold
	default:
		return fmt.Errorf("ublox: unknown start %d", start)
	}
	return r.Write(ctx, m)
}

// maxValgetKeys is the most keys one CFG-VALGET request may carry.
const maxValgetKeys = 64

// GetKeys reads configuration keys from one layer (a ubx.ValGet constant) of a generation 9 or
// later receiver. The receiver rejects the whole request if it does not know a key.
func (r *Receiver) GetKeys(ctx context.Context, layer byte, keys ...ubx.Key) ([]ubx.Item, error) {
	var items []ubx.Item
	for len(keys) > 0 {
		n := min(len(keys), maxValgetKeys)
		m, err := r.request(ctx, &ubx.CfgValget{Layer: layer, Keys: keys[:n]}, func(m ubx.Message) bool {
			v, ok := m.(*ubx.CfgValget)
			return ok && len(v.Items) > 0
		})
		if err != nil {
			return items, err
		}
		items = append(items, m.(*ubx.CfgValget).Items...)
		keys = keys[n:]
	}
	return items, nil
}

// SetKeys writes configuration keys to the layers in layers (ubx.Layer bits) of a generation 9
// or later receiver.
func (r *Receiver) SetKeys(ctx context.Context, layers byte, items ...ubx.Item) error {
	return r.Send(ctx, &ubx.CfgValset{Layers: layers, Items: items})
}
