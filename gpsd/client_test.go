package gpsd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"strings"
	"testing"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
)

const versionLine = `{"class":"VERSION","release":"3.25","rev":"3.25","proto_major":3,"proto_minor":15}`

// session is one accepted connection on the fake server after the handshake.
type session struct {
	t     *testing.T
	conn  net.Conn
	r     *bufio.Reader
	watch watchRequest
}

func (s *session) send(lines ...string) {
	for _, l := range lines {
		if _, err := io.WriteString(s.conn, l+"\r\n"); err != nil {
			return
		}
	}
}

func (s *session) readCommand() string {
	line, err := s.r.ReadString('\n')
	if err != nil {
		return ""
	}
	return strings.TrimSpace(line)
}

// serve starts a fake gpsd. Each accepted connection gets the VERSION banner, its WATCH command
// is decoded, and then the next handler runs. The connection is closed when the handler returns.
func serve(t *testing.T, handlers ...func(*session)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() }) // Listener errors are irrelevant after the test.
	go func() {
		for _, h := range handlers {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s := &session{t: t, conn: conn, r: bufio.NewReader(conn)}
			s.send(versionLine)
			cmd := s.readCommand()
			body, ok := strings.CutPrefix(cmd, "?WATCH=")
			if !ok || json.Unmarshal([]byte(strings.TrimSuffix(body, ";")), &s.watch) != nil {
				t.Errorf("expected WATCH command, got %q", cmd)
			}
			h(s)
			_ = conn.Close() // The client sees EOF.
		}
	}()
	return ln.Addr().String()
}

// hold keeps the connection open until the client closes it.
func hold(s *session) {
	_, _ = io.Copy(io.Discard, s.r) // Returns when the client closes.
}

func dial(t *testing.T, addr string, opts ...Option) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	opts = append([]Option{WithLogger(slog.New(slog.DiscardHandler))}, opts...)
	c, err := Dial(ctx, addr, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() }) // Already closed by most tests.
	return c
}

func drain(t *testing.T, c *Client) ([]gps.Event, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var events []gps.Event
	for {
		ev, err := c.Next(ctx)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("timed out waiting for events")
			}
			return events, err
		}
		events = append(events, ev)
	}
}

func describe(events []gps.Event) string {
	var kinds []string
	for _, e := range events {
		switch e := e.(type) {
		case gps.RawEvent:
			kinds = append(kinds, fmt.Sprintf("raw:%T", e.Message))
		default:
			kinds = append(kinds, fmt.Sprintf("%T", e))
		}
	}
	return strings.Join(kinds, ",")
}

func TestReports(t *testing.T) {
	addr := serve(t, func(s *session) {
		s.send(
			`{"class":"SKY","device":"/dev/ttyACM0","hdop":0.82,"vdop":1.1,"pdop":1.4,"uSat":1,"satellites":[{"PRN":7,"gnssid":0,"svid":7,"el":45,"az":120,"ss":38,"used":true},{"PRN":70,"used":false}]}`,
			`{"class":"TPV","device":"/dev/ttyACM0","mode":3,"status":2,"time":"2026-12-11T04:32:56.000Z","lat":30.20576,"lon":-140.390945,"altMSL":59.8,"altHAE":34.4,"speed":0.1,"eph":3.5}`,
			`not json`,
			`{"class":"TPV","mode":"bad"}`,
			`{"class":"FUTURE"}`,
			`{"class":"DEVICE","path":"/dev/ttyACM0","driver":"u-blox"}`,
		)
	})
	c := dial(t, addr)
	events, err := drain(t, c)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Next err = %v, want EOF", err)
	}
	want := "raw:*gpsd.Version,gps.SkyEvent,gps.FixEvent,raw:*gpsd.DeviceInfo"
	if got := describe(events); got != want {
		t.Fatalf("events = %s\nwant %s", got, want)
	}

	f := events[2].(gps.FixEvent).Fix
	if f.Mode != gps.Fix3D || f.Status != gps.StatusDGPS || f.Lat != 30.20576 || f.AltMSL != 59.8 || f.EPH != 3.5 {
		t.Errorf("fix = %+v", f)
	}
	if f.HDOP != 0.82 || f.PDOP != 1.4 || f.NumUsed != 1 {
		t.Errorf("fix DOPs/used from SKY = %f/%f/%d", f.HDOP, f.PDOP, f.NumUsed)
	}
	if !math.IsNaN(f.Climb) {
		t.Errorf("Climb = %f, want NaN", f.Climb)
	}
	if got, ok := c.Fix(); !ok || got.Lat != f.Lat {
		t.Errorf("Fix() = %+v, %v", got, ok)
	}

	sky := events[1].(gps.SkyEvent).Sky
	if len(sky.Satellites) != 2 {
		t.Fatalf("satellites = %+v", sky.Satellites)
	}
	if s := sky.Satellites[0]; s.System != gps.GPS || s.SVID != 7 || s.SNR != 38 || !s.Used {
		t.Errorf("satellite 0 = %+v", s)
	}
	if s := sky.Satellites[1]; s.System != gps.GLONASS || s.SVID != 6 || !math.IsNaN(s.Elevation) {
		t.Errorf("satellite 1 = %+v", s)
	}
	if st := c.Stats(); st.Reports != 3 || st.DecodeErrors != 2 {
		t.Errorf("Stats = %+v", st)
	}
	if v := c.Version(); v == nil || v.Release != "3.25" {
		t.Errorf("Version = %+v", v)
	}
}

func TestWatchOptions(t *testing.T) {
	got := make(chan watchRequest, 1)
	addr := serve(t, func(s *session) {
		got <- s.watch
		s.send(
			sentence("GPGLL,3012.3456,N,14023.4567,W,043256.00,A,A"),
			"b56201",
		)
	})
	c := dial(t, addr, WithDevice("/dev/ttyACM0"), WithNMEA(), WithPPS(), WithRawData(1))
	w := <-got
	if want := (watchRequest{Enable: true, JSON: true, NMEA: true, Raw: 1, PPS: true, Device: "/dev/ttyACM0"}); w != want {
		t.Errorf("WATCH = %+v, want %+v", w, want)
	}
	events, _ := drain(t, c)
	if got, want := describe(events), "raw:*gpsd.Version,raw:nmea.GLL,raw:gpsd.RawLine"; got != want {
		t.Errorf("events = %s, want %s", got, want)
	}
	_ = gonmea.GLL{} // The NMEA line decodes to a go-nmea sentence.
}

func sentence(body string) string {
	return "$" + body + "*" + gonmea.Checksum(body)
}

func TestRawEvents(t *testing.T) {
	addr := serve(t, func(s *session) {
		s.send(`{"class":"TPV","mode":1}`)
	})
	events, _ := drain(t, dial(t, addr, WithRawEvents()))
	if got, want := describe(events), "raw:*gpsd.Version,raw:*gpsd.TPV,gps.FixEvent"; got != want {
		t.Errorf("events = %s, want %s", got, want)
	}
}

func TestLargeReport(t *testing.T) {
	var sats []string
	for i := range 200 {
		sats = append(sats, fmt.Sprintf(`{"PRN":%d,"gnssid":0,"svid":%d,"az":123.4,"el":45.6,"ss":38.0,"used":true,"health":1}`, i+1, i+1))
	}
	sky := `{"class":"SKY","satellites":[` + strings.Join(sats, ",") + `]}`
	if len(sky) <= 10240 {
		t.Fatalf("test report is only %d bytes", len(sky))
	}
	addr := serve(t, func(s *session) { s.send(sky) })
	c := dial(t, addr)
	events, err := drain(t, c)
	if !errors.Is(err, io.EOF) {
		t.Errorf("Next err = %v, want EOF", err)
	}
	if v, ok := c.Sky(); !ok || len(v.Satellites) != 200 || len(events) != 2 {
		t.Fatalf("sky has %d satellites, %d events", len(v.Satellites), len(events))
	}
}

func TestDrops(t *testing.T) {
	addr := serve(t, func(s *session) {
		for i := range 20 {
			s.send(fmt.Sprintf(`{"class":"TPV","mode":%d}`, i%4))
		}
	})
	c := dial(t, addr, WithBuffer(4))
	deadline := time.Now().Add(5 * time.Second)
	for c.Stats().Reports < 20 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	events, _ := drain(t, c)
	if len(events) != 4 || c.Stats().Dropped != 17 {
		t.Errorf("got %d events, %d dropped", len(events), c.Stats().Dropped)
	}
}

func TestClose(t *testing.T) {
	c := dial(t, serve(t, hold))
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := c.Next(t.Context()); !errors.Is(err, gps.ErrClosed) {
		t.Errorf("Next after Close = %v, want ErrClosed", err)
	}
	if _, err := c.Poll(t.Context()); err == nil {
		t.Error("Poll after Close succeeded")
	}
}

func TestHandshakeTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck // Test listener.
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()               //nolint:errcheck // Test server.
		_, _ = io.Copy(io.Discard, conn) // Never sends VERSION.
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := Dial(ctx, ln.Addr().String()); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Dial err = %v, want deadline exceeded", err)
	}
}

func TestHandshakeNotGPSD(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck // Test listener.
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()                                 //nolint:errcheck // Test server.
		_, _ = io.WriteString(conn, "SSH-2.0-OpenSSH\r\n") // Client fails the handshake.
	}()
	if _, err := Dial(t.Context(), ln.Addr().String()); err == nil || !strings.Contains(err.Error(), "expected VERSION") {
		t.Errorf("Dial err = %v", err)
	}
}

func TestRequests(t *testing.T) {
	addr := serve(t, func(s *session) {
		for {
			switch cmd := s.readCommand(); cmd {
			case "?POLL;":
				s.send(`{"class":"TPV","mode":3}`, `{"class":"POLL","active":1,"tpv":[{"class":"TPV","mode":3}],"sky":[]}`)
			case "?DEVICES;":
				s.send(`{"class":"ERROR","message":"busy"}`, `{"class":"DEVICES","devices":[{"class":"DEVICE","path":"/dev/ttyACM0"}]}`)
			case "":
				return
			}
		}
	})
	c := dial(t, addr)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	p, err := c.Poll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.Active != 1 || len(p.TPV) != 1 || p.TPV[0].Mode != gps.Fix3D {
		t.Errorf("Poll = %+v", p)
	}

	var er *ErrorReport
	if _, err := c.Devices(ctx); !errors.As(err, &er) || er.Message != "busy" {
		t.Fatalf("Devices err = %v, want ERROR report", err)
	}
	devs, err := c.Devices(ctx)
	if err == nil {
		// The DEVICES reply to the failed request arrives first.
		if len(devs) != 1 || devs[0].Path != "/dev/ttyACM0" {
			t.Errorf("Devices = %+v", devs)
		}
	} else if !errors.As(err, &er) {
		t.Fatalf("Devices err = %v", err)
	}
}

func TestRequestAfterDisconnect(t *testing.T) {
	addr := serve(t, func(s *session) {
		s.readCommand() // Drop the connection without answering.
	})
	c := dial(t, addr)
	if _, err := c.Poll(t.Context()); !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		t.Errorf("Poll err = %v, want EOF", err)
	}
}

func TestReconnect(t *testing.T) {
	addr := serve(t,
		func(s *session) { s.send(`{"class":"TPV","mode":2,"lat":1,"lon":2}`) },
		func(s *session) {
			s.send(`{"class":"TPV","mode":3,"lat":3,"lon":4}`)
			hold(s)
		},
	)
	c := dial(t, addr, WithReconnect(time.Millisecond, 10*time.Millisecond))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var lats []float64
	for len(lats) < 2 {
		ev, err := c.Next(ctx)
		if err != nil {
			t.Fatalf("Next: %v (got %v)", err, lats)
		}
		if fe, ok := ev.(gps.FixEvent); ok {
			lats = append(lats, fe.Fix.Lat)
		}
	}
	if lats[0] != 1 || lats[1] != 3 {
		t.Errorf("lats = %v", lats)
	}
	if n := c.Stats().Reconnects; n != 1 {
		t.Errorf("Reconnects = %d", n)
	}
}
