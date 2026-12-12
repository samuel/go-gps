package stream

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// FuzzReader checks that every byte is either part of a returned frame or counted as garbage,
// and that returned frames are valid.
func FuzzReader(f *testing.F) {
	f.Add(AppendNMEA(nil, "GPGLL,,,,,,V,N"))
	ubx, _ := AppendUBX(nil, 1, 7, []byte{1, 2, 3})
	f.Add(ubx)
	rtcm, _ := AppendRTCM3(nil, []byte{0x3E, 0xD0})
	f.Add(rtcm)
	f.Add([]byte{0xB5, 0x62, 0xB5, 0x62, '$', '$', 0xD3, 0x00, 0x00, '\r', '\n'})
	f.Fuzz(func(t *testing.T, data []byte) {
		r := NewReader(bytes.NewReader(data), WithMaxUBXPayload(64))
		var total int
		for {
			fr, err := r.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			total += len(fr.Data)
			// A frame must scan as exactly itself.
			n, proto, res := NewReader(nil, WithMaxUBXPayload(64)).scan(fr.Data)
			if res != scanFrame || n != len(fr.Data) || proto != fr.Protocol {
				t.Fatalf("returned frame does not rescan: %s % X", fr.Protocol, fr.Data)
			}
		}
		if total+int(r.Stats().Garbage) != len(data) {
			t.Fatalf("frames %d + garbage %d != input %d", total, r.Stats().Garbage, len(data))
		}
	})
}

// FuzzRoundTrip checks that encoded frames separated by non-sync garbage are all recovered.
func FuzzRoundTrip(f *testing.F) {
	f.Add("GPGLL,,,,,,V,N", []byte{1, 2, 3}, []byte{0x3E, 0xD0}, []byte("noise"))
	f.Fuzz(func(t *testing.T, body string, ubxPayload, rtcmPayload, garbage []byte) {
		body = "X" + string(bytes.Map(func(r rune) rune {
			if r < 0x20 || r > 0x7E || r == '$' {
				return -1
			}
			return r
		}, []byte(body)))
		if len(body)+6 > MaxNMEALength || len(ubxPayload) > DefaultMaxUBXPayload || len(rtcmPayload) > MaxRTCM3Payload {
			t.Skip()
		}
		garbage = bytes.Map(func(r rune) rune {
			if r < 0x80 && isSync(byte(r)) {
				return -1
			}
			return r
		}, garbage)
		garbage = bytes.ReplaceAll(bytes.ReplaceAll(garbage, []byte{0xB5}, nil), []byte{0xD3}, nil)

		nmea := AppendNMEA(nil, body)
		ubx, err := AppendUBX(nil, 0x01, 0x07, ubxPayload)
		if err != nil {
			t.Fatal(err)
		}
		rtcm, err := AppendRTCM3(nil, rtcmPayload)
		if err != nil {
			t.Fatal(err)
		}
		var in []byte
		for _, b := range [][]byte{garbage, nmea, garbage, ubx, garbage, rtcm, garbage} {
			in = append(in, b...)
		}
		frames := readAll(t, NewReader(bytes.NewReader(in)))
		want := [][]byte{nmea, ubx, rtcm}
		if len(frames) != len(want) {
			t.Fatalf("got %d frames, want 3", len(frames))
		}
		for i := range want {
			if !bytes.Equal(frames[i].Data, want[i]) {
				t.Fatalf("frame %d = % X, want % X", i, frames[i].Data, want[i])
			}
		}
	})
}
