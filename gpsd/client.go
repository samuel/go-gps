// Package gpsd is a client for the gpsd JSON protocol.
package gpsd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
	"samuelks.com/gps/internal/queue"
	"samuelks.com/gps/nmea"
)

const DefaultAddr = "localhost:2947"

const (
	// maxLineSize bounds a single JSON report. gpsd's default limit is 10240 bytes but it is a
	// compile-time setting, so allow headroom.
	maxLineSize      = 64 * 1024
	defaultBuffer    = 16
	reconnectTimeout = 10 * time.Second
)

// Option configures a Client.
type Option func(*options)

type options struct {
	logger     *slog.Logger
	buffer     int
	rawEvents  bool
	watch      watchRequest
	reconnect  bool
	minDelay   time.Duration
	maxDelay   time.Duration
	dial       func(ctx context.Context, network, addr string) (net.Conn, error)
	nmeaParser gonmea.SentenceParser
}

type watchRequest struct {
	Enable bool   `json:"enable"`
	JSON   bool   `json:"json"`
	NMEA   bool   `json:"nmea,omitempty"`
	Raw    int    `json:"raw,omitempty"`
	PPS    bool   `json:"pps,omitempty"`
	Device string `json:"device,omitempty"`
}

// WithLogger sets the logger. The default is slog.Default().
func WithLogger(l *slog.Logger) Option {
	return func(o *options) { o.logger = l }
}

// WithBuffer sets how many events are buffered before the oldest is dropped. The default is 16.
func WithBuffer(n int) Option {
	return func(o *options) { o.buffer = max(n, 1) }
}

// WithRawEvents also delivers TPV and SKY reports as gps.RawEvent. Other reports are always
// delivered as gps.RawEvent.
func WithRawEvents() Option {
	return func(o *options) { o.rawEvents = true }
}

// WithDevice watches only the device at path.
func WithDevice(path string) Option {
	return func(o *options) { o.watch.Device = path }
}

// WithNMEA asks gpsd to also send the devices' NMEA sentences. They are delivered as gps.RawEvent
// holding a go-nmea Sentence.
func WithNMEA() Option {
	return func(o *options) { o.watch.NMEA = true }
}

// WithRawData asks gpsd for raw device data: 1 for hex dumps of binary data, 2 for the data as
// received. Lines that are not JSON or NMEA are delivered as gps.RawEvent holding a RawLine.
func WithRawData(level int) Option {
	return func(o *options) { o.watch.Raw = level }
}

// WithPPS asks gpsd for PPS and TOFF reports.
func WithPPS() Option {
	return func(o *options) { o.watch.PPS = true }
}

// WithDialer replaces the TCP dialer, for example to record a session with record.WrapConn or
// play one back from a record.Player.
func WithDialer(dial func(ctx context.Context, network, addr string) (net.Conn, error)) Option {
	return func(o *options) { o.dial = dial }
}

// WithReconnect redials when the connection is lost, waiting minDelay after the first failure and
// doubling up to maxDelay. Without it, Next returns the read error once the connection is lost.
func WithReconnect(minDelay, maxDelay time.Duration) Option {
	return func(o *options) {
		o.reconnect = true
		o.minDelay = minDelay
		o.maxDelay = max(minDelay, maxDelay)
	}
}

// RawLine is a line from gpsd that is neither JSON nor NMEA, such as raw device data. Only
// delivered with WithRawData.
type RawLine string

// Stats are counters for a Client.
type Stats struct {
	Reports      uint64 // JSON reports decoded
	DecodeErrors uint64 // lines that failed to decode
	Dropped      uint64 // events dropped because the reader fell behind
	Reconnects   uint64 // successful reconnections
}

// Client is a connection to gpsd. It implements gps.Source.
type Client struct {
	addr   string
	opts   options
	log    *slog.Logger
	q      *queue.Queue[gps.Event]
	ctx    context.Context // canceled by Close
	cancel context.CancelFunc
	done   chan struct{} // closed when the read loop exits
	wmu    sync.Mutex    // serializes writes to the connection

	mu      sync.Mutex
	conn    net.Conn
	closing bool
	fix     gps.Fix
	hasFix  bool
	sky     *Sky
	view    gps.SkyView
	hasSky  bool
	version *Version
	waiters map[string][]chan any
	doneErr error // why the read loop exited
	stats   Stats
}

var _ gps.Source = (*Client)(nil)

// Dial connects to gpsd at addr, reads its VERSION banner, and starts watching. ctx bounds the
// connection handshake only.
func Dial(ctx context.Context, addr string, opts ...Option) (*Client, error) {
	var d net.Dialer
	o := options{logger: slog.Default(), buffer: defaultBuffer, dial: d.DialContext, nmeaParser: nmea.NewParser()}
	for _, opt := range opts {
		opt(&o)
	}
	o.watch.Enable = true
	o.watch.JSON = true
	c := &Client{
		addr:    addr,
		opts:    o,
		log:     o.logger,
		q:       queue.New[gps.Event](o.buffer),
		done:    make(chan struct{}),
		waiters: make(map[string][]chan any),
	}
	conn, sc, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.conn = conn
	go c.run(conn, sc)
	return c, nil
}

// connect dials gpsd, reads the VERSION banner, and sends the WATCH command.
func (c *Client) connect(ctx context.Context) (net.Conn, *bufio.Scanner, error) {
	conn, err := c.opts.dial(ctx, "tcp", c.addr)
	if err != nil {
		return nil, nil, err
	}
	// Unblock the handshake if ctx ends.
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Unix(1, 0)) // An error here means the conn is already closed.
	})
	sc, err := c.handshake(conn)
	if !stop() || err != nil {
		_ = conn.Close() // The handshake error is more useful.
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("gpsd handshake: %w", ctx.Err())
		}
		return nil, nil, err
	}
	return conn, sc, nil
}

func (c *Client) handshake(conn net.Conn) (*bufio.Scanner, error) {
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), maxLineSize)
	if !sc.Scan() {
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("gpsd handshake: %w", err)
		}
		return nil, fmt.Errorf("gpsd handshake: %w", io.ErrUnexpectedEOF)
	}
	var v Version
	if err := json.Unmarshal(sc.Bytes(), &v); err != nil || v.Class != "VERSION" {
		return nil, fmt.Errorf("gpsd handshake: expected VERSION, got %q", sc.Bytes())
	}
	c.mu.Lock()
	c.version = &v
	c.mu.Unlock()
	c.q.Push(gps.RawEvent{Message: &v})

	watch, err := json.Marshal(c.opts.watch)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write([]byte("?WATCH=" + string(watch) + ";\n")); err != nil {
		return nil, fmt.Errorf("gpsd handshake: %w", err)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return sc, nil
}

// Next returns the next event. See gps.Source.
func (c *Client) Next(ctx context.Context) (gps.Event, error) {
	return c.q.Next(ctx)
}

// Fix returns the latest fix with a position.
func (c *Client) Fix() (gps.Fix, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fix, c.hasFix
}

// Sky returns the latest satellite view.
func (c *Client) Sky() (gps.SkyView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.view, c.hasSky
}

// Version returns gpsd's VERSION banner from the most recent connection.
func (c *Client) Version() *Version {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version
}

// Stats returns the client's counters.
func (c *Client) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stats
	s.Dropped = c.q.Dropped()
	return s
}

// Close closes the connection. Buffered events are discarded and Next returns gps.ErrClosed.
func (c *Client) Close() error {
	c.q.Close(gps.ErrClosed, true)
	c.cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return nil
	}
	c.closing = true
	if err := c.conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

// Poll asks gpsd for the current fix of every device.
func (c *Client) Poll(ctx context.Context) (*Poll, error) {
	m, err := c.request(ctx, "?POLL;\n", "POLL")
	if err != nil {
		return nil, err
	}
	return m.(*Poll), nil
}

// Devices asks gpsd for the devices it knows about.
func (c *Client) Devices(ctx context.Context) ([]DeviceInfo, error) {
	m, err := c.request(ctx, "?DEVICES;\n", "DEVICES")
	if err != nil {
		return nil, err
	}
	return m.(*Devices).Devices, nil
}

// request sends cmd and waits for the next report of class. An ERROR report fails a
// pending request.
func (c *Client) request(ctx context.Context, cmd, class string) (any, error) {
	ch := make(chan any, 1)
	c.mu.Lock()
	conn := c.conn
	c.waiters[class] = append(c.waiters[class], ch)
	c.mu.Unlock()
	defer c.removeWaiter(class, ch)

	c.wmu.Lock()
	_, err := conn.Write([]byte(cmd))
	c.wmu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if err, ok := m.(error); ok {
			return nil, err
		}
		return m, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return nil, c.doneErr
	}
}

func (c *Client) removeWaiter(class string, ch chan any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waiters[class] = slices.DeleteFunc(c.waiters[class], func(w chan any) bool { return w == ch })
}

// deliver hands m to the oldest waiter for class and reports whether there was one. An ERROR
// report goes to a waiter of any class, since gpsd does not say which command failed.
func (c *Client) deliver(class string, m any) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if class == "ERROR" {
		for k, ws := range c.waiters {
			if len(ws) > 0 {
				class = k
				break
			}
		}
	}
	ws := c.waiters[class]
	if len(ws) == 0 {
		return false
	}
	ws[0] <- m
	c.waiters[class] = ws[1:]
	return true
}

func (c *Client) run(conn net.Conn, sc *bufio.Scanner) {
	doneErr := gps.ErrClosed
	defer func() {
		c.mu.Lock()
		c.doneErr = doneErr
		c.mu.Unlock()
		close(c.done)
	}()
	for {
		err := c.readReports(sc)
		if err := conn.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			c.log.Debug("Failed to close gpsd connection", slog.Any("error", err))
		}
		if c.ctx.Err() != nil {
			return
		}
		if !c.opts.reconnect {
			doneErr = err
			c.q.Close(err, false)
			return
		}
		c.log.Warn("Lost gpsd connection", slog.String("addr", c.addr), slog.Any("error", err))
		conn, sc = c.redial()
		if conn == nil {
			return
		}
	}
}

// redial reconnects with backoff. It returns nil once the client is closed.
func (c *Client) redial() (net.Conn, *bufio.Scanner) {
	delay := c.opts.minDelay
	for {
		select {
		case <-c.ctx.Done():
			return nil, nil
		case <-time.After(delay):
		}
		ctx, cancel := context.WithTimeout(c.ctx, reconnectTimeout)
		conn, sc, err := c.connect(ctx)
		cancel()
		if err == nil {
			c.mu.Lock()
			if c.closing {
				c.mu.Unlock()
				_ = conn.Close() // Closed client; nothing to report.
				return nil, nil
			}
			c.conn = conn
			c.stats.Reconnects++
			c.mu.Unlock()
			c.log.Info("Reconnected to gpsd", slog.String("addr", c.addr))
			return conn, sc
		}
		c.log.Debug("Failed to reconnect to gpsd", slog.String("addr", c.addr), slog.Any("error", err))
		delay = min(delay*2, c.opts.maxDelay)
	}
}

// readReports reads until the connection fails and returns the error, io.EOF for a clean close.
func (c *Client) readReports(sc *bufio.Scanner) error {
	for sc.Scan() {
		c.handleLine(sc.Bytes())
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}

func (c *Client) decodeError(line []byte, err error) {
	c.mu.Lock()
	c.stats.DecodeErrors++
	c.mu.Unlock()
	c.log.Debug("Failed to decode gpsd line", slog.String("line", string(line)), slog.Any("error", err))
}

func decode[T any](line []byte) (*T, error) {
	m := new(T)
	if err := json.Unmarshal(line, m); err != nil {
		return nil, err
	}
	return m, nil
}

func (c *Client) handleLine(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	switch {
	case line[0] == '{':
	case c.opts.watch.NMEA && (line[0] == '$' || line[0] == '!'):
		s, err := c.opts.nmeaParser.Parse(string(line))
		if err != nil {
			c.decodeError(line, err)
			return
		}
		c.q.Push(gps.RawEvent{Message: s})
		return
	case c.opts.watch.Raw > 0:
		c.q.Push(gps.RawEvent{Message: RawLine(line)})
		return
	default:
		c.decodeError(line, errors.New("not a JSON report"))
		return
	}

	var base struct {
		Class string `json:"class"`
	}
	if err := json.Unmarshal(line, &base); err != nil {
		c.decodeError(line, err)
		return
	}
	var msg any
	var err error
	switch base.Class {
	case "TPV":
		var m *TPV
		if m, err = decode[TPV](line); err == nil {
			c.handleTPV(m)
			return
		}
	case "SKY":
		var m *Sky
		if m, err = decode[Sky](line); err == nil {
			c.handleSky(m)
			return
		}
	case "VERSION":
		msg, err = decode[Version](line)
	case "DEVICES":
		msg, err = decode[Devices](line)
	case "DEVICE":
		msg, err = decode[DeviceInfo](line)
	case "WATCH":
		msg, err = decode[Watch](line)
	case "ERROR":
		msg, err = decode[ErrorReport](line)
	case "GST":
		msg, err = decode[GST](line)
	case "ATT":
		msg, err = decode[Att](line)
	case "IMU":
		msg, err = decode[IMU](line)
	case "TOFF":
		var m *Toff
		if m, err = decode[Toff](line); err == nil {
			c.handleTime(m, toffMark(m))
			return
		}
	case "PPS":
		var m *PPS
		if m, err = decode[PPS](line); err == nil {
			c.handleTime(m, ppsMark(m))
			return
		}
	case "OSC":
		msg, err = decode[Osc](line)
	case "POLL":
		msg, err = decode[Poll](line)
	default:
		c.log.Debug("Unknown gpsd class", slog.String("class", base.Class))
		return
	}
	if err != nil {
		c.decodeError(line, err)
		return
	}
	c.mu.Lock()
	c.stats.Reports++
	c.mu.Unlock()
	if c.deliver(base.Class, msg) {
		return
	}
	c.q.Push(gps.RawEvent{Message: msg})
}

func (c *Client) handleTPV(m *TPV) {
	c.mu.Lock()
	c.stats.Reports++
	f := toFix(m, c.sky, time.Now())
	if f.HasPosition() {
		c.fix = f
		c.hasFix = true
	}
	c.mu.Unlock()
	if c.opts.rawEvents {
		c.q.Push(gps.RawEvent{Message: m})
	}
	c.q.Push(gps.FixEvent{Fix: f})
}

func (c *Client) handleTime(m any, mark gps.TimeMark) {
	c.mu.Lock()
	c.stats.Reports++
	c.mu.Unlock()
	if c.opts.rawEvents {
		c.q.Push(gps.RawEvent{Message: m})
	}
	c.q.Push(gps.TimeEvent{Mark: mark})
}

func (c *Client) handleSky(m *Sky) {
	v := toSkyView(m)
	c.mu.Lock()
	c.stats.Reports++
	c.sky = m
	c.view = v
	c.hasSky = true
	c.mu.Unlock()
	if c.opts.rawEvents {
		c.q.Push(gps.RawEvent{Message: m})
	}
	c.q.Push(gps.SkyEvent{Sky: v})
}
