package mtk

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"samuelks.com/gps/nmea"
	"samuelks.com/gps/stream"
)

// receiver simulates a MediaTek module: it answers every command it receives through reply.
func receiver(t *testing.T, reply func(body string) []string) (*Device, func() []string) {
	t.Helper()
	host, dev := net.Pipe()
	r := nmea.New(host, nmea.WithTimeout(300*time.Millisecond))
	t.Cleanup(func() { _ = r.Close() }) // Nothing to report in a test.
	var mu sync.Mutex
	var got []string
	go func() {
		br := bufio.NewReader(dev)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			body, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "$"), "*")
			mu.Lock()
			got = append(got, body)
			mu.Unlock()
			for _, out := range reply(body) {
				if _, err := dev.Write(stream.AppendNMEA(nil, out)); err != nil {
					return
				}
			}
		}
	}()
	return New(r), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

func ack(body string, flag int) string {
	n, _ := commandNumber(body)
	return fmt.Sprintf("PMTK001,%d,%d", n, flag)
}

func TestCommands(t *testing.T) {
	d, sent := receiver(t, func(body string) []string {
		switch {
		case strings.HasPrefix(body, "PMTK353"):
			return []string{ack(body, 1)}
		case strings.HasPrefix(body, "PMTK161"):
			return []string{"GPGGA,,,,,,0,00,99.99,,,,,,", ack(body, 2)}
		case body == "PMTK605":
			return []string{"PMTK705,AXN_2.10_3339_2012072601,5223,PA6H,1.0"}
		case strings.HasPrefix(body, "PMTK"):
			// An acknowledgement for some other command must not answer this one.
			return []string{"PMTK001,999,3", ack(body, 3)}
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if err := d.SetRate(ctx, 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := d.SetOutput(ctx, Output{RMC: 1, GGA: 1, ZDA: 1}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSBAS(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := d.SetGNSS(ctx, true, true, false, false); !errors.Is(err, ErrUnsupported) {
		t.Errorf("SetGNSS = %v, want ErrUnsupported", err)
	}
	if err := d.Standby(ctx); !errors.Is(err, ErrFailed) {
		t.Errorf("Standby = %v, want ErrFailed", err)
	}
	fw, err := d.Firmware(ctx)
	if err != nil || fw.Release != "AXN_2.10_3339_2012072601" || fw.Model != "PA6H" || len(fw.Extra) != 1 {
		t.Errorf("Firmware = %+v, %v", fw, err)
	}
	if err := d.Restart(ctx, ColdStart); err != nil {
		t.Fatal(err)
	}
	if err := d.SetBaud(ctx, 115200); err != nil {
		t.Fatal(err)
	}
	if err := d.SetBaud(ctx, 1234); err == nil {
		t.Error("SetBaud accepted 1234")
	}
	if err := d.SetRate(ctx, time.Minute); err == nil {
		t.Error("SetRate accepted a minute")
	}
	if err := d.Command(ctx, "GPGGA"); err == nil {
		t.Error("Command accepted a non-PMTK body")
	}

	want := []string{
		"PMTK220,200",
		"PMTK314,0,1,0,1,0,0,0,0,0,0,0,0,0,0,0,0,0,1,0",
		"PMTK313,1", "PMTK301,2",
		"PMTK353,1,1,0,0,0",
		"PMTK161,0",
		"PMTK605",
		"PMTK103",
		"PMTK251,115200",
	}
	// The last write may still be in flight.
	deadline := time.Now().Add(time.Second)
	for len(sent()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := strings.Join(sent(), "\n"); got != strings.Join(want, "\n") {
		t.Errorf("sent:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

func TestCommandTimeout(t *testing.T) {
	d, _ := receiver(t, func(string) []string { return nil })
	if err := d.SetRate(t.Context(), time.Second); !errors.Is(err, nmea.ErrTimeout) {
		t.Errorf("SetRate = %v, want nmea.ErrTimeout", err)
	}
}
