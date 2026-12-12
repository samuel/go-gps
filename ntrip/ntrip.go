// Package ntrip is a client for NTRIP casters, which stream RTCM3 corrections to RTK-capable
// receivers such as the u-blox ZED-F9P. It speaks NTRIP 1.0 (ICY responses) and 2.0 (HTTP/1.1,
// chunked), over TCP or TLS.
//
// Connect opens a mountpoint's stream; Forward copies its RTCM3 frames to a receiver, either
// nmea.Receiver or ublox.Receiver, and sends the receiver's position back as GGA for casters that
// need it (virtual reference stations).
package ntrip

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httputil"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/nmea"
	"samuelks.com/gps/stream"
)

var (
	// ErrUnauthorized is returned when the caster rejects the credentials.
	ErrUnauthorized = errors.New("ntrip: unauthorized")
	// ErrNoMount is returned when the caster answers a stream request with its sourcetable,
	// which casters do for unknown mountpoints.
	ErrNoMount = errors.New("ntrip: mountpoint not found")
)

const (
	defaultPort      = "2101"
	defaultUserAgent = "NTRIP samuelks.com/gps"
)

// Caster is an NTRIP caster. The zero Version speaks NTRIP 2.0.
type Caster struct {
	// URL is the caster's address: ntrip:// or http:// for TCP, https:// for TLS, with optional
	// user:password. The port defaults to 2101, or 443 for https. A path names the mountpoint for
	// Connect when its argument is empty.
	URL *url.URL
	// Version is 1 for NTRIP 1.0 casters; anything else is 2.0.
	Version int
	// UserAgent defaults to "NTRIP samuelks.com/gps"; casters require the "NTRIP " prefix.
	UserAgent string
	// Dial replaces the network dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// TLSConfig is used for https URLs.
	TLSConfig *tls.Config
}

// Parse returns a Caster for rawURL, such as "ntrip://user:pass@rtk2go.com:2101/MOUNT".
func Parse(rawURL string) (*Caster, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "ntrip", "http", "https":
	default:
		return nil, fmt.Errorf("ntrip: unsupported scheme %q", u.Scheme)
	}
	return &Caster{URL: u}, nil
}

func (c *Caster) dial(ctx context.Context) (net.Conn, error) {
	host := c.URL.Host
	if c.URL.Port() == "" {
		port := defaultPort
		if c.URL.Scheme == "https" {
			port = "443"
		}
		host = net.JoinHostPort(c.URL.Hostname(), port)
	}
	dial := c.Dial
	if dial == nil {
		var d net.Dialer
		dial = d.DialContext
	}
	conn, err := dial(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	if c.URL.Scheme != "https" {
		return conn, nil
	}
	cfg := c.TLSConfig.Clone()
	if cfg == nil {
		cfg = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	if cfg.ServerName == "" {
		cfg.ServerName = c.URL.Hostname()
	}
	tc := tls.Client(conn, cfg)
	if err := tc.HandshakeContext(ctx); err != nil {
		_ = conn.Close() // The handshake error is more useful.
		return nil, err
	}
	return tc, nil
}

// response is a caster's answer to a GET.
type response struct {
	conn        net.Conn
	br          *bufio.Reader
	kind        string // "ICY", "SOURCETABLE", or "HTTP"
	status      int
	header      textproto.MIMEHeader
	sourcetable bool
}

// get sends a request for path and reads the response status and headers.
func (c *Caster) get(ctx context.Context, path, gga string) (*response, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Unix(1, 0)) // An error means the connection is closed.
	})
	resp, err := c.exchange(conn, path, gga)
	if !stop() || err != nil {
		_ = conn.Close() // The request error is more useful.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return resp, nil
}

func (c *Caster) exchange(conn net.Conn, path, gga string) (*response, error) {
	ua := c.UserAgent
	if ua == "" {
		ua = defaultUserAgent
	}
	var b strings.Builder
	if c.Version == 1 {
		fmt.Fprintf(&b, "GET /%s HTTP/1.0\r\n", path)
	} else {
		fmt.Fprintf(&b, "GET /%s HTTP/1.1\r\nHost: %s\r\nNtrip-Version: Ntrip/2.0\r\n", path, c.URL.Host)
		if gga != "" {
			fmt.Fprintf(&b, "Ntrip-GGA: %s\r\n", gga)
		}
	}
	fmt.Fprintf(&b, "User-Agent: %s\r\n", ua)
	if u := c.URL.User; u != nil {
		pass, _ := u.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(u.Username() + ":" + pass))
		fmt.Fprintf(&b, "Authorization: Basic %s\r\n", cred)
	}
	b.WriteString("Connection: close\r\n\r\n")
	if _, err := io.WriteString(conn, b.String()); err != nil {
		return nil, err
	}

	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("ntrip: reading response: %w", err)
	}
	line = strings.TrimSpace(line)
	resp := &response{conn: conn, br: br, header: textproto.MIMEHeader{}}
	proto, rest, _ := strings.Cut(line, " ")
	code, _, _ := strings.Cut(rest, " ")
	resp.status, _ = strconv.Atoi(code)
	switch {
	case proto == "ICY":
		// NTRIP 1.0 streams follow the status line directly.
		resp.kind = "ICY"
		return resp, nil
	case proto == "SOURCETABLE":
		resp.kind, resp.sourcetable = "SOURCETABLE", true
	case strings.HasPrefix(proto, "HTTP/"):
		resp.kind = "HTTP"
	default:
		return nil, fmt.Errorf("ntrip: unexpected response %q", line)
	}
	if resp.header, err = textproto.NewReader(br).ReadMIMEHeader(); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("ntrip: reading headers: %w", err)
	}
	if strings.HasPrefix(resp.header.Get("Content-Type"), "gnss/sourcetable") {
		resp.sourcetable = true
	}
	switch {
	case resp.status == 401:
		return nil, ErrUnauthorized
	case resp.status != 200:
		return nil, fmt.Errorf("ntrip: caster answered %q", line)
	}
	return resp, nil
}

// body returns the response body, decoding chunked transfer encoding.
func (r *response) body() io.Reader {
	if strings.EqualFold(r.header.Get("Transfer-Encoding"), "chunked") {
		return httputil.NewChunkedReader(r.br)
	}
	return r.br
}

// Mount is a sourcetable stream entry (STR).
type Mount struct {
	Name           string
	Identifier     string
	Format         string // such as "RTCM 3.2"
	FormatDetails  string // message types and rates
	Carrier        int    // 0 none, 1 L1, 2 L1 and L2
	NavSystem      string // such as "GPS+GLO+GAL+BDS"
	Network        string
	Country        string
	Lat, Lon       float64
	NeedsGGA       bool   // the caster needs the client's position
	Authentication string // N none, B basic, D digest
	Bitrate        int
}

// Mounts reads the caster's sourcetable.
func (c *Caster) Mounts(ctx context.Context) ([]Mount, error) {
	resp, err := c.get(ctx, "", "")
	if err != nil {
		return nil, err
	}
	defer resp.conn.Close() //nolint:errcheck // The sourcetable is read; nothing to report.
	if !resp.sourcetable {
		return nil, errors.New("ntrip: caster did not send a sourcetable")
	}
	stop := context.AfterFunc(ctx, func() {
		_ = resp.conn.SetDeadline(time.Unix(1, 0)) // An error means the connection is closed.
	})
	defer stop()
	return parseSourcetable(resp.body())
}

func parseSourcetable(r io.Reader) ([]Mount, error) {
	var mounts []Mount
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "ENDSOURCETABLE" {
			return mounts, nil
		}
		f := strings.Split(line, ";")
		if f[0] != "STR" || len(f) < 2 {
			continue
		}
		get := func(i int) string {
			if i < len(f) {
				return f[i]
			}
			return ""
		}
		m := Mount{
			Name:           get(1),
			Identifier:     get(2),
			Format:         get(3),
			FormatDetails:  get(4),
			NavSystem:      get(6),
			Network:        get(7),
			Country:        get(8),
			NeedsGGA:       get(11) == "1",
			Authentication: get(15),
		}
		m.Carrier, _ = strconv.Atoi(get(5))
		m.Lat, _ = strconv.ParseFloat(get(9), 64)
		m.Lon, _ = strconv.ParseFloat(get(10), 64)
		m.Bitrate, _ = strconv.Atoi(get(17))
		mounts = append(mounts, m)
	}
	if err := sc.Err(); err != nil {
		return mounts, err
	}
	return mounts, nil // casters may close without ENDSOURCETABLE
}

// Stream is a mountpoint's correction stream.
type Stream struct {
	conn net.Conn
	fr   *stream.Reader
	wmu  sync.Mutex
}

// Connect opens mount's stream, or the URL path's when mount is empty. gga, if not empty, is an
// NMEA GGA sentence with the client's position, which NTRIP 2.0 casters take with the request;
// use SendGGA to update it.
func (c *Caster) Connect(ctx context.Context, mount, gga string) (*Stream, error) {
	if mount == "" {
		mount = strings.TrimPrefix(c.URL.Path, "/")
	}
	if mount == "" {
		return nil, errors.New("ntrip: no mountpoint")
	}
	resp, err := c.get(ctx, mount, strings.TrimSpace(gga))
	if err != nil {
		return nil, err
	}
	if resp.sourcetable {
		_ = resp.conn.Close() // Not a stream.
		return nil, fmt.Errorf("%w: %s", ErrNoMount, mount)
	}
	return &Stream{conn: resp.conn, fr: stream.NewReader(resp.body())}, nil
}

// Next returns the next RTCM3 frame. The frame shares the stream's buffer until the next call.
// Bytes that are not RTCM3 are skipped.
func (s *Stream) Next() (stream.Frame, error) {
	for {
		f, err := s.fr.Next()
		if err != nil || f.Protocol == stream.RTCM3 {
			return f, err
		}
	}
}

// Stats returns the framer's counters for the stream.
func (s *Stream) Stats() stream.Stats { return s.fr.Stats() }

// SendGGA sends the client's position to the caster.
func (s *Stream) SendGGA(ctx context.Context, gga []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	deadline, _ := ctx.Deadline()
	if err := s.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	_, err := s.conn.Write(gga)
	return err
}

// Close closes the stream.
func (s *Stream) Close() error { return s.conn.Close() }

// FrameWriter accepts complete frames; nmea.Receiver and ublox.Receiver implement it.
type FrameWriter interface {
	WriteFrame(ctx context.Context, frame []byte) error
}

// GGA returns the GGA sentence for f, or nil if f has no position.
func GGA(f gps.Fix) []byte {
	if !f.HasPosition() {
		return nil
	}
	return nmea.Encoder{Talker: "GP"}.AppendGGA(nil, f)
}

// Forward copies the stream's RTCM3 frames to dst until ctx ends or the stream fails, and every
// ggaEvery (if positive) sends the position from fix, such as a source's Fix method, to the
// caster. It closes the stream when it returns.
func (s *Stream) Forward(ctx context.Context, dst FrameWriter, fix func() (gps.Fix, bool), ggaEvery time.Duration) error {
	defer s.Close() //nolint:errcheck // Done with the stream either way.
	stop := context.AfterFunc(ctx, func() {
		_ = s.conn.SetReadDeadline(time.Unix(1, 0)) // An error means the connection is closed.
	})
	defer stop()
	if fix != nil && ggaEvery > 0 {
		go func() {
			t := time.NewTicker(ggaEvery)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
				if f, ok := fix(); ok {
					if gga := GGA(f); gga != nil {
						wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
						err := s.SendGGA(wctx, gga)
						cancel()
						if err != nil {
							return // Forward sees the broken connection.
						}
					}
				}
			}
		}()
	}
	for {
		f, err := s.Next()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if err := dst.WriteFrame(ctx, f.Data); err != nil {
			return err
		}
	}
}
