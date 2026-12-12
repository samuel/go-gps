package ublox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"samuelks.com/gps/ubx"
)

type step struct {
	name string
	// optional steps are skipped with a warning when the receiver rejects them.
	optional bool
	run      func(context.Context) error
}

func (r *Receiver) runSteps(ctx context.Context, steps []step) error {
	for _, s := range steps {
		err := s.run(ctx)
		if err == nil {
			continue
		}
		if s.optional && (errors.Is(err, ErrNAK) || errors.Is(err, ErrUnsupported)) {
			r.log.Warn("Receiver rejected an optional setting", slog.String("step", s.name), slog.Any("error", err))
			continue
		}
		return fmt.Errorf("%s: %w", s.name, err)
	}
	return nil
}

func (r *Receiver) rateStep(name string, cls, id, rate byte) step {
	return step{name: name, run: func(ctx context.Context) error { return r.SetMessageRate(ctx, cls, id, rate) }}
}

// ApplyLowPowerPreset configures the receiver for a battery-powered tracker and saves the result:
// TXT sentences off, jamming detection on, 1 Hz, only NMEA GGA, RMC, and GSA, power save on, and
// NMEA 4.10 on generation 8 so the extra constellations' satellites are reported. Steps the
// receiver rejects as unsupported (power save, jamming detection, the NMEA version) are skipped.
func (r *Receiver) ApplyLowPowerPreset(ctx context.Context) error {
	info := r.identity(ctx)
	steps := []step{
		{name: "disable TXT", optional: true, run: func(ctx context.Context) error { return r.SetTextLevels(ctx, 0) }},
		{name: "enable jamming detection", optional: true, run: func(ctx context.Context) error { return r.SetJammingDetection(ctx, true) }},
		{name: "set 1 Hz", run: func(ctx context.Context) error { return r.SetRate(ctx, time.Second) }},
		r.rateStep("disable GLL", ubx.ClassNMEA, ubx.MsgNmeaGLL, 0),
		r.rateStep("enable GSA", ubx.ClassNMEA, ubx.MsgNmeaGSA, 1),
		r.rateStep("disable GSV", ubx.ClassNMEA, ubx.MsgNmeaGSV, 0),
		r.rateStep("disable VTG", ubx.ClassNMEA, ubx.MsgNmeaVTG, 0),
		r.rateStep("enable RMC", ubx.ClassNMEA, ubx.MsgNmeaRMC, 1),
		r.rateStep("enable GGA", ubx.ClassNMEA, ubx.MsgNmeaGGA, 1),
		{name: "enable power save", optional: true, run: func(ctx context.Context) error { return r.SetPowerSave(ctx, true) }},
	}
	if info.Generation == 8 {
		steps = append(steps, step{name: "set NMEA 4.10", optional: true, run: func(ctx context.Context) error {
			return r.SetNMEAVersion(ctx, ubx.NMEAVersion41)
		}})
	}
	steps = append(steps, step{name: "save", run: func(ctx context.Context) error { return r.Save(ctx, ubx.CfgAll) }})
	return r.runSteps(ctx, steps)
}

// RestoreNMEA brings back standard NMEA output on a receiver another program left silent or
// UBX-only, such as gpsd in its native u-blox mode: UBX and NMEA in and out on this port, and GGA,
// GSA, GSV, RMC, and VTG every solution. Some u-blox-protocol clones reject CFG-PRT outright while
// still sending NMEA; a rejected protocol change is skipped. The change is not saved.
func (r *Receiver) RestoreNMEA(ctx context.Context) error {
	both := ubx.ProtoUBX | ubx.ProtoNMEA
	return r.runSteps(ctx, []step{
		{name: "set protocols", optional: true, run: func(ctx context.Context) error { return r.SetProtocols(ctx, both, both) }},
		r.rateStep("enable GGA", ubx.ClassNMEA, ubx.MsgNmeaGGA, 1),
		r.rateStep("enable GSA", ubx.ClassNMEA, ubx.MsgNmeaGSA, 1),
		r.rateStep("enable GSV", ubx.ClassNMEA, ubx.MsgNmeaGSV, 1),
		r.rateStep("enable RMC", ubx.ClassNMEA, ubx.MsgNmeaRMC, 1),
		r.rateStep("enable VTG", ubx.ClassNMEA, ubx.MsgNmeaVTG, 1),
	})
}
