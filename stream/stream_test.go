package stream

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	gonmea "github.com/adrianmo/go-nmea"
)

func mustUBX(t testing.TB, class, id byte, payload []byte) []byte {
	t.Helper()
	b, err := AppendUBX(nil, class, id, payload)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustRTCM3(t testing.TB, payload []byte) []byte {
	t.Helper()
	b, err := AppendRTCM3(nil, payload)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readAll(t testing.TB, r *Reader) []Frame {
	t.Helper()
	var frames []Frame
	for {
		f, err := r.Next()
		if errors.Is(err, io.EOF) {
			return frames
		}
		if err != nil {
			t.Fatalf("Next: %v", err)
		}
		frames = append(frames, f.Clone())
	}
}

func TestChecksums(t *testing.T) {
	// UBX-MON-VER poll from the u-blox protocol specification.
	if got, want := mustUBX(t, 0x0A, 0x04, nil), []byte{0xB5, 0x62, 0x0A, 0x04, 0x00, 0x00, 0x0E, 0x34}; !bytes.Equal(got, want) {
		t.Errorf("MON-VER poll = % X, want % X", got, want)
	}
	// CRC-24Q check value.
	if got := crc24q([]byte("123456789")); got != 0xCDE703 {
		t.Errorf("crc24q = %06X, want CDE703", got)
	}
	body := "PUBX,00"
	if got, want := string(AppendNMEA(nil, body)), "$"+body+"*"+gonmea.Checksum(body)+"\r\n"; got != want {
		t.Errorf("AppendNMEA = %q, want %q", got, want)
	}
}

func TestMixedStream(t *testing.T) {
	nmea := AppendNMEA(nil, "GPGLL,3012.3456,N,14023.4567,W,043256.00,A,A")
	ubx := mustUBX(t, 0x01, 0x07, bytes.Repeat([]byte{0xB5}, 92))
	rtcm := mustRTCM3(t, []byte{0x3E, 0xD0, 0x01, 0x02})
	var in []byte
	in = append(in, "boot banner\r\n"...)
	in = append(in, nmea...)
	in = append(in, ubx...)
	in = append(in, 0x00, 0xFF)
	in = append(in, rtcm...)
	in = append(in, nmea...)

	for name, rd := range map[string]io.Reader{
		"whole":      bytes.NewReader(in),
		"onebyte":    iotest.OneByteReader(bytes.NewReader(in)),
		"dataerr":    iotest.DataErrReader(bytes.NewReader(in)),
		"halfreader": iotest.HalfReader(bytes.NewReader(in)),
	} {
		t.Run(name, func(t *testing.T) {
			r := NewReader(rd)
			frames := readAll(t, r)
			want := []Frame{{NMEA, nmea}, {UBX, ubx}, {RTCM3, rtcm}, {NMEA, nmea}}
			if len(frames) != len(want) {
				t.Fatalf("got %d frames, want %d", len(frames), len(want))
			}
			for i := range want {
				if frames[i].Protocol != want[i].Protocol || !bytes.Equal(frames[i].Data, want[i].Data) {
					t.Errorf("frame %d = %s % X", i, frames[i].Protocol, frames[i].Data)
				}
			}
			st := r.Stats()
			if st.NMEA != 2 || st.UBX != 1 || st.RTCM3 != 1 || st.Garbage != uint64(len("boot banner\r\n")+2) || st.ChecksumErrors != 0 {
				t.Errorf("Stats = %+v", st)
			}
		})
	}
}

func TestFrameAccessors(t *testing.T) {
	f := Frame{UBX, mustUBX(t, 0x05, 0x01, []byte{0x06, 0x09})}
	if c, id, p := f.UBX(); c != 0x05 || id != 0x01 || !bytes.Equal(p, []byte{0x06, 0x09}) {
		t.Errorf("UBX = %X %X % X", c, id, p)
	}
	// Message 1005: the first 12 bits are 0x3ED.
	f = Frame{RTCM3, mustRTCM3(t, []byte{0x3E, 0xD0, 0x00})}
	if typ, p := f.RTCM3(); typ != 1005 || len(p) != 3 {
		t.Errorf("RTCM3 = %d % X", typ, p)
	}
	f = Frame{NMEA, AppendNMEA(nil, "GPTXT,01")}
	if s := f.Sentence(); !strings.HasPrefix(s, "$GPTXT,01*") || strings.ContainsAny(s, "\r\n") {
		t.Errorf("Sentence = %q", s)
	}
}

func TestCorruptFramesRecovered(t *testing.T) {
	good := AppendNMEA(nil, "GPGLL,,,,,,V,N")
	badNMEA := bytes.Clone(good)
	badNMEA[3] = 'X'
	badUBX := mustUBX(t, 0x01, 0x07, []byte{1, 2, 3})
	badUBX[len(badUBX)-1]++
	badRTCM := mustRTCM3(t, []byte{1, 2, 3})
	badRTCM[4]++

	var in []byte
	for _, b := range [][]byte{badNMEA, good, badUBX, good, badRTCM, good} {
		in = append(in, b...)
	}
	r := NewReader(bytes.NewReader(in))
	frames := readAll(t, r)
	if len(frames) != 3 {
		t.Fatalf("got %d frames, want 3", len(frames))
	}
	if st := r.Stats(); st.ChecksumErrors != 3 {
		t.Errorf("ChecksumErrors = %d, want 3", st.ChecksumErrors)
	}
}

func TestFalseSyncDoesNotStall(t *testing.T) {
	good := AppendNMEA(nil, "GPGLL,,,,,,V,N")
	// A UBX header claiming more than the limit, and an RTCM3 header claiming a length that ends
	// inside the sentence. Neither may hide the sentence or wait for more input.
	for _, prefix := range [][]byte{{0xB5, 0x62, 0x01, 0x07, 0x60, 0xEA}, {0xD3, 0x00, 0x0A}} {
		pr, pw := io.Pipe()
		go func() {
			_, _ = pw.Write(append(bytes.Clone(prefix), good...)) // Fails once the test closes the pipe.
		}()
		f, err := NewReader(pr).Next()
		if err != nil || !bytes.Equal(f.Data, good) {
			t.Errorf("prefix % X: Next = %q, %v", prefix, f.Data, err)
		}
		_ = pr.Close() // Pipe close never fails.
	}
}

func TestTruncatedAtEOF(t *testing.T) {
	good := AppendNMEA(nil, "GPGLL,,,,,,V,N")
	in := append(bytes.Clone(good), good[:10]...)
	r := NewReader(bytes.NewReader(in))
	if frames := readAll(t, r); len(frames) != 1 {
		t.Fatalf("got %d frames", len(frames))
	}
	if g := r.Stats().Garbage; g != 10 {
		t.Errorf("Garbage = %d, want 10", g)
	}
}

type timeoutOnce struct {
	r     io.Reader
	fired bool
}

func (t *timeoutOnce) Read(p []byte) (int, error) {
	if !t.fired {
		t.fired = true
		return 0, os.ErrDeadlineExceeded
	}
	return t.r.Read(p)
}

func TestErrorsNotSticky(t *testing.T) {
	good := AppendNMEA(nil, "GPGLL,,,,,,V,N")
	r := NewReader(&timeoutOnce{r: bytes.NewReader(good)})
	if _, err := r.Next(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("first Next err = %v", err)
	}
	if f, err := r.Next(); err != nil || !bytes.Equal(f.Data, good) {
		t.Fatalf("second Next = %q, %v", f.Data, err)
	}
}

func TestPayloadLimits(t *testing.T) {
	if _, err := AppendRTCM3(nil, make([]byte, MaxRTCM3Payload+1)); err == nil {
		t.Error("AppendRTCM3 accepted an oversized payload")
	}
	if _, err := AppendUBX(nil, 1, 2, make([]byte, MaxUBXPayload+1)); err == nil {
		t.Error("AppendUBX accepted an oversized payload")
	}
	big := mustUBX(t, 0x02, 0x15, make([]byte, 20000))
	if frames := readAll(t, NewReader(bytes.NewReader(big))); len(frames) != 0 {
		t.Error("default reader accepted a payload over its limit")
	}
	if frames := readAll(t, NewReader(bytes.NewReader(big), WithMaxUBXPayload(MaxUBXPayload))); len(frames) != 1 {
		t.Error("reader with a raised limit rejected the frame")
	}
}

// slowWriter writes one byte per call so interleaving would show.
type slowWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *slowWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	w.buf.WriteByte(p[0])
	return 1, nil
}

func TestWriterSerializes(t *testing.T) {
	sw := &slowWriter{}
	w := NewWriter(sw)
	frames := [][]byte{AppendNMEA(nil, "PUBX,00"), mustUBX(t, 0x0A, 0x04, nil), AppendNMEA(nil, "PMTK605")}
	var wg sync.WaitGroup
	for range 20 {
		for _, f := range frames {
			wg.Go(func() {
				if err := w.Write(t.Context(), f); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	got := readAll(t, NewReader(bytes.NewReader(sw.buf.Bytes())))
	if len(got) != 60 {
		t.Fatalf("got %d intact frames, want 60", len(got))
	}
}

func TestWriterContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := NewWriter(io.Discard).Write(ctx, []byte("x")); !errors.Is(err, context.Canceled) {
		t.Errorf("Write err = %v", err)
	}
}
