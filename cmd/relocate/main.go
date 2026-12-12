// Command relocate rewrites a capture so its positions start at another place, keeping the
// movement between fixes, before the capture is shared or committed:
//
//	relocate -lat 30 -lon -140 session.rec shared.rec
//	relocate -lat 30 -lon -140 -w testdata/*.rec
//
// Satellite azimuths and elevations are kept, so a relocated capture still shows the region it
// was made in.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"samuelks.com/gps/record"
)

func main() {
	lat := flag.Float64("lat", 30, "Latitude of the first position after relocation, degrees")
	lon := flag.Float64("lon", -140, "Longitude of the first position after relocation, degrees")
	inPlace := flag.Bool("w", false, "Rewrite each capture in place")
	flag.Usage = func() {
		//nolint:errcheck // Usage output to stderr.
		fmt.Fprintf(flag.CommandLine.Output(), "usage: relocate [-lat L -lon L] IN OUT\n       relocate [-lat L -lon L] -w FILE...\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	var err error
	switch {
	case *inPlace && flag.NArg() > 0:
		for _, path := range flag.Args() {
			if err = rewrite(path, path, *lat, *lon); err != nil {
				break
			}
		}
	case !*inPlace && flag.NArg() == 2:
		err = rewrite(flag.Arg(0), flag.Arg(1), *lat, *lon)
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		slog.Error("Failed to relocate capture", slog.Any("error", err))
		os.Exit(1)
	}
}

// rewrite relocates in into a temporary file next to out, then renames it over out.
func rewrite(in, out string, lat, lon float64) (err error) {
	src, err := os.Open(in)
	if err != nil {
		return err
	}
	defer src.Close() //nolint:errcheck // Read-only.
	tmp, err := os.CreateTemp(filepath.Dir(out), ".relocate-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name()) // Best effort; the error that matters is err.
		}
	}()
	if err := record.Relocate(tmp, src, lat, lon); err != nil {
		return errors.Join(fmt.Errorf("%s: %w", in, err), tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(in); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), out)
}
