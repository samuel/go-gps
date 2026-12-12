// Command gpsmon prints fixes and satellite views from a serial NMEA or u-blox receiver, or gpsd.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
	"samuelks.com/gps/gpsd"
	"samuelks.com/gps/nmea"
	"samuelks.com/gps/serial"
	"samuelks.com/gps/ublox"
)

func main() {
	flagSerial := flag.String("serial", "", "Path to a serial NMEA receiver, e.g. /dev/ttyUSB0")
	flagBaud := flag.Int("baud", serial.DefaultBaudRate, "Serial baud rate, 0 to detect")
	flagList := flag.Bool("list", false, "List serial ports and exit")
	flagGPSD := flag.String("gpsd", "", "gpsd address, e.g. "+gpsd.DefaultAddr)
	flagUblox := flag.Bool("ublox", false, "Read the serial receiver as a u-blox: fixes from NAV-PVT, falling back to NMEA")
	flagRaw := flag.Bool("raw", false, "Also print raw protocol messages")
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
	if (*flagSerial == "") == (*flagGPSD == "") {
		fmt.Fprintln(os.Stderr, "gpsmon: give exactly one of -serial or -gpsd")
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*flagSerial, *flagBaud, *flagGPSD, *flagUblox, *flagRaw); err != nil {
		slog.Error("gpsmon failed", slog.Any("error", err))
		os.Exit(1)
	}
}

func run(serialPath string, baud int, gpsdAddr string, useUblox, raw bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	src, err := open(ctx, serialPath, baud, gpsdAddr, useUblox, raw)
	if err != nil {
		return err
	}
	//nolint:errcheck // Exiting; nothing useful to do with a close error.
	defer src.Close()

	for {
		ev, err := src.Next(ctx)
		switch {
		case errors.Is(err, context.Canceled):
			return nil
		case err != nil:
			return err
		}
		switch e := ev.(type) {
		case gps.FixEvent:
			printFix(e.Fix)
		case gps.SkyEvent:
			printSky(e.Sky)
		case gps.RawEvent:
			if s, ok := e.Message.(gonmea.Sentence); ok {
				fmt.Print(sentenceToString(s))
			} else {
				fmt.Printf("%T %+v\n", e.Message, e.Message)
			}
		}
	}
}

func open(ctx context.Context, serialPath string, baud int, gpsdAddr string, useUblox, raw bool) (gps.Source, error) {
	if gpsdAddr != "" {
		var opts []gpsd.Option
		if raw {
			opts = append(opts, gpsd.WithRawEvents())
		}
		dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return gpsd.Dial(dialCtx, gpsdAddr, opts...)
	}
	openBaud := baud
	if baud == 0 {
		openBaud = serial.DefaultBaudRate
	}
	port, err := serial.Open(serialPath, serial.WithBaud(openBaud))
	if err != nil {
		return nil, err
	}
	if baud == 0 {
		rate, err := serial.DetectBaud(ctx, port)
		if err != nil {
			_ = port.Close() // The detection error is more useful.
			return nil, err
		}
		slog.Info("Detected baud rate", slog.Int("baud", rate))
	}
	if useUblox {
		var opts []ublox.Option
		if raw {
			opts = append(opts, ublox.WithRawEvents())
		}
		return ublox.New(port, opts...), nil
	}
	var opts []nmea.Option
	if raw {
		opts = append(opts, nmea.WithRawEvents())
	}
	return nmea.New(port, opts...), nil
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
