// Package record captures the byte stream of a GPS connection to a file and plays it back, so a
// session with real hardware becomes a fixture for tests and offline use.
//
// A capture holds what the device or server sent and what was sent to it, each chunk with the
// time since the previous one. Playback returns the received bytes through a connection that
// works with every source in this module: a serial-port stand-in for nmea.New and ublox.New, and a
// net.Conn for gpsd (see gpsd.WithDialer). Writes during playback are discarded.
//
// The file is the line "GPSREC1", a uvarint-prefixed JSON Meta, and then records of a direction
// byte ('R' received, 'W' sent), the uvarint nanoseconds since the previous record, the uvarint
// length, and the bytes.
package record

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const magic = "GPSREC1\n"

// maxRecord bounds one record's length when reading a capture.
const maxRecord = 1 << 20

// Source kinds for Meta.Source.
const (
	SourceSerial = "serial"
	SourceGPSD   = "gpsd"
)

// Meta describes a capture.
type Meta struct {
	Source string    `json:"source"`           // SourceSerial or SourceGPSD
	Device string    `json:"device,omitempty"` // serial path or gpsd address
	Baud   int       `json:"baud,omitempty"`
	Start  time.Time `json:"start"`
	Note   string    `json:"note,omitempty"`
}

// Direction is which way a recorded chunk went.
type Direction byte

const (
	Received Direction = 'R' // from the device or server
	Sent     Direction = 'W' // to the device or server
)

// ErrClosed is returned by Record after Close.
var ErrClosed = errors.New("record: recorder closed")

// Recorder writes a capture. It is safe for concurrent use; chunks are written in the order
// Record is called.
type Recorder struct {
	mu   sync.Mutex
	w    *bufio.Writer
	last time.Time
	err  error // sticky: a write error or ErrClosed
	now  func() time.Time
}

// NewRecorder writes the capture header to w and returns a Recorder for the chunks. Meta.Start
// is set to the current time if zero, and stored in UTC so a capture does not carry the local
// time zone. Call Close when done.
func NewRecorder(w io.Writer, meta Meta) (*Recorder, error) {
	r := &Recorder{w: bufio.NewWriter(w), now: time.Now}
	if meta.Start.IsZero() {
		meta.Start = r.now()
	}
	r.last = meta.Start
	meta.Start = meta.Start.UTC()
	b, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	head := binary.AppendUvarint([]byte(magic), uint64(len(b)))
	if _, err := r.w.Write(append(head, b...)); err != nil {
		return nil, err
	}
	return r, r.w.Flush()
}

// Record appends a chunk. A write error is returned now and by every later call; after Close,
// Record returns ErrClosed and writes nothing, so a read finishing after its connection closed
// cannot leave a partial chunk in the capture.
func (r *Recorder) Record(dir Direction, p []byte) error {
	if len(p) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	now := r.now()
	delta := max(now.Sub(r.last), 0)
	r.last = now
	return r.write(dir, delta, p)
}

// WriteChunk appends a chunk with its recorded delay instead of the time since the last one, for
// programs that rewrite captures.
func (r *Recorder) WriteChunk(c Chunk) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.last = r.last.Add(c.Delay)
	return r.write(c.Dir, max(c.Delay, 0), c.Data)
}

func (r *Recorder) write(dir Direction, delta time.Duration, p []byte) error {
	hdr := make([]byte, 1, 1+2*binary.MaxVarintLen64)
	hdr[0] = byte(dir)
	hdr = binary.AppendUvarint(hdr, uint64(delta))
	hdr = binary.AppendUvarint(hdr, uint64(len(p)))
	if _, err := r.w.Write(hdr); err != nil {
		r.err = err
		return err
	}
	if _, err := r.w.Write(p); err != nil {
		r.err = err
	}
	return r.err
}

// Flush writes buffered chunks to the underlying writer.
func (r *Recorder) Flush() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.err = r.w.Flush()
	return r.err
}

// Close flushes the capture and stops recording. It does not close the underlying writer.
func (r *Recorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		if errors.Is(r.err, ErrClosed) {
			return nil
		}
		return r.err
	}
	err := r.w.Flush()
	r.err = ErrClosed
	return err
}

// Chunk is one recorded read or write.
type Chunk struct {
	Dir   Direction
	Delay time.Duration // since the previous chunk
	Data  []byte
}

// Reader reads a capture chunk by chunk.
type Reader struct {
	r    *bufio.Reader
	meta Meta
}

// ErrFormat is returned for data that is not a capture.
var ErrFormat = errors.New("record: not a capture")

// NewReader reads the capture header from r.
func NewReader(r io.Reader) (*Reader, error) {
	br := bufio.NewReader(r)
	head := make([]byte, len(magic))
	if _, err := io.ReadFull(br, head); err != nil || string(head) != magic {
		return nil, ErrFormat
	}
	n, err := binary.ReadUvarint(br)
	if err != nil || n > maxRecord {
		return nil, ErrFormat
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(br, b); err != nil {
		return nil, ErrFormat
	}
	var meta Meta
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}
	return &Reader{r: br, meta: meta}, nil
}

// Meta returns the capture's description.
func (r *Reader) Meta() Meta { return r.meta }

// Next returns the next chunk, or io.EOF at the end of the capture. A capture cut short, as one
// whose recording program was killed is, ends with io.ErrUnexpectedEOF.
func (r *Reader) Next() (Chunk, error) {
	dir, err := r.r.ReadByte()
	if err != nil {
		return Chunk{}, err // io.EOF at a record boundary
	}
	if dir != byte(Received) && dir != byte(Sent) {
		return Chunk{}, fmt.Errorf("%w: bad direction %q", ErrFormat, dir)
	}
	delay, err := binary.ReadUvarint(r.r)
	if err != nil {
		return Chunk{}, unexpected(err)
	}
	n, err := binary.ReadUvarint(r.r)
	if err != nil {
		return Chunk{}, unexpected(err)
	}
	if n > maxRecord {
		return Chunk{}, fmt.Errorf("%w: %d-byte record", ErrFormat, n)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r.r, data); err != nil {
		return Chunk{}, unexpected(err)
	}
	return Chunk{Dir: Direction(dir), Delay: time.Duration(delay), Data: data}, nil
}

func unexpected(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}
