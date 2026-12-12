// Command gpsmon prints fixes and satellite views from a serial NMEA or u-blox receiver, or gpsd.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
	"samuelks.com/gps/gpsd"
	"samuelks.com/gps/nmea"
	"samuelks.com/gps/record"
	"samuelks.com/gps/serial"
	"samuelks.com/gps/ublox"
)

// config is what the flags select.
type config struct {
	serialPath string
	baud       int
	gpsdAddr   string
	replay     string
	record     string
	speed      float64
	serve      string
	ntrip      string
	ublox      bool
	raw        bool
}

func main() {
	var c config
	flag.StringVar(&c.serialPath, "serial", "", "Path to a serial NMEA receiver, e.g. /dev/ttyUSB0")
	flag.IntVar(&c.baud, "baud", serial.DefaultBaudRate, "Serial baud rate, 0 to detect")
	flagList := flag.Bool("list", false, "List serial ports and exit")
	flag.StringVar(&c.gpsdAddr, "gpsd", "", "gpsd address, e.g. "+gpsd.DefaultAddr)
	flag.StringVar(&c.replay, "replay", "", "Play back a capture made with -record instead of a live source")
	flag.StringVar(&c.record, "record", "", "Record the serial or gpsd connection to this file")
	flag.StringVar(&c.ntrip, "ntrip", "", "Forward RTCM3 corrections from this NTRIP caster to the receiver, e.g. ntrip://user:pass@host:2101/MOUNT")
	flag.StringVar(&c.serve, "serve", "", "Also serve fixes and satellites as NMEA to TCP clients on this address, e.g. :10110")
	flag.Float64Var(&c.speed, "speed", 1, "Playback speed for -replay; 0 is as fast as possible")
	flag.BoolVar(&c.ublox, "ublox", false, "Read the serial receiver as a u-blox: fixes from NAV-PVT, falling back to NMEA")
	flag.BoolVar(&c.raw, "raw", false, "Also print raw protocol messages")
	flagDebug := flag.Bool("debug", false, "Enable debug logging")
	flag.Parse()

	if *flagDebug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}
	if *flagList {
		if err := listPorts(); err != nil {
			slog.Error("Failed to list serial ports", slog.Any("error", err))
			os.Exit(1)
		}
		return
	}
	sources := 0
	for _, s := range []string{c.serialPath, c.gpsdAddr, c.replay} {
		if s != "" {
			sources++
		}
	}
	if sources != 1 || (c.replay != "" && c.record != "") {
		fmt.Fprintln(os.Stderr, "gpsmon: give exactly one of -serial, -gpsd, or -replay; -record needs -serial or -gpsd")
		flag.Usage()
		os.Exit(2)
	}
	if err := run(c); err != nil {
		slog.Error("gpsmon failed", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(c config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var rec *record.Recorder
	if c.record != "" {
		f, err := os.Create(c.record)
		if err != nil {
			return err
		}
		defer func() {
			if err := f.Close(); err != nil {
				slog.Error("Failed to close the capture", slog.Any("error", err))
			}
		}()
		meta := record.Meta{Source: record.SourceSerial, Device: c.serialPath, Baud: c.baud}
		if c.gpsdAddr != "" {
			meta = record.Meta{Source: record.SourceGPSD, Device: c.gpsdAddr}
		}
		if rec, err = record.NewRecorder(f, meta); err != nil {
			return err
		}
		// Runs before the file closes; closing the source closes it first when there is one.
		defer func() {
			if err := rec.Close(); err != nil {
				slog.Error("Failed to write the capture", slog.Any("error", err))
			}
		}()
	}

	var out *nmea.Writer
	if c.serve != "" {
		b, err := listen(ctx, c.serve)
		if err != nil {
			return err
		}
		//nolint:errcheck // Exiting; nothing useful to do with a close error.
		defer b.Close()
		out = nmea.NewWriter(b)
	}

	src, err := open(ctx, c, rec)
	if err != nil {
		return err
	}
	//nolint:errcheck // Exiting; nothing useful to do with a close error.
	defer src.Close()

	if c.ntrip != "" {
		if err := startNTRIP(ctx, c.ntrip, src); err != nil {
			return err
		}
	}

	for {
		ev, err := src.Next(ctx)
		switch {
		case errors.Is(err, context.Canceled):
			return nil
		case errors.Is(err, io.EOF) && c.replay != "":
			return nil
		case err != nil:
			return err
		}
		if out != nil {
			if err := out.WriteEvent(ev); err != nil {
				return err
			}
		}
		switch e := ev.(type) {
		case gps.FixEvent:
			printFix(e.Fix)
		case gps.SkyEvent:
			printSky(e.Sky)
		case gps.TimeEvent:
			m := e.Mark
			fmt.Printf("TIME %-6s real=%s", m.Kind, m.Real.Format(time.RFC3339Nano))
			if !m.Clock.IsZero() {
				fmt.Printf(" clock=%s", m.Clock.Format(time.RFC3339Nano))
			}
			fmt.Printf(" qErr=%v\n", m.QErr)
		case gps.RawEvent:
			if s, ok := e.Message.(gonmea.Sentence); ok {
				fmt.Print(sentenceToString(s))
			} else {
				fmt.Printf("%T %+v\n", e.Message, e.Message)
			}
		}
	}
}

func open(ctx context.Context, c config, rec *record.Recorder) (gps.Source, error) {
	if c.replay != "" {
		p, err := record.Open(c.replay, record.WithSpeed(c.speed))
		if err != nil {
			return nil, err
		}
		meta := p.Meta()
		slog.Info("Playing capture", slog.String("source", meta.Source), slog.String("device", meta.Device),
			slog.Time("start", meta.Start))
		if meta.Source == record.SourceGPSD {
			return dialGPSD(ctx, meta.Device, c.raw, func(context.Context, string, string) (net.Conn, error) {
				return p, nil
			})
		}
		return serialSource(p, c), nil
	}
	if c.gpsdAddr != "" {
		var dial func(ctx context.Context, network, addr string) (net.Conn, error)
		if rec != nil {
			dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
				var d net.Dialer
				conn, err := d.DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return record.WrapConn(conn, rec), nil
			}
		}
		return dialGPSD(ctx, c.gpsdAddr, c.raw, dial)
	}
	openBaud := c.baud
	if c.baud == 0 {
		openBaud = serial.DefaultBaudRate
	}
	sp, err := serial.Open(c.serialPath, serial.WithBaud(openBaud))
	if err != nil {
		return nil, err
	}
	var port record.Port = sp
	if rec != nil {
		port = record.WrapPort(sp, rec)
	}
	if c.baud == 0 {
		rate, err := serial.DetectBaud(ctx, port)
		if err != nil {
			_ = port.Close() // The detection error is more useful.
			return nil, err
		}
		slog.Info("Detected baud rate", slog.Int("baud", rate))
	}
	return serialSource(port, c), nil
}

func dialGPSD(ctx context.Context, addr string, raw bool, dial func(ctx context.Context, network, addr string) (net.Conn, error)) (gps.Source, error) {
	var opts []gpsd.Option
	if raw {
		opts = append(opts, gpsd.WithRawEvents())
	}
	if dial != nil {
		opts = append(opts, gpsd.WithDialer(dial))
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return gpsd.Dial(dialCtx, addr, opts...)
}

func serialSource(port io.ReadWriteCloser, c config) gps.Source {
	if c.ublox {
		var opts []ublox.Option
		if c.raw {
			opts = append(opts, ublox.WithRawEvents())
		}
		return ublox.New(port, opts...)
	}
	var opts []nmea.Option
	if c.raw {
		opts = append(opts, nmea.WithRawEvents())
	}
	return nmea.New(port, opts...)
}

func printFix(f gps.Fix) {
	ts := "-"
	if !f.Time.IsZero() {
		ts = f.Time.Format(time.RFC3339Nano)
	}
	fmt.Printf("FIX  %s  %-7s %-9s", ts, f.Mode, f.Status)
	if f.HasPosition() {
		fmt.Printf("  %.7f %.7f", f.Lat, f.Lon)
	}
	printOpt("alt", f.AltMSL, "%.1fm")
	printOpt("speed", f.Speed, "%.2fm/s")
	printOpt("track", f.Track, "%.1f°")
	printOpt("hdop", f.HDOP, "%.2f")
	printOpt("eph", f.EPH, "%.1fm")
	if f.NumUsed > 0 {
		fmt.Printf("  used=%d", f.NumUsed)
	}
	fmt.Println()
}

func printOpt(name string, v float64, format string) {
	if !math.IsNaN(v) {
		fmt.Printf("  %s="+format, name, v)
	}
}

func printSky(s gps.SkyView) {
	counts := make(map[gps.GNSS]int)
	for _, sat := range s.Satellites {
		counts[sat.System]++
	}
	fmt.Printf("SKY  visible=%d used=%d", len(s.Satellites), s.NumUsed())
	for sys := gps.GNSSUnknown; sys <= gps.NavIC; sys++ {
		if n := counts[sys]; n > 0 {
			fmt.Printf("  %s=%d", sys, n)
		}
	}
	fmt.Println()
}

func listPorts() error {
	ports, err := serial.Ports()
	if err != nil {
		return err
	}
	for _, p := range ports {
		desc := p.Description
		if p.Device != "" {
			desc = p.Device + " (" + p.Kind.String() + ")"
			if p.Description != "" {
				desc += ": " + p.Description
			}
		}
		fmt.Printf("%-32s %s\n", p.Path, desc)
	}
	return nil
}
