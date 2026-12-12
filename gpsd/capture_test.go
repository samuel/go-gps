package gpsd

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/record"
)

func dialCapture(t *testing.T, path string) *Client {
	t.Helper()
	p, err := record.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, p.Meta().Device, WithBuffer(256), WithDialer(func(context.Context, string, string) (net.Conn, error) {
		return p, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() }) // Already stopped at EOF.
	return c
}

// A gpsd 3.25 session with the uConsole module in native u-blox mode: every epoch arrives as two
// TPV and two SKY reports, and SKY reports carry DOPs but no satellite list.
func TestCaptureUConsoleGPSD(t *testing.T) {
	c := dialCapture(t, "../testdata/uconsole-gpsd.rec")
	events, err := drain(t, c)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Next err = %v, want EOF", err)
	}
	if v := c.Version(); v == nil || v.Release != "3.25" {
		t.Errorf("Version = %+v", v)
	}
	times := map[time.Time]int{}
	var skies int
	for _, ev := range events {
		switch e := ev.(type) {
		case gps.FixEvent:
			if !e.Fix.HasPosition() || e.Fix.Mode != gps.Fix3D {
				t.Fatalf("fix = %+v", e.Fix)
			}
			times[e.Fix.Time]++
		case gps.SkyEvent:
			if len(e.Sky.Satellites) != 0 {
				t.Errorf("SKY with %d satellites, want DOPs only", len(e.Sky.Satellites))
			}
			skies++
		}
	}
	doubled := 0
	for _, n := range times {
		if n == 2 {
			doubled++
		}
	}
	if len(times) < 15 || doubled < len(times)-2 {
		t.Errorf("%d epochs, %d of them doubled", len(times), doubled)
	}
	if skies == 0 {
		t.Error("no SKY reports")
	}
	if st := c.Stats(); st.DecodeErrors != 0 {
		t.Errorf("Stats = %+v", st)
	}
}

// The start of a session as gpsd opens the device: SKY reports before the first fix, then the
// satellite list. The capture ends mid-record, as one whose recorder was killed does.
func TestCaptureUConsoleGPSDStartup(t *testing.T) {
	c := dialCapture(t, "../testdata/uconsole-gpsd-startup.rec")
	events, err := drain(t, c)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Next err = %v, want EOF", err)
	}
	var fixes, maxSats int
	for _, ev := range events {
		switch e := ev.(type) {
		case gps.FixEvent:
			fixes++
		case gps.SkyEvent:
			maxSats = max(maxSats, len(e.Sky.Satellites))
		}
	}
	if fixes == 0 || maxSats < 12 {
		t.Errorf("got %d fixes, at most %d satellites", fixes, maxSats)
	}
}
