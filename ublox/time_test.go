package ublox

import (
	"bytes"
	"testing"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/ubx"
)

func TestTimePulse(t *testing.T) {
	// Week 2448, Saturday 12:00:00.5 UTC: 2026-12-12.
	utc := ubx.TimTpTimeBaseUTC | ubx.TimTpUTCAvailable
	data := frames(t,
		&ubx.TimTp{TowMS: 6*86400000 + 12*3600000, TowSubMS: 1 << 31, QErr: -2500, Week: 2448, Flags: utc},
		&ubx.TimTp{TowMS: 1000, Week: 2448},                                    // GNSS time base: raw only
		&ubx.TimTp{TowMS: 2000, Week: 2448, Flags: utc | ubx.TimTpQErrInvalid}, // no quantization error
	)
	events := drain(t, newReceiver(t, readOnly{bytes.NewReader(data)}))
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}
	m := events[0].(gps.TimeEvent).Mark
	want := time.Date(2026, 12, 12, 12, 0, 0, 500_000, time.UTC)
	if m.Kind != gps.TimePulse || !m.Real.Equal(want) || m.QErr != -2*time.Nanosecond || !m.Clock.IsZero() {
		t.Errorf("mark = %+v, want Real %v", m, want)
	}
	if m := events[1].(gps.TimeEvent).Mark; m.QErr != 0 {
		t.Errorf("QErr = %v with qErrInvalid set", m.QErr)
	}
}
