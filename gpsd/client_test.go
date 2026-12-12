package gpsd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// serve starts a fake gpsd that waits for the WATCH command, writes lines, and then closes the
// connection unless hold is set.
func serve(t *testing.T, hold bool, lines ...string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() }) // Listener errors are irrelevant after the test.
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close() //nolint:errcheck // Test server; the client detects the close.
		watch, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil || !strings.HasPrefix(watch, "?WATCH=") {
			t.Errorf("expected WATCH command, got %q (%v)", watch, err)
			return
		}
		for _, l := range lines {
			if _, err := io.WriteString(conn, l+"\r\n"); err != nil {
				return
			}
		}
		if hold {
			_, _ = io.Copy(io.Discard, conn) // Returns when the client closes.
		}
	}()
	return ln.Addr().String()
}

func collect(t *testing.T, c *Client) []any {
	t.Helper()
	var msgs []any
	timeout := time.After(5 * time.Second)
	for {
		select {
		case m, ok := <-c.Chan():
			if !ok {
				return msgs
			}
			msgs = append(msgs, m)
		case <-timeout:
			t.Fatal("timed out waiting for channel close")
		}
	}
}

func TestClientReports(t *testing.T) {
	addr := serve(t, false,
		`{"class":"VERSION","release":"3.25","rev":"3.25","proto_major":3,"proto_minor":15}`,
		`{"class":"TPV","device":"/dev/ttyACM0","mode":3,"time":"2026-12-11T04:32:56.000Z","lat":30.20576,"lon":-140.390945,"altMSL":59.8,"speed":0.1}`,
		`not json`,
		`{"class":"TPV","mode":"bad"}`,
		`{"class":"SKY","device":"/dev/ttyACM0","hdop":0.82,"nSat":2,"uSat":1,"satellites":[{"PRN":7,"used":true},{"PRN":9,"used":false}]}`,
		`{"class":"FUTURE"}`,
		`{"class":"ERROR","message":"oops"}`,
	)
	c, err := Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close() //nolint:errcheck // Connection is already closed by the server.

	msgs := collect(t, c)
	var kinds []string
	for _, m := range msgs {
		kinds = append(kinds, fmt.Sprintf("%T", m))
	}
	want := []string{"*gpsd.Version", "*gpsd.TPV", "*gpsd.Sky", "*gpsd.GPSDError"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", kinds, want)
	}

	tpv := c.TPV()
	if tpv == nil || tpv.Mode != 3 || tpv.Lat == nil || *tpv.Lat != 30.20576 {
		t.Errorf("TPV = %+v", tpv)
	}
	if sky := c.Sky(); sky == nil || len(sky.Satellites) != 2 {
		t.Errorf("Sky = %+v", sky)
	}
	if err := c.Err(); !errors.Is(err, io.EOF) {
		t.Errorf("Err = %v, want EOF", err)
	}
}

func TestClientLargeReport(t *testing.T) {
	var sats []string
	for i := range 200 {
		sats = append(sats, fmt.Sprintf(`{"PRN":%d,"gnssid":0,"svid":%d,"az":123.4,"el":45.6,"ss":38.0,"used":true,"health":1}`, i+1, i+1))
	}
	sky := `{"class":"SKY","satellites":[` + strings.Join(sats, ",") + `]}`
	if len(sky) <= 10240 {
		t.Fatalf("test report is only %d bytes", len(sky))
	}
	c, err := Dial(serve(t, false, sky))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close() //nolint:errcheck // Connection is already closed by the server.

	msgs := collect(t, c)
	if len(msgs) != 1 || len(msgs[0].(*Sky).Satellites) != 200 {
		t.Fatalf("got %d messages", len(msgs))
	}
	if err := c.Err(); !errors.Is(err, io.EOF) {
		t.Errorf("Err = %v, want EOF", err)
	}
}

func TestClientDropsOldest(t *testing.T) {
	var lines []string
	for i := range 20 {
		lines = append(lines, fmt.Sprintf(`{"class":"TPV","mode":%d}`, i))
	}
	c, err := Dial(serve(t, false, lines...))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close() //nolint:errcheck // Connection is already closed by the server.

	// Wait for the read loop to finish before draining so drops are deterministic.
	deadline := time.Now().Add(5 * time.Second)
	for c.Err() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	msgs := collect(t, c)
	if len(msgs) != cap(c.ch) {
		t.Fatalf("got %d messages, want %d", len(msgs), cap(c.ch))
	}
	for i, m := range msgs {
		if want := 20 - cap(c.ch) + i; m.(*TPV).Mode != want {
			t.Errorf("message %d mode = %d, want %d", i, m.(*TPV).Mode, want)
		}
	}
}

func TestClientClose(t *testing.T) {
	c, err := Dial(serve(t, true, `{"class":"VERSION","release":"3.25"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	collect(t, c)
	if err := c.Err(); err != nil {
		t.Errorf("Err after Close = %v, want nil", err)
	}
}
