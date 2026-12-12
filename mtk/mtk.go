// Package mtk sends PMTK commands to MediaTek-based receivers (GlobalTop PA6H, Quectel L80/L86,
// Adafruit Ultimate GPS, and many others) through an nmea.Receiver.
//
// Commands are NMEA sentences ($PMTKnnn,...) that the receiver acknowledges with
// $PMTK001,nnn,flag. A Device sends them and turns the flag into an error.
package mtk

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
)

var (
	// ErrInvalid is returned when the receiver does not recognize the command (flag 0).
	ErrInvalid = errors.New("mtk: invalid command")
	// ErrUnsupported is returned when the receiver recognizes but does not support the command
	// (flag 1).
	ErrUnsupported = errors.New("mtk: unsupported command")
	// ErrFailed is returned when the command was valid but the action failed (flag 2).
	ErrFailed = errors.New("mtk: command failed")
)

// Conn sends sentences and waits for replies. *nmea.Receiver implements it.
type Conn interface {
	Send(ctx context.Context, body string) error
	Request(ctx context.Context, body string, match func(line string) bool) (string, error)
}

// Device sends PMTK commands to a receiver.
type Device struct {
	conn Conn
}

// New returns a Device that talks through conn.
func New(conn Conn) *Device {
	return &Device{conn: conn}
}

// commandNumber returns the PMTK packet type of a command body, such as 220 for "PMTK220,1000".
func commandNumber(body string) (int, error) {
	name, _, _ := strings.Cut(body, ",")
	n, err := strconv.Atoi(strings.TrimPrefix(name, "PMTK"))
	if err != nil || !strings.HasPrefix(name, "PMTK") {
		return 0, fmt.Errorf("mtk: %q is not a PMTK command", body)
	}
	return n, nil
}

// Command sends a PMTK command body, such as "PMTK220,1000", and waits for its acknowledgement.
func (d *Device) Command(ctx context.Context, body string) error {
	n, err := commandNumber(body)
	if err != nil {
		return err
	}
	var parser gonmea.SentenceParser
	var flag int64
	_, err = d.conn.Request(ctx, body, func(line string) bool {
		if !strings.HasPrefix(line, "$PMTK001,") {
			return false
		}
		s, err := parser.Parse(line)
		if err != nil {
			return false
		}
		ack, ok := s.(gonmea.PMTK001)
		if !ok || ack.Cmd != int64(n) {
			return false
		}
		flag = ack.Flag
		return true
	})
	if err != nil {
		return err
	}
	switch flag {
	case 0:
		return fmt.Errorf("%w: %s", ErrInvalid, body)
	case 1:
		return fmt.Errorf("%w: %s", ErrUnsupported, body)
	case 2:
		return fmt.Errorf("%w: %s", ErrFailed, body)
	}
	return nil
}

// SetRate sets the interval between position fixes, 100 ms to 10 s.
func (d *Device) SetRate(ctx context.Context, period time.Duration) error {
	ms := period.Milliseconds()
	if ms < 100 || ms > 10000 {
		return fmt.Errorf("mtk: fix interval %v outside 100ms to 10s", period)
	}
	return d.Command(ctx, fmt.Sprintf("PMTK220,%d", ms))
}

// Output sets how often each sentence is sent: every N fixes, 0 never.
type Output struct {
	GLL, RMC, VTG, GGA, GSA, GSV, ZDA int
}

// DefaultOutput is the receivers' factory sentence selection: RMC, VTG, GGA, GSA every fix and
// GSV every fifth.
var DefaultOutput = Output{RMC: 1, VTG: 1, GGA: 1, GSA: 1, GSV: 5}

// SetOutput selects the NMEA sentences the receiver sends (PMTK314).
func (d *Device) SetOutput(ctx context.Context, o Output) error {
	f := make([]string, 19)
	for i := range f {
		f[i] = "0"
	}
	for i, v := range []int{o.GLL, o.RMC, o.VTG, o.GGA, o.GSA, o.GSV} {
		f[i] = strconv.Itoa(v)
	}
	f[17] = strconv.Itoa(o.ZDA)
	return d.Command(ctx, "PMTK314,"+strings.Join(f, ","))
}

// ResetOutput restores the factory sentence selection.
func (d *Device) ResetOutput(ctx context.Context) error {
	return d.Command(ctx, "PMTK314,-1")
}

// SetBaud changes the receiver's baud rate. The receiver switches without acknowledging, so the
// caller must then change its port's rate and reopen the source.
func (d *Device) SetBaud(ctx context.Context, baud int) error {
	switch baud {
	case 4800, 9600, 14400, 19200, 38400, 57600, 115200:
	default:
		return fmt.Errorf("mtk: unsupported baud rate %d", baud)
	}
	return d.conn.Send(ctx, fmt.Sprintf("PMTK251,%d", baud))
}

// SetSBAS turns SBAS (WAAS, EGNOS, MSAS) reception and its use for DGPS on or off.
func (d *Device) SetSBAS(ctx context.Context, on bool) error {
	enable, mode := "0", "0"
	if on {
		enable, mode = "1", "2"
	}
	if err := d.Command(ctx, "PMTK313,"+enable); err != nil {
		return err
	}
	return d.Command(ctx, "PMTK301,"+mode)
}

// SetGNSS selects the constellations to search (PMTK353). Receivers support different
// combinations; GPS-only modules reject anything but GPS alone.
func (d *Device) SetGNSS(ctx context.Context, gps, glonass, galileo, beidou bool) error {
	b := func(v bool) string {
		if v {
			return "1"
		}
		return "0"
	}
	return d.Command(ctx, "PMTK353,"+b(gps)+","+b(glonass)+","+b(galileo)+",0,"+b(beidou))
}

// Start is the kind of restart Restart performs.
type Start int

const (
	HotStart      Start = iota // keep all data
	WarmStart                  // discard ephemerides
	ColdStart                  // discard time, position, almanacs, and ephemerides
	FullColdStart              // cold start and reset the configuration to factory defaults
)

// Restart restarts the receiver. It does not acknowledge restarts.
func (d *Device) Restart(ctx context.Context, start Start) error {
	cmds := map[Start]string{HotStart: "PMTK101", WarmStart: "PMTK102", ColdStart: "PMTK103", FullColdStart: "PMTK104"}
	cmd, ok := cmds[start]
	if !ok {
		return fmt.Errorf("mtk: unknown start %d", start)
	}
	return d.conn.Send(ctx, cmd)
}

// Standby puts the receiver into standby until it receives another command.
func (d *Device) Standby(ctx context.Context) error {
	return d.Command(ctx, "PMTK161,0")
}

// Firmware identifies a receiver's firmware.
type Firmware struct {
	Release string // such as "AXN_2.10_3339_2012072601"
	Build   string
	Model   string // such as "PA6H"
	Extra   []string
}

// Firmware asks the receiver for its firmware release (PMTK605, answered by PMTK705).
func (d *Device) Firmware(ctx context.Context) (Firmware, error) {
	line, err := d.conn.Request(ctx, "PMTK605", func(line string) bool {
		return strings.HasPrefix(line, "$PMTK705,")
	})
	if err != nil {
		return Firmware{}, err
	}
	body, _, _ := strings.Cut(strings.TrimPrefix(line, "$PMTK705,"), "*")
	fields := strings.Split(body, ",")
	var fw Firmware
	for i, f := range fields {
		switch i {
		case 0:
			fw.Release = f
		case 1:
			fw.Build = f
		case 2:
			fw.Model = f
		default:
			fw.Extra = append(fw.Extra, f)
		}
	}
	return fw, nil
}
