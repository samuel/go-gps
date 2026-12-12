package ublox

import (
	"bytes"
	"math"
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

func TestTimePulseGPSBase(t *testing.T) {
	// The MAX-7Q's default: TIM-TP on GPS time, leap seconds from NAV-TIMEGPS.
	pulse := &ubx.TimTp{TowMS: 580263000, QErr: -3281, Week: 2448, Flags: ubx.TimTpUTCAvailable}
	data := frames(t,
		pulse, // no leap seconds yet: raw only
		&ubx.NavTimeGPS{ITOW: 580262000, Week: 2448, LeapS: 18, Valid: 7},
		pulse,
	)
	events := drain(t, newReceiver(t, readOnly{bytes.NewReader(data)}))
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1: %+v", len(events), events)
	}
	m := events[0].(gps.TimeEvent).Mark
	if want := time.Date(2026, 12, 12, 17, 10, 45, 0, time.UTC); !m.Real.Equal(want) || m.QErr != -3*time.Nanosecond {
		t.Errorf("mark = %+v, want Real %v", m, want)
	}
}

func TestDOPAfterPVT(t *testing.T) {
	// Generation 7 sends messages in configuration order: here NAV-PVT, then NAV-DOP.
	pvt := func(itow uint32) *ubx.NavPvt {
		p := *testPVT
		p.ITOW = itow
		return &p
	}
	data := frames(t,
		pvt(1000), &ubx.NavDop{ITOW: 1000, HDOP: 82}, // learns the order; this fix has no HDOP
		pvt(2000), &ubx.NavDop{ITOW: 2000, HDOP: 90},
		pvt(3000), &ubx.NavTimeGPS{ITOW: 4000}, // NAV-DOP lost; a later epoch releases the fix
		pvt(5000), &ubx.NavDop{ITOW: 5000, HDOP: 95},
		pvt(6000), &ubx.NavDop{ITOW: 6000, HDOP: 70},
		pvt(7000), // held until the stream ends
	)
	events := drain(t, newReceiver(t, readOnly{bytes.NewReader(data)}))
	var hdops []float64
	for _, ev := range events {
		hdops = append(hdops, ev.(gps.FixEvent).Fix.HDOP)
	}
	want := []float64{math.NaN(), 0.90, math.NaN(), math.NaN(), 0.70, math.NaN()}
	if len(hdops) != len(want) {
		t.Fatalf("HDOPs = %v, want %v", hdops, want)
	}
	for i, w := range want {
		if got := hdops[i]; math.IsNaN(got) != math.IsNaN(w) || math.Abs(got-w) > 1e-9 {
			t.Errorf("HDOPs = %v, want %v", hdops, want)
			break
		}
	}
}
