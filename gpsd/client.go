package gpsd

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
)

const DefaultAddr = "localhost:2947"

// maxLineSize bounds a single JSON report. gpsd's default limit is 10240 bytes but it is a
// compile-time setting, so allow headroom.
const maxLineSize = 64 * 1024

type Client struct {
	conn net.Conn
	sc   *bufio.Scanner
	ch   chan any

	mu      sync.Mutex
	tpv     *TPV
	sky     *Sky
	err     error
	closing bool
}

func Dial(addr string) (*Client, error) {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), maxLineSize)
	c := &Client{
		conn: conn,
		sc:   sc,
		ch:   make(chan any, 8),
	}
	if _, err := conn.Write([]byte("?WATCH={\"enable\":true,\"json\":true};\n")); err != nil {
		_ = conn.Close() // The write error is more useful to the caller.
		return nil, err
	}
	go c.readLoop()
	return c, nil
}

// Close closes the connection. The channel returned by Chan is closed once the read loop exits.
func (c *Client) Close() error {
	c.mu.Lock()
	c.closing = true
	c.mu.Unlock()
	return c.conn.Close()
}

// Chan returns decoded reports. When the buffer is full the oldest report is dropped. The channel
// is closed when reading stops, after which Err reports why.
func (c *Client) Chan() <-chan any {
	return c.ch
}

// Err returns the error that stopped reading, or nil if reading is ongoing or was stopped by Close.
// A connection closed by gpsd is reported as io.EOF.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Client) TPV() *TPV {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tpv
}

func (c *Client) Sky() *Sky {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sky
}

// send delivers msg, dropping the oldest buffered report if the channel is full. It never blocks.
func (c *Client) send(msg any) {
	for {
		select {
		case c.ch <- msg:
			return
		default:
		}
		select {
		case <-c.ch:
		default:
		}
	}
}

func (c *Client) stop() {
	err := c.sc.Err()
	if err == nil {
		err = io.EOF
	}
	c.mu.Lock()
	if !c.closing {
		c.err = err
	}
	c.mu.Unlock()
	if err := c.conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Debug("Failed to close gpsd connection", slog.Any("error", err))
	}
	close(c.ch)
}

func decode[T any](line []byte, class string) (*T, bool) {
	m := new(T)
	if err := json.Unmarshal(line, m); err != nil {
		slog.Debug("Failed to unmarshal gpsd report", slog.String("class", class), slog.String("line", string(line)), slog.Any("error", err))
		return nil, false
	}
	return m, true
}

func (c *Client) readLoop() {
	defer c.stop()
	for c.sc.Scan() {
		line := c.sc.Bytes()
		var base struct {
			Class string `json:"class"`
		}
		if err := json.Unmarshal(line, &base); err != nil {
			slog.Debug("Failed to unmarshal message", slog.String("line", string(line)), slog.Any("error", err))
			continue
		}
		var msg any
		var ok bool
		switch base.Class {
		case "TPV":
			var m *TPV
			if m, ok = decode[TPV](line, base.Class); ok {
				c.mu.Lock()
				c.tpv = m
				c.mu.Unlock()
				msg = m
			}
		case "SKY":
			var m *Sky
			if m, ok = decode[Sky](line, base.Class); ok {
				c.mu.Lock()
				c.sky = m
				c.mu.Unlock()
				msg = m
			}
		case "VERSION":
			msg, ok = decode[Version](line, base.Class)
		case "DEVICES":
			msg, ok = decode[Devices](line, base.Class)
		case "DEVICE":
			msg, ok = decode[Device](line, base.Class)
		case "WATCH":
			msg, ok = decode[Watch](line, base.Class)
		case "ERROR":
			msg, ok = decode[GPSDError](line, base.Class)
		case "GST":
			msg, ok = decode[GST](line, base.Class)
		case "ATT":
			msg, ok = decode[Att](line, base.Class)
		case "IMU":
			msg, ok = decode[IMU](line, base.Class)
		case "TOFF":
			msg, ok = decode[Toff](line, base.Class)
		case "PPS":
			msg, ok = decode[PPS](line, base.Class)
		case "OSC":
			msg, ok = decode[Osc](line, base.Class)
		case "POLL":
			msg, ok = decode[Poll](line, base.Class)
		default:
			slog.Debug("Unknown class", slog.String("class", base.Class))
		}
		if ok {
			c.send(msg)
		}
	}
}
