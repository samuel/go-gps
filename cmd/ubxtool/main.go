// Command ubxtool inspects and configures u-blox receivers and u-blox-protocol clones over serial.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
	"samuelks.com/gps/serial"
	"samuelks.com/gps/stream"
	"samuelks.com/gps/ublox"
	"samuelks.com/gps/ubx"
)

const usage = `usage: ubxtool -serial PATH [flags] COMMAND [ARGS]

Commands:
  dump                      output seen, port settings, and message rates (run this on a silent receiver)
  info                      identify the receiver
  get NAME...               poll a message (CFG-RATE, CFG-MSG NMEA-GGA, CFG-PRT 1, NAV-PVT, ...)
                            or read configuration keys on generation 9+ (CFG-RATE-MEAS, 0x30210001)
  set SETTING ARGS          change the working configuration:
        rate MS                 measurement period
        msg NAME RATE           message rate on this port (NMEA-GGA, NAV-PVT, ...)
        proto IN OUT            protocols on this port: ubx, nmea, rtcm3, joined with +
        dyn MODEL               dynamic model number (0 portable, 2 stationary, 4 automotive, ...)
        gnss LIST               constellations to enable: GPS,GLONASS,Galileo,BeiDou,QZSS,SBAS,NavIC
        powersave on|off
        jamming on|off
        nmea VERSION            2.1, 2.3, 4.0, 4.10, or 4.11
        txt MASK                INF levels sent as TXT (0 off, 7 error+warning+notice)
        KEY=VALUE...            configuration keys, generation 9+
  preset lowpower|nmea      lowpower: tracker setup, saved; nmea: restore standard NMEA, not saved
  save                      save the working configuration
  load                      load the saved configuration
  defaults                  erase the saved configuration and load factory defaults
  reset hot|warm|cold       restart the GNSS engine
  baud RATE                 change the receiver's baud rate and follow it

Flags:
`

func main() {
	flagSerial := flag.String("serial", "", "Path to the receiver's serial port")
	flagBaud := flag.Int("baud", 0, "Serial baud rate, 0 to detect")
	flagPort := flag.String("port", "uart1", "Receiver port the connection uses: ddc, uart1, uart2, usb, spi (generation 9+)")
	flagTimeout := flag.Duration("timeout", 2*time.Second, "How long to wait for each answer")
	flagDebug := flag.Bool("debug", false, "Enable debug logging")
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), usage) //nolint:errcheck // Usage output to stderr.
		flag.PrintDefaults()
	}
	flag.Parse()
	if *flagDebug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}
	if *flagSerial == "" || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	port, ok := portNames[strings.ToLower(*flagPort)]
	if !ok {
		fmt.Fprintf(os.Stderr, "ubxtool: unknown port %q\n", *flagPort)
		os.Exit(2)
	}
	if err := run(*flagSerial, *flagBaud, port, *flagTimeout, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "ubxtool:", err)
		os.Exit(1)
	}
}

var portNames = map[string]int{
	"ddc": ubx.PortDDC, "i2c": ubx.PortDDC, "uart1": ubx.PortUART1, "uart2": ubx.PortUART2,
	"usb": ubx.PortUSB, "spi": ubx.PortSPI,
}

func run(path string, baud, port int, timeout time.Duration, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	openBaud := baud
	if baud == 0 {
		openBaud = serial.DefaultBaudRate
	}
	p, err := serial.Open(path, serial.WithBaud(openBaud))
	if err != nil {
		return err
	}
	if baud == 0 {
		rate, err := serial.DetectBaud(ctx, p)
		if err != nil {
			_ = p.Close() // The detection error is more useful.
			return err
		}
		slog.Debug("Detected baud rate", slog.Int("baud", rate))
	}
	r := ublox.New(p, ublox.WithPort(port), ublox.WithTimeout(timeout), ublox.WithRawEvents(), ublox.WithBuffer(256))
	//nolint:errcheck // Exiting; nothing useful to do with a close error.
	defer r.Close()
	seen := newTally()
	go func() {
		for {
			ev, err := r.Next(ctx)
			if err != nil {
				return
			}
			if raw, ok := ev.(gps.RawEvent); ok {
				seen.add(raw.Message)
			}
		}
	}()

	cmd, args := args[0], args[1:]
	switch cmd {
	case "dump":
		return dump(ctx, r, port, seen)
	case "info":
		return info(ctx, r)
	case "get":
		return get(ctx, r, args)
	case "set":
		return set(ctx, r, args)
	case "preset":
		if len(args) != 1 {
			return errors.New("preset needs lowpower or nmea")
		}
		switch args[0] {
		case "lowpower":
			return r.ApplyLowPowerPreset(ctx)
		case "nmea":
			return r.RestoreNMEA(ctx)
		}
		return fmt.Errorf("unknown preset %q", args[0])
	case "save":
		return r.Save(ctx, ubx.CfgAll)
	case "load":
		return r.Load(ctx, ubx.CfgAll)
	case "defaults":
		return r.ResetToDefaults(ctx)
	case "reset":
		starts := map[string]ublox.Start{"hot": ublox.HotStart, "warm": ublox.WarmStart, "cold": ublox.ColdStart}
		if len(args) != 1 {
			return errors.New("reset needs hot, warm, or cold")
		}
		s, ok := starts[args[0]]
		if !ok {
			return fmt.Errorf("unknown start %q", args[0])
		}
		return r.Restart(ctx, s)
	case "baud":
		if len(args) != 1 {
			return errors.New("baud needs a rate")
		}
		rate, err := strconv.Atoi(args[0])
		if err != nil {
			return err
		}
		return r.SetBaud(ctx, rate)
	}
	return fmt.Errorf("unknown command %q", cmd)
}

func info(ctx context.Context, r *ublox.Receiver) error {
	i, err := r.Identify(ctx)
	if err != nil {
		return err
	}
	if i.Generation == 0 {
		fmt.Println("generation: unknown (MON-VER rejected; u-blox-protocol clone)")
		return nil
	}
	fmt.Printf("generation: %d\n", i.Generation)
	if i.Protocol != (ublox.Version{}) {
		fmt.Printf("protocol:   %s\n", i.Protocol)
	}
	fmt.Printf("software:   %s\nhardware:   %s\n", i.SW, i.HW)
	if i.Model != "" {
		fmt.Printf("model:      %s\n", i.Model)
	}
	if i.Firmware != "" {
		fmt.Printf("firmware:   %s\n", i.Firmware)
	}
	for _, e := range i.Extensions {
		fmt.Printf("extension:  %s\n", e)
	}
	return nil
}

// rateMessages are the messages dump reports rates for.
var rateMessages = []string{
	"NMEA-GGA", "NMEA-GLL", "NMEA-GSA", "NMEA-GSV", "NMEA-RMC", "NMEA-VTG", "NMEA-GST", "NMEA-ZDA",
	"NMEA-TXT", "NAV-PVT", "NAV-SAT", "NAV-STATUS", "NAV-DOP", "NAV-TIMEUTC", "NAV-TIMEGPS", "NAV-POSLLH",
	"NAV-SOL", "TIM-TP",
}

// tally counts the messages the receiver sends.
type tally struct {
	mu     sync.Mutex
	counts map[string]int
}

func newTally() *tally { return &tally{counts: make(map[string]int)} }

func (t *tally) add(msg any) {
	var name string
	switch m := msg.(type) {
	case ubx.Message:
		name = ubx.MessageName(m.Class(), m.ID())
	case gonmea.Sentence:
		name = "NMEA-" + m.DataType()
	case stream.Frame:
		name = m.Protocol.String()
	default:
		return
	}
	t.mu.Lock()
	t.counts[name]++
	t.mu.Unlock()
}

func (t *tally) print() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.counts) == 0 {
		fmt.Println("  nothing")
		return
	}
	for _, name := range slices.Sorted(maps.Keys(t.counts)) {
		fmt.Printf("  %-12s %d\n", name, t.counts[name])
	}
}

// observeFor is how long dump listens to the receiver's output. Receivers report once a second
// by default.
const observeFor = 3 * time.Second

func dump(ctx context.Context, r *ublox.Receiver, port int, seen *tally) error {
	// Listen before polling: polls' answers would be counted too.
	if err := sleep(ctx, observeFor); err != nil {
		return err
	}
	fmt.Printf("observed output (%v):\n", observeFor)
	seen.print()
	i, err := r.Identify(ctx)
	if err != nil {
		return err
	}
	if i.UsesKeys() {
		return dumpKeys(ctx, r, port)
	}
	fmt.Println("ports:")
	for p := ubx.PortDDC; p <= ubx.PortSPI; p++ {
		m, err := r.Poll(ctx, &ubx.CfgPrt{PortID: byte(p)})
		if err != nil {
			fmt.Printf("  %d: %v\n", p, err)
			continue
		}
		prt := m.(*ubx.CfgPrt)
		fmt.Printf("  %d: mode=%#04x baud=%d in=%s out=%s\n", p, prt.Mode, prt.Baud, protoString(prt.InProto), protoString(prt.OutProto))
	}
	fmt.Println("message rates (DDC UART1 UART2 USB SPI):")
	for _, name := range rateMessages {
		cls, id, _ := ubx.MessageByName(name)
		m, err := r.Poll(ctx, &ubx.CfgMsg{MsgClass: cls, MsgID: id})
		if err != nil {
			fmt.Printf("  %-12s %v\n", name, err)
			continue
		}
		rates := m.(*ubx.CfgMsg).Rates
		fmt.Printf("  %-12s % d\n", name, rates[:min(len(rates), ubx.PortSPI+1)])
	}
	return nil
}

func dumpKeys(ctx context.Context, r *ublox.Receiver, port int) error {
	var keys []ubx.Key
	for _, name := range rateMessages {
		cls, id, _ := ubx.MessageByName(name)
		if k, ok := ubx.KeyMsgOut(cls, id, port); ok {
			keys = append(keys, k)
		}
	}
	prefix := map[int]string{ubx.PortDDC: "I2C", ubx.PortUART1: "UART1", ubx.PortUART2: "UART2", ubx.PortUSB: "USB", ubx.PortSPI: "SPI"}[port]
	for _, suffix := range []string{"INPROT-UBX", "INPROT-NMEA", "INPROT-RTCM3X", "OUTPROT-UBX", "OUTPROT-NMEA", "OUTPROT-RTCM3X"} {
		if k, ok := ubx.KeyByName("CFG-" + prefix + suffix); ok {
			keys = append(keys, k)
		}
	}
	if k, ok := ubx.KeyByName("CFG-" + prefix + "-BAUDRATE"); ok {
		keys = append(keys, k)
	}
	keys = append(keys, ubx.KeyRateMeas, ubx.KeyRateNav)
	// One unknown key fails a whole request, so read them one at a time.
	for _, k := range keys {
		items, err := r.GetKeys(ctx, ubx.ValGetRAM, k)
		if err != nil {
			fmt.Printf("%-36s %v\n", ubx.KeyName(k), err)
			continue
		}
		for _, it := range items {
			fmt.Printf("%-36s %d\n", ubx.KeyName(it.Key), it.Value)
		}
	}
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func protoString(mask uint16) string {
	var parts []string
	for _, p := range []struct {
		bit  uint16
		name string
	}{{ubx.ProtoUBX, "ubx"}, {ubx.ProtoNMEA, "nmea"}, {ubx.ProtoRTCM2X, "rtcm2"}, {ubx.ProtoRTCM3X, "rtcm3"}} {
		if mask&p.bit != 0 {
			parts = append(parts, p.name)
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "+")
}

func parseProto(s string) (uint16, error) {
	var mask uint16
	if s == "none" {
		return 0, nil
	}
	for p := range strings.SplitSeq(s, "+") {
		switch strings.ToLower(p) {
		case "ubx":
			mask |= ubx.ProtoUBX
		case "nmea":
			mask |= ubx.ProtoNMEA
		case "rtcm3":
			mask |= ubx.ProtoRTCM3X
		default:
			return 0, fmt.Errorf("unknown protocol %q", p)
		}
	}
	return mask, nil
}

func parseKey(s string) (ubx.Key, error) {
	if k, ok := ubx.KeyByName(strings.ToUpper(s)); ok {
		return k, nil
	}
	v, err := strconv.ParseUint(s, 0, 32)
	if err != nil {
		return 0, fmt.Errorf("unknown key %q", s)
	}
	return ubx.Key(v), nil
}

func get(ctx context.Context, r *ublox.Receiver, args []string) error {
	if len(args) == 0 {
		return errors.New("get needs a message or key name")
	}
	if cls, id, ok := ubx.MessageByName(strings.ToUpper(args[0])); ok {
		q, err := pollFor(cls, id, args[1:])
		if err != nil {
			return err
		}
		m, err := r.Poll(ctx, q)
		if err != nil {
			return err
		}
		fmt.Printf("%s %+v\n", ubx.MessageName(cls, id), m)
		return nil
	}
	keys := make([]ubx.Key, 0, len(args))
	for _, a := range args {
		k, err := parseKey(a)
		if err != nil {
			return err
		}
		keys = append(keys, k)
	}
	items, err := r.GetKeys(ctx, ubx.ValGetRAM, keys...)
	if err != nil {
		return err
	}
	for _, it := range items {
		fmt.Printf("%-36s %d\n", ubx.KeyName(it.Key), it.Value)
	}
	return nil
}

// pollFor builds the poll for a message, with the selector some messages need.
func pollFor(cls, id byte, args []string) (ubx.Message, error) {
	switch {
	case cls == ubx.ClassCFG && id == ubx.MsgCfgMsg:
		if len(args) != 1 {
			return nil, errors.New("CFG-MSG needs a message name, such as NMEA-GGA")
		}
		mc, mi, ok := ubx.MessageByName(strings.ToUpper(args[0]))
		if !ok {
			return nil, fmt.Errorf("unknown message %q", args[0])
		}
		return &ubx.CfgMsg{MsgClass: mc, MsgID: mi}, nil
	case cls == ubx.ClassCFG && (id == ubx.MsgCfgPrt || id == ubx.MsgCfgInf):
		if len(args) != 1 {
			return nil, errors.New("needs a port or protocol number")
		}
		n, err := strconv.ParseUint(args[0], 0, 8)
		if err != nil {
			return nil, err
		}
		if id == ubx.MsgCfgPrt {
			return &ubx.CfgPrt{PortID: byte(n)}, nil
		}
		return &ubx.CfgInf{ProtocolID: byte(n)}, nil
	}
	return &ubx.Raw{ClsID: cls, MsgID: id}, nil
}

var gnssNames = map[string]gps.GNSS{
	"gps": gps.GPS, "sbas": gps.SBAS, "galileo": gps.Galileo, "beidou": gps.BeiDou,
	"qzss": gps.QZSS, "glonass": gps.GLONASS, "navic": gps.NavIC,
}

var nmeaVersions = map[string]byte{
	"2.1": ubx.NMEAVersion21, "2.3": ubx.NMEAVersion23, "4.0": ubx.NMEAVersion40,
	"4.1": ubx.NMEAVersion41, "4.10": ubx.NMEAVersion41, "4.11": ubx.NMEAVersion411,
}

func onOff(args []string) (bool, error) {
	if len(args) == 1 {
		switch args[0] {
		case "on":
			return true, nil
		case "off":
			return false, nil
		}
	}
	return false, errors.New("needs on or off")
}

func uintArg(args []string, i, bits int) (uint64, error) {
	if len(args) <= i {
		return 0, errors.New("missing argument")
	}
	return strconv.ParseUint(args[i], 0, bits)
}

func set(ctx context.Context, r *ublox.Receiver, args []string) error {
	if len(args) == 0 {
		return errors.New("set needs a setting")
	}
	setting, args := args[0], args[1:]
	switch setting {
	case "rate":
		ms, err := uintArg(args, 0, 16)
		if err != nil {
			return err
		}
		return r.SetRate(ctx, time.Duration(ms)*time.Millisecond)
	case "msg":
		if len(args) != 2 {
			return errors.New("msg needs a message name and a rate")
		}
		cls, id, ok := ubx.MessageByName(strings.ToUpper(args[0]))
		if !ok {
			return fmt.Errorf("unknown message %q", args[0])
		}
		rate, err := uintArg(args, 1, 8)
		if err != nil {
			return err
		}
		return r.SetMessageRate(ctx, cls, id, byte(rate))
	case "proto":
		if len(args) != 2 {
			return errors.New("proto needs input and output protocols")
		}
		in, err := parseProto(args[0])
		if err != nil {
			return err
		}
		out, err := parseProto(args[1])
		if err != nil {
			return err
		}
		return r.SetProtocols(ctx, in, out)
	case "dyn":
		model, err := uintArg(args, 0, 8)
		if err != nil {
			return err
		}
		return r.SetDynamicModel(ctx, uint8(model))
	case "gnss":
		if len(args) != 1 {
			return errors.New("gnss needs a comma-separated list")
		}
		var systems []gps.GNSS
		for name := range strings.SplitSeq(args[0], ",") {
			g, ok := gnssNames[strings.ToLower(name)]
			if !ok {
				return fmt.Errorf("unknown constellation %q", name)
			}
			systems = append(systems, g)
		}
		return r.SetGNSS(ctx, systems...)
	case "powersave":
		on, err := onOff(args)
		if err != nil {
			return err
		}
		return r.SetPowerSave(ctx, on)
	case "jamming":
		on, err := onOff(args)
		if err != nil {
			return err
		}
		return r.SetJammingDetection(ctx, on)
	case "nmea":
		if len(args) != 1 {
			return errors.New("nmea needs a version")
		}
		v, ok := nmeaVersions[args[0]]
		if !ok {
			return fmt.Errorf("unknown NMEA version %q", args[0])
		}
		return r.SetNMEAVersion(ctx, v)
	case "txt":
		mask, err := uintArg(args, 0, 8)
		if err != nil {
			return err
		}
		return r.SetTextLevels(ctx, byte(mask))
	}
	if !strings.Contains(setting, "=") {
		return fmt.Errorf("unknown setting %q", setting)
	}
	var items []ubx.Item
	for _, a := range append([]string{setting}, args...) {
		name, value, ok := strings.Cut(a, "=")
		if !ok {
			return fmt.Errorf("%q is not KEY=VALUE", a)
		}
		k, err := parseKey(name)
		if err != nil {
			return err
		}
		v, err := strconv.ParseUint(value, 0, 64)
		if err != nil {
			return err
		}
		items = append(items, ubx.Item{Key: k, Value: v})
	}
	return r.SetKeys(ctx, ubx.LayerRAM, items...)
}
