package stream

import (
	"errors"
	"io"
)

const (
	// DefaultMaxUBXPayload bounds UBX frames. Larger lengths are treated as a false sync so a
	// corrupt header does not stall the stream waiting for data. It covers navigation and
	// monitoring messages on receivers with many channels.
	DefaultMaxUBXPayload = 8 * 1024
	// MaxNMEALength bounds an NMEA sentence including its terminator. The standard limit is 82,
	// but proprietary sentences such as PUBX,03 are longer.
	MaxNMEALength = 1024

	readChunk = 4096
)

// Stats are counters for a Reader.
type Stats struct {
	NMEA           uint64 // NMEA frames returned
	UBX            uint64 // UBX frames returned
	RTCM3          uint64 // RTCM3 frames returned
	Garbage        uint64 // bytes discarded while looking for a frame
	ChecksumErrors uint64 // complete frames discarded for a bad checksum
}

// ReaderOption configures a Reader.
type ReaderOption func(*Reader)

// WithMaxUBXPayload sets the largest UBX payload accepted. The default is DefaultMaxUBXPayload.
func WithMaxUBXPayload(n int) ReaderOption {
	return func(r *Reader) { r.maxUBX = min(max(n, 0), MaxUBXPayload) }
}

// Reader splits a byte stream into frames. Bytes that are not part of a valid frame are skipped
// one at a time, so a false sync or corrupt frame never hides the frame that follows it.
type Reader struct {
	r      io.Reader
	maxUBX int
	buf    []byte
	start  int
	end    int
	eof    bool
	stats  Stats
}

// NewReader returns a Reader that reads from r.
func NewReader(r io.Reader, opts ...ReaderOption) *Reader {
	rd := &Reader{r: r, maxUBX: DefaultMaxUBXPayload}
	for _, opt := range opts {
		opt(rd)
	}
	rd.buf = make([]byte, max(rd.maxUBX+ubxOverhead, MaxNMEALength)+readChunk)
	return rd
}

// Stats returns the reader's counters.
func (r *Reader) Stats() Stats {
	return r.stats
}

type scanResult int

const (
	scanInvalid scanResult = iota
	scanNeedMore
	scanFrame
)

// Next returns the next frame. A read error is returned once buffered data holds no complete
// frame; errors other than io.EOF are not sticky, so after a timeout Next can be called again.
// At io.EOF any incomplete frame is discarded as garbage.
func (r *Reader) Next() (Frame, error) {
	for {
	scan:
		for r.start < r.end {
			b := r.buf[r.start:r.end]
			if !isSync(b[0]) {
				n := 1
				for n < len(b) && !isSync(b[n]) {
					n++
				}
				r.start += n
				r.stats.Garbage += uint64(n)
				continue
			}
			n, proto, res := r.scan(b)
			if res == scanNeedMore && r.eof {
				res = scanInvalid
			}
			switch res {
			case scanFrame:
				f := Frame{Protocol: proto, Data: b[:n:n]}
				r.start += n
				r.count(proto)
				return f, nil
			case scanInvalid:
				r.start++
				r.stats.Garbage++
			case scanNeedMore:
				break scan
			}
		}
		if r.eof {
			return Frame{}, io.EOF
		}
		if err := r.fill(); err != nil {
			if errors.Is(err, io.EOF) {
				r.eof = true
				continue
			}
			return Frame{}, err
		}
	}
}

func (r *Reader) count(p Protocol) {
	switch p {
	case NMEA:
		r.stats.NMEA++
	case UBX:
		r.stats.UBX++
	case RTCM3:
		r.stats.RTCM3++
	}
}

// fill reads more data, compacting the buffer first if needed.
func (r *Reader) fill() error {
	if r.start == r.end {
		r.start, r.end = 0, 0
	} else if len(r.buf)-r.end < readChunk {
		r.end = copy(r.buf, r.buf[r.start:r.end])
		r.start = 0
	}
	n, err := r.r.Read(r.buf[r.end:])
	r.end += n
	if n > 0 && errors.Is(err, io.EOF) {
		// Process the data first; the next read reports EOF again.
		return nil
	}
	if n == 0 && err == nil {
		return io.ErrNoProgress
	}
	return err
}

func isSync(c byte) bool {
	return c == '$' || c == '!' || c == ubxSync1 || c == rtcmSync
}

func (r *Reader) scan(b []byte) (int, Protocol, scanResult) {
	switch b[0] {
	case '$', '!':
		n, res := r.scanNMEA(b)
		return n, NMEA, res
	case ubxSync1:
		n, res := r.scanUBX(b)
		return n, UBX, res
	case rtcmSync:
		n, res := r.scanRTCM3(b)
		return n, RTCM3, res
	}
	return 0, 0, scanInvalid
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'A' <= c && c <= 'F' || 'a' <= c && c <= 'f'
}

func unhex(c byte) byte {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	}
	return c - '0'
}

// scanNMEA accepts printable ASCII from the start character to "*hh" followed by CR LF or LF.
func (r *Reader) scanNMEA(b []byte) (int, scanResult) {
	for i := 1; i < len(b); i++ {
		if i >= MaxNMEALength {
			return 0, scanInvalid
		}
		c := b[i]
		if c == '\n' {
			end := i
			if b[end-1] == '\r' {
				end--
			}
			// Need at least one body character, '*', and two hex digits.
			if end < 5 || b[end-3] != '*' || !isHex(b[end-2]) || !isHex(b[end-1]) {
				return 0, scanInvalid
			}
			want := unhex(b[end-2])<<4 | unhex(b[end-1])
			if nmeaChecksum(b[1:end-3]) != want {
				r.stats.ChecksumErrors++
				return 0, scanInvalid
			}
			return i + 1, scanFrame
		}
		if c == '\r' {
			if i+1 < len(b) && b[i+1] != '\n' {
				return 0, scanInvalid
			}
			continue
		}
		// A '$' means this sentence was cut short and another started.
		if c < 0x20 || c > 0x7E || c == '$' {
			return 0, scanInvalid
		}
	}
	return 0, scanNeedMore
}

func (r *Reader) scanUBX(b []byte) (int, scanResult) {
	if len(b) < 2 {
		return 0, scanNeedMore
	}
	if b[1] != ubxSync2 {
		return 0, scanInvalid
	}
	if len(b) < ubxHeaderLen {
		return 0, scanNeedMore
	}
	size := int(b[4]) | int(b[5])<<8
	if size > r.maxUBX {
		return 0, scanInvalid
	}
	n := ubxOverhead + size
	if len(b) < n {
		return 0, scanNeedMore
	}
	ca, cb := ubxChecksum(b[2 : n-2])
	if ca != b[n-2] || cb != b[n-1] {
		r.stats.ChecksumErrors++
		return 0, scanInvalid
	}
	return n, scanFrame
}

func (r *Reader) scanRTCM3(b []byte) (int, scanResult) {
	if len(b) < rtcmHeaderLen {
		return 0, scanNeedMore
	}
	if b[1]&0xFC != 0 {
		return 0, scanInvalid
	}
	size := int(b[1]&0x03)<<8 | int(b[2])
	n := rtcmOverhead + size
	if len(b) < n {
		return 0, scanNeedMore
	}
	crc := crc24q(b[:n-3])
	if byte(crc>>16) != b[n-3] || byte(crc>>8) != b[n-2] || byte(crc) != b[n-1] {
		r.stats.ChecksumErrors++
		return 0, scanInvalid
	}
	return n, scanFrame
}
