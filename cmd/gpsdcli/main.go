package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"samuelks.com/gps/gpsd"
)

func main() {
	addr := flag.String("addr", gpsd.DefaultAddr, "gpsd address")
	flag.Parse()

	c, err := gpsd.Dial(*addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "connect: %v\n", err)
		os.Exit(1)
	}
	//nolint:errcheck
	defer c.Close()

	var tpv *gpsd.TPV
	var sky *gpsd.Sky
	first := true

	for msg := range c.Chan() {
		switch m := msg.(type) {
		case *gpsd.TPV:
			tpv = m
		case *gpsd.Sky:
			sky = m
		default:
			continue
		}
		if first {
			fmt.Print("\033[2J") // clear screen once
			first = false
		}
		fmt.Print("\033[H") // move cursor to top-left
		render(*addr, tpv, sky)
	}

	if err := c.Err(); err != nil {
		fmt.Printf("\nDisconnected: %v\n", err)
		return
	}
	fmt.Println("\nDisconnected.")
}

func render(addr string, tpv *gpsd.TPV, sky *gpsd.Sky) {
	var b strings.Builder

	fmt.Fprintf(&b, "gpsd  %s\n\n", addr)

	fmt.Fprintf(&b, "%-12s", "Position")
	if tpv != nil {
		fmt.Fprintf(&b, "  mode: %s", modeName(tpv.Mode))
		if tpv.Time != nil {
			fmt.Fprintf(&b, "   time: %s", tpv.Time.UTC().Format(time.RFC3339))
		}
	}
	fmt.Fprintln(&b)

	if tpv != nil {
		printOptF(&b, "  latitude ", tpv.Lat, "°")
		printOptF(&b, "  longitude", tpv.Lon, "°")
		printOptF(&b, "  alt (MSL)", tpv.AltMSL, " m")
		printOptF(&b, "  speed    ", tpv.Speed, " m/s")
		printOptF(&b, "  track    ", tpv.Track, "°")
		printOptF(&b, "  climb    ", tpv.Climb, " m/s")
	}

	fmt.Fprintln(&b)
	fmt.Fprintf(&b, "%-12s", "Satellites")
	if sky != nil {
		if sky.USat != nil {
			fmt.Fprintf(&b, "  used: %d", *sky.USat)
		}
		if sky.NSat != nil {
			fmt.Fprintf(&b, "  visible: %d", *sky.NSat)
		}
		printOptF(&b, "\n  hdop    ", sky.HDop, "")
		printOptF(&b, "  vdop    ", sky.VDop, "")
		printOptF(&b, "  pdop    ", sky.PDop, "")
	}
	fmt.Fprintln(&b)

	fmt.Print(b.String())
}

func modeName(mode int) string {
	switch mode {
	case 1:
		return "no fix"
	case 2:
		return "2D"
	case 3:
		return "3D"
	default:
		return "unknown"
	}
}

func printOptF(b *strings.Builder, label string, v *float64, unit string) {
	if v == nil {
		return
	}
	fmt.Fprintf(b, "%s  %10.4f%s\n", label, *v, unit)
}
