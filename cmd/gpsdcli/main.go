// Command gpsdcli shows the current position and satellites reported by gpsd.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/gpsd"
)

func main() {
	addr := flag.String("addr", gpsd.DefaultAddr, "gpsd address")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, *addr); err != nil {
		fmt.Fprintf(os.Stderr, "\n%v\n", err)
		os.Exit(1) //nolint:gocritic // stop only matters while running.
	}
}

func run(ctx context.Context, addr string) error {
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	c, err := gpsd.Dial(dialCtx, addr)
	cancel()
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	//nolint:errcheck // Exiting; nothing useful to do with a close error.
	defer c.Close()

	var fix *gps.Fix
	var sky *gps.SkyView
	first := true
	for {
		ev, err := c.Next(ctx)
		if errors.Is(err, context.Canceled) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("disconnected: %w", err)
		}
		switch e := ev.(type) {
		case gps.FixEvent:
			fix = &e.Fix
		case gps.SkyEvent:
			sky = &e.Sky
		default:
			continue
		}
		if first {
			fmt.Print("\033[2J") // clear screen once
			first = false
		}
		fmt.Print("\033[H") // move cursor to top-left
		render(addr, fix, sky)
	}
}

func render(addr string, fix *gps.Fix, sky *gps.SkyView) {
	var b strings.Builder

	fmt.Fprintf(&b, "gpsd  %s\n\n", addr)

	fmt.Fprintf(&b, "%-12s", "Position")
	if fix != nil {
		fmt.Fprintf(&b, "  mode: %-8s status: %-9s", fix.Mode, fix.Status)
		if !fix.Time.IsZero() {
			fmt.Fprintf(&b, "   time: %s", fix.Time.Format(time.RFC3339))
		}
	}
	fmt.Fprintln(&b)

	if fix != nil {
		printOptF(&b, "  latitude ", fix.Lat, "°")
		printOptF(&b, "  longitude", fix.Lon, "°")
		printOptF(&b, "  alt (MSL)", fix.AltMSL, " m")
		printOptF(&b, "  speed    ", fix.Speed, " m/s")
		printOptF(&b, "  track    ", fix.Track, "°")
		printOptF(&b, "  climb    ", fix.Climb, " m/s")
		printOptF(&b, "  eph      ", fix.EPH, " m")
		printOptF(&b, "  hdop     ", fix.HDOP, "")
		printOptF(&b, "  vdop     ", fix.VDOP, "")
		printOptF(&b, "  pdop     ", fix.PDOP, "")
	}

	fmt.Fprintln(&b)
	fmt.Fprintf(&b, "%-12s", "Satellites")
	if sky != nil {
		fmt.Fprintf(&b, "  used: %d  visible: %d", sky.NumUsed(), len(sky.Satellites))
	}
	fmt.Fprintln(&b)

	// Clear to the end of the screen so shorter renders don't leave old lines behind.
	b.WriteString("\033[J")
	fmt.Print(b.String())
}

func printOptF(b *strings.Builder, label string, v float64, unit string) {
	if math.IsNaN(v) {
		return
	}
	fmt.Fprintf(b, "%s  %10.4f%s\n", label, v, unit)
}
