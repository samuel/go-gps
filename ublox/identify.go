package ublox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"samuelks.com/gps/ubx"
)

// Version is a UBX protocol version, such as 18.00.
type Version struct {
	Major, Minor int
}

// AtLeast reports whether v is major.minor or later.
func (v Version) AtLeast(major, minor int) bool {
	return v.Major > major || v.Major == major && v.Minor >= minor
}

func (v Version) String() string {
	return fmt.Sprintf("%d.%02d", v.Major, v.Minor)
}

// Info identifies a receiver.
type Info struct {
	// Generation is the u-blox hardware generation: 5 to 10, or 0 when the receiver did not
	// identify itself, as u-blox-protocol clones that reject MON-VER do not.
	Generation int
	// Protocol is the UBX protocol version, zero if the receiver does not report it (generation
	// 7 and earlier report it only in startup TXT sentences).
	Protocol   Version
	SW         string   // software version
	HW         string   // hardware version
	Firmware   string   // FWVER extension, such as "SPG 3.01"
	Model      string   // MOD extension, such as "NEO-M8N"
	Extensions []string // all MON-VER extensions
}

// UsesKeys reports whether the receiver is configured with configuration keys (CFG-VALSET)
// rather than the legacy CFG messages.
func (i Info) UsesKeys() bool {
	return i.Generation >= 9
}

// Identify polls MON-VER and reports what the receiver is. A receiver that rejects the poll is a
// u-blox-protocol clone: Identify returns an Info with Generation 0 and no error, and
// configuration uses the legacy CFG messages, which clones implement. The result is remembered
// for configuration.
func (r *Receiver) Identify(ctx context.Context) (Info, error) {
	m, err := r.Poll(ctx, &ubx.MonVer{})
	var info Info
	switch {
	case errors.Is(err, ErrNAK):
		r.log.Debug("Receiver rejected MON-VER; treating it as a u-blox-protocol clone")
	case err != nil:
		return Info{}, err
	default:
		info = parseMonVer(m.(*ubx.MonVer))
	}
	r.mu.Lock()
	r.info = &info
	r.mu.Unlock()
	return info, nil
}

// identity returns the remembered Info, identifying the receiver first if needed. A receiver that
// cannot be identified is configured as an unknown one.
func (r *Receiver) identity(ctx context.Context) Info {
	r.mu.Lock()
	info := r.info
	r.mu.Unlock()
	if info != nil {
		return *info
	}
	i, err := r.Identify(ctx)
	if err != nil {
		r.log.Debug("Failed to identify receiver", slog.Any("error", err))
	}
	return i
}

func parseMonVer(m *ubx.MonVer) Info {
	info := Info{SW: m.SW, HW: m.HW, Extensions: m.Extensions, Generation: hwGeneration(m.HW)}
	for _, ext := range m.Extensions {
		key, value, ok := strings.Cut(ext, "=")
		if !ok {
			key, value, ok = strings.Cut(ext, " ")
		}
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch key {
		case "PROTVER":
			info.Protocol = parseVersion(value)
		case "FWVER":
			info.Firmware = value
		case "MOD":
			info.Model = value
		}
	}
	if info.Generation == 0 {
		info.Generation = protocolGeneration(info.Protocol)
	}
	return info
}

// hwGeneration maps MON-VER's hardware version to a generation.
func hwGeneration(hw string) int {
	v, err := strconv.ParseUint(strings.TrimSpace(hw), 16, 32)
	if err != nil {
		return 0
	}
	switch v {
	case 0x00040005:
		return 5
	case 0x00040007:
		return 6
	case 0x00070000:
		return 7
	case 0x00080000:
		return 8
	case 0x00190000:
		return 9
	case 0x000A0000:
		return 10
	}
	return 0
}

// protocolGeneration guesses the generation from the protocol version for hardware versions
// hwGeneration does not know.
func protocolGeneration(v Version) int {
	switch {
	case v.AtLeast(34, 0):
		return 10
	case v.AtLeast(27, 0):
		return 9
	case v.AtLeast(15, 0):
		return 8
	}
	return 0
}

func parseVersion(s string) Version {
	major, minor, _ := strings.Cut(s, ".")
	var v Version
	v.Major, _ = strconv.Atoi(major)
	v.Minor, _ = strconv.Atoi(minor)
	return v
}
