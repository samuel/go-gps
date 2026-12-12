package record

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// capture builds a capture whose chunks are spaced by step.
func capture(t *testing.T, step time.Duration, chunks ...Chunk) []byte {
	t.Helper()
	var buf bytes.Buffer
	start := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	rec, err := NewRecorder(&buf, Meta{Source: SourceSerial, Device: "/dev/ttyS0", Baud: 9600, Start: start})
	if err != nil {
		t.Fatal(err)
	}
	now := start
	rec.now = func() time.Time { return now }
	for _, c := range chunks {
		now = now.Add(step)
		if err := rec.Record(c.Dir, c.Data); err != nil {
			t.Fatal(err)
		}
	}
	if err := rec.Flush(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRoundTrip(t *testing.T) {
	data := capture(t, 10*time.Millisecond,
		Chunk{Dir: Received, Data: []byte("$GPGGA")},
		Chunk{Dir: Sent, Data: []byte{0xB5, 0x62}},
		Chunk{Dir: Received, Data: []byte(",1,2\r\n")},
	)
	rd, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if m := rd.Meta(); m.Source != SourceSerial || m.Baud != 9600 || m.Device != "/dev/ttyS0" {
		t.Errorf("Meta = %+v", m)
	}
	var got []Chunk
	for {
		c, err := rd.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, c)
	}
	if len(got) != 3 || got[1].Dir != Sent || got[2].Delay != 10*time.Millisecond || string(got[2].Data) != ",1,2\r\n" {
		t.Errorf("chunks = %+v", got)
	}

	// Playback returns only what was received.
	p, err := NewPlayer(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	all, err := io.ReadAll(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(all) != "$GPGGA,1,2\r\n" {
		t.Errorf("played %q", all)
	}
	if n, err := p.Write([]byte("x")); n != 1 || err != nil {
		t.Errorf("Write = %d, %v", n, err)
	}
	if p.Mode().BaudRate != 9600 {
		t.Errorf("Mode = %+v", p.Mode())
	}
}

func TestTruncated(t *testing.T) {
	data := capture(t, time.Millisecond, Chunk{Dir: Received, Data: []byte("hello")})
	rd, err := NewReader(bytes.NewReader(data[:len(data)-2]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rd.Next(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Next = %v, want ErrUnexpectedEOF", err)
	}
	p, err := NewPlayer(bytes.NewReader(data[:len(data)-2]))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(p); err != nil || len(b) != 0 {
		t.Errorf("playing a truncated capture = %q, %v", b, err)
	}
	if _, err := NewReader(bytes.NewReader([]byte("not a capture"))); !errors.Is(err, ErrFormat) {
		t.Errorf("NewReader = %v, want ErrFormat", err)
	}
}

func TestPacedPlayback(t *testing.T) {
	data := capture(t, 100*time.Millisecond,
		Chunk{Dir: Received, Data: []byte("a")},
		Chunk{Dir: Received, Data: []byte("b")},
		Chunk{Dir: Received, Data: []byte("c")},
	)
	p, err := NewPlayer(bytes.NewReader(data), WithSpeed(2))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	all, err := io.ReadAll(p)
	if err != nil || string(all) != "abc" {
		t.Fatalf("played %q, %v", all, err)
	}
	// 300 ms recorded at double speed.
	if d := time.Since(start); d < 140*time.Millisecond || d > time.Second {
		t.Errorf("playback took %v, want about 150ms", d)
	}

	// A read deadline interrupts the wait without losing the chunk.
	p, err = NewPlayer(bytes.NewReader(capture(t, time.Second, Chunk{Dir: Received, Data: []byte("late")})), WithSpeed(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	if _, err := p.Read(buf); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("Read = %v, want deadline exceeded", err)
	}
	if err := p.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if n, err := p.Read(buf); err != nil || string(buf[:n]) != "late" {
		t.Errorf("Read after deadline = %q, %v", buf[:n], err)
	}

	// Close interrupts a paced read.
	p, err = NewPlayer(bytes.NewReader(capture(t, time.Hour, Chunk{Dir: Received, Data: []byte("x")})), WithSpeed(1))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = p.Close() // Nothing to report from a test player.
	}()
	if _, err := p.Read(buf); !errors.Is(err, net.ErrClosed) {
		t.Errorf("Read after Close = %v, want net.ErrClosed", err)
	}
}

type memConn struct {
	net.Conn
	in  *bytes.Reader
	out bytes.Buffer
}

func (c *memConn) Read(b []byte) (int, error)  { return c.in.Read(b) }
func (c *memConn) Write(b []byte) (int, error) { return c.out.Write(b) }
func (c *memConn) Close() error                { return nil }

func TestWrapConn(t *testing.T) {
	var buf bytes.Buffer
	rec, err := NewRecorder(&buf, Meta{Source: SourceGPSD, Device: "localhost:2947"})
	if err != nil {
		t.Fatal(err)
	}
	mc := &memConn{in: bytes.NewReader([]byte(`{"class":"VERSION"}` + "\n"))}
	c := WrapConn(mc, rec)
	if _, err := c.Write([]byte("?WATCH;\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(c); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	// A read that finishes after Close records nothing.
	size := buf.Len()
	if err := rec.Record(Received, bytes.Repeat([]byte{'x'}, 8192)); !errors.Is(err, ErrClosed) {
		t.Errorf("Record after Close = %v, want ErrClosed", err)
	}
	if buf.Len() != size {
		t.Errorf("Record after Close wrote %d bytes", buf.Len()-size)
	}
	rd, err := NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if rd.Meta().Start.IsZero() {
		t.Error("Start not set")
	}
	w, err := rd.Next()
	if err != nil || w.Dir != Sent || string(w.Data) != "?WATCH;\n" {
		t.Errorf("first chunk = %+v, %v", w, err)
	}
	r, err := rd.Next()
	if err != nil || r.Dir != Received || string(r.Data) != `{"class":"VERSION"}`+"\n" {
		t.Errorf("second chunk = %+v, %v", r, err)
	}
}
