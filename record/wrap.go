package record

import (
	"errors"
	"net"
	"time"

	"samuelks.com/serial"
)

// Port is the part of *serial.Port the sources and baud detection use.
type Port interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Close() error
	Mode() serial.Mode
	SetMode(serial.Mode) error
	ResetInput() error
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

var (
	_ Port     = (*serial.Port)(nil)
	_ Port     = (*RecordingPort)(nil)
	_ net.Conn = (*recordingConn)(nil)
)

// RecordingPort is a serial port that records its traffic.
type RecordingPort struct {
	Port
	rec *Recorder
}

// WrapPort returns p recording every read and write to rec. Closing it closes p and rec; the
// file under rec stays open.
func WrapPort(p Port, rec *Recorder) *RecordingPort {
	return &RecordingPort{Port: p, rec: rec}
}

func (p *RecordingPort) Read(b []byte) (int, error) {
	n, err := p.Port.Read(b)
	if rerr := p.rec.Record(Received, b[:n]); rerr != nil && err == nil && !errors.Is(rerr, ErrClosed) {
		err = rerr
	}
	return n, err
}

func (p *RecordingPort) Write(b []byte) (int, error) {
	n, err := p.Port.Write(b)
	if rerr := p.rec.Record(Sent, b[:n]); rerr != nil && err == nil && !errors.Is(rerr, ErrClosed) {
		err = rerr
	}
	return n, err
}

func (p *RecordingPort) Close() error {
	err := p.Port.Close()
	if ferr := p.rec.Close(); err == nil {
		err = ferr
	}
	return err
}

type recordingConn struct {
	net.Conn
	rec *Recorder
}

// WrapConn returns c recording every read and write to rec, for a gpsd session through
// gpsd.WithDialer. Closing it closes c and rec.
func WrapConn(c net.Conn, rec *Recorder) net.Conn {
	return &recordingConn{Conn: c, rec: rec}
}

func (c *recordingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if rerr := c.rec.Record(Received, b[:n]); rerr != nil && err == nil && !errors.Is(rerr, ErrClosed) {
		err = rerr
	}
	return n, err
}

func (c *recordingConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if rerr := c.rec.Record(Sent, b[:n]); rerr != nil && err == nil && !errors.Is(rerr, ErrClosed) {
		err = rerr
	}
	return n, err
}

func (c *recordingConn) Close() error {
	err := c.Conn.Close()
	if ferr := c.rec.Close(); err == nil {
		err = ferr
	}
	return err
}
