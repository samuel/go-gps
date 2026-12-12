package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"

	"samuelks.com/gps/gps"
)

func main() {
	flagDevice := flag.String("d", "/dev/ttyUSB0", "Path to serial device")
	flagBaud := flag.Int("b", gps.DefaultBaudRate, "Baud rate")
	flagDebug := flag.Bool("debug", false, "Enable debug logging")
	flag.Parse()

	if *flagDebug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	port, err := gps.OpenSerial(*flagDevice, *flagBaud)
	if err != nil {
		slog.Error("Failed to open serial port", slog.String("device", *flagDevice), slog.Any("error", err))
		os.Exit(1)
	}

	gd := gps.New(port)
	//nolint:errcheck // Exiting; nothing useful to do with a close error.
	defer gd.Close()

	gpsCh := gd.Chan()
	for {
		select {
		case s, ok := <-gpsCh:
			if !ok {
				if err := gd.Err(); err != nil {
					slog.Error("GPS read failed", slog.Any("error", err))
				}
				return
			}
			fmt.Print(gps.SentenceToString(s))
		case <-ctx.Done():
			return
		}
	}
}
