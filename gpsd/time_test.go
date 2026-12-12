package gpsd

import (
	"errors"
	"io"
	"testing"
	"time"

	"samuelks.com/gps"
)

func TestTimeReports(t *testing.T) {
	addr := serve(t, func(s *session) {
		s.send(
			`{"class":"TOFF","device":"/dev/ttyACM0","real_sec":1781325176,"real_nsec":0,"clock_sec":1781325176,"clock_nsec":95000000,"precision":-1}`,
			`{"class":"PPS","device":"/dev/pps0","real_sec":1781325177,"real_nsec":0,"clock_sec":1781325177,"clock_nsec":1500,"precision":-20,"shm":"NTP2","qErr":-12345}`,
		)
	})
	events, err := drain(t, dial(t, addr, WithPPS(), WithRawEvents()))
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Next err = %v", err)
	}
	want := "raw:*gpsd.Version,raw:*gpsd.Toff,gps.TimeEvent,raw:*gpsd.PPS,gps.TimeEvent"
	if got := describe(events); got != want {
		t.Fatalf("events = %s\nwant %s", got, want)
	}
	toff := events[2].(gps.TimeEvent).Mark
	if toff.Kind != gps.TimeOffset || toff.Device != "/dev/ttyACM0" || !toff.Real.Equal(time.Unix(1781325176, 0)) ||
		toff.Clock.Sub(toff.Real) != 95*time.Millisecond || toff.Real.Location() != time.UTC {
		t.Errorf("TOFF mark = %+v", toff)
	}
	pps := events[4].(gps.TimeEvent).Mark
	if pps.Kind != gps.TimePPS || pps.Precision != -20 || pps.QErr != -12*time.Nanosecond || pps.Clock.Sub(pps.Real) != 1500*time.Nanosecond {
		t.Errorf("PPS mark = %+v", pps)
	}
}
