package ntrip

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httputil"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/stream"
)

const sourcetable = "STR;MOUNT;Berkeley;RTCM 3.2;1005(10),1077(1);2;GPS+GLO;SNIP;USA;37.87;-122.27;1;0;sNTRIP;none;B;N;5000;\r\n" +
	"CAS;rtk2go.com;2101;SNIP;;0;USA;0;0\r\n" +
	"STR;VRS;Virtual;RTCM 3.3;;2;GPS;NET;USA;0;0;1;1;gen;none;B;N;0;\r\n" +
	"ENDSOURCETABLE\r\n"

// caster is a fake NTRIP caster. It records requests and the GGA lines clients send.
type caster struct {
	t        *testing.T
	ln       net.Listener
	frames   []byte // RTCM3 frames served on MOUNT
	mu       sync.Mutex
	requests []textproto.MIMEHeader
	paths    []string
	ggas     []string
}

func newCaster(t *testing.T) *caster {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &caster{t: t, ln: ln}
	for i := range 3 {
		var err error
		c.frames, err = stream.AppendRTCM3(c.frames, bytes.Repeat([]byte{0x3E, byte(i)}, 10))
		if err != nil {
			t.Fatal(err)
		}
	}
	go c.serve()
	t.Cleanup(func() { _ = ln.Close() }) // Test over.
	return c
}

func (c *caster) url(path string, v1 bool) *Caster {
	cs, err := Parse(fmt.Sprintf("ntrip://user:secret@%s/%s", c.ln.Addr(), path))
	if err != nil {
		c.t.Fatal(err)
	}
	if v1 {
		cs.Version = 1
	}
	return cs
}

func (c *caster) serve() {
	for {
		conn, err := c.ln.Accept()
		if err != nil {
			return
		}
		go c.handle(conn)
	}
}

// handle answers one request. Write errors are ignored: the client hung up, and the test checks
// what the client got.
func (c *caster) handle(conn net.Conn) {
	defer conn.Close() //nolint:errcheck // Test server.
	br := bufio.NewReader(conn)
	tr := textproto.NewReader(br)
	line, err := tr.ReadLine()
	if err != nil {
		return
	}
	hdr, err := tr.ReadMIMEHeader()
	if err != nil {
		return
	}
	path := strings.Fields(line)[1]
	v2 := hdr.Get("Ntrip-Version") == "Ntrip/2.0"
	c.mu.Lock()
	c.requests = append(c.requests, hdr)
	c.paths = append(c.paths, path)
	c.mu.Unlock()

	switch {
	case path == "/SECRET" && hdr.Get("Authorization") != "":
		_, _ = fmt.Fprint(conn, "HTTP/1.1 401 Unauthorized\r\n\r\n")
	case path == "/" || path == "/NOPE":
		if v2 {
			_, _ = fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: gnss/sourcetable\r\nContent-Length: %d\r\n\r\n%s", len(sourcetable), sourcetable)
		} else {
			_, _ = fmt.Fprintf(conn, "SOURCETABLE 200 OK\r\nContent-Type: text/plain\r\n\r\n%s", sourcetable)
		}
	case path == "/MOUNT":
		if v2 {
			_, _ = fmt.Fprint(conn, "HTTP/1.1 200 OK\r\nContent-Type: gnss/data\r\nTransfer-Encoding: chunked\r\n\r\n")
			cw := httputil.NewChunkedWriter(conn)
			// Split frames across chunks.
			for b := c.frames; len(b) > 0; b = b[min(len(b), 7):] {
				if _, err := cw.Write(b[:min(len(b), 7)]); err != nil {
					return
				}
			}
		} else {
			_, _ = fmt.Fprint(conn, "ICY 200 OK\r\n")
			if _, err := conn.Write(append([]byte("junk"), c.frames...)); err != nil {
				return
			}
		}
		// Collect GGA lines until the client hangs up.
		for {
			l, err := br.ReadString('\n')
			if err != nil {
				return
			}
			c.mu.Lock()
			c.ggas = append(c.ggas, strings.TrimSpace(l))
			c.mu.Unlock()
		}
	default:
		_, _ = fmt.Fprint(conn, "HTTP/1.1 404 Not Found\r\n\r\n")
	}
}

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestMounts(t *testing.T) {
	c := newCaster(t)
	for _, v1 := range []bool{false, true} {
		mounts, err := c.url("", v1).Mounts(ctxT(t))
		if err != nil {
			t.Fatal(err)
		}
		if len(mounts) != 2 {
			t.Fatalf("v1=%v: %d mounts, want 2", v1, len(mounts))
		}
		m := mounts[0]
		if m.Name != "MOUNT" || m.Format != "RTCM 3.2" || m.Carrier != 2 || m.Lat != 37.87 || m.Lon != -122.27 ||
			!m.NeedsGGA || m.Authentication != "B" || m.Bitrate != 5000 || m.NavSystem != "GPS+GLO" {
			t.Errorf("v1=%v: mount = %+v", v1, m)
		}
	}
}

type frameSink struct {
	mu     sync.Mutex
	frames [][]byte
}

func (s *frameSink) WriteFrame(_ context.Context, f []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, append([]byte(nil), f...))
	return nil
}

func (s *frameSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.frames)
}

func TestForward(t *testing.T) {
	for _, v1 := range []bool{false, true} {
		c := newCaster(t)
		fix := gps.NewFix()
		fix.Mode, fix.Status = gps.Fix3D, gps.StatusGPS
		fix.Lat, fix.Lon, fix.AltMSL = 37.87, -122.27, 50
		gga := GGA(fix)
		s, err := c.url("", v1).Connect(ctxT(t), "MOUNT", string(gga))
		if err != nil {
			t.Fatalf("v1=%v: %v", v1, err)
		}
		var sink frameSink
		ctx, cancel := context.WithCancel(ctxT(t))
		done := make(chan error, 1)
		go func() {
			done <- s.Forward(ctx, &sink, func() (gps.Fix, bool) { return fix, true }, 20*time.Millisecond)
		}()
		deadline := time.Now().Add(3 * time.Second)
		for {
			c.mu.Lock()
			ggas := len(c.ggas)
			c.mu.Unlock()
			if sink.count() == 3 && ggas > 0 || time.Now().After(deadline) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("v1=%v: Forward = %v", v1, err)
		}
		if sink.count() != 3 || !bytes.Equal(bytes.Join(sink.frames, nil), c.frames) {
			t.Errorf("v1=%v: forwarded %d frames", v1, sink.count())
		}
		c.mu.Lock()
		hdr := c.requests[0]
		if len(c.ggas) == 0 || !strings.HasPrefix(c.ggas[0], "$GPGGA,") {
			t.Errorf("v1=%v: GGA lines = %q", v1, c.ggas)
		}
		c.mu.Unlock()
		if hdr.Get("Authorization") != "Basic dXNlcjpzZWNyZXQ=" || !strings.HasPrefix(hdr.Get("User-Agent"), "NTRIP ") {
			t.Errorf("v1=%v: request headers = %v", v1, hdr)
		}
		if v1 != (hdr.Get("Ntrip-Version") == "") || v1 != (hdr.Get("Ntrip-GGA") == "") {
			t.Errorf("v1=%v: request headers = %v", v1, hdr)
		}
	}
}

func TestConnectErrors(t *testing.T) {
	c := newCaster(t)
	if _, err := c.url("SECRET", false).Connect(ctxT(t), "", ""); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("Connect(SECRET) = %v, want ErrUnauthorized", err)
	}
	for _, v1 := range []bool{false, true} {
		if _, err := c.url("", v1).Connect(ctxT(t), "NOPE", ""); !errors.Is(err, ErrNoMount) {
			t.Errorf("v1=%v: Connect(NOPE) = %v, want ErrNoMount", v1, err)
		}
	}
	if _, err := c.url("", false).Connect(ctxT(t), "MISSING", ""); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("Connect(MISSING) = %v", err)
	}
	if _, err := c.url("", false).Connect(ctxT(t), "", ""); err == nil {
		t.Error("Connect accepted no mountpoint")
	}
	if _, err := Parse("ftp://host/x"); err == nil {
		t.Error("Parse accepted ftp")
	}
	if GGA(gps.NewFix()) != nil {
		t.Error("GGA without a position")
	}
}
