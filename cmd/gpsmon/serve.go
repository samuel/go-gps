package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/ntrip"
)

// broadcaster sends everything written to it to every connected TCP client. A client that cannot
// keep up is dropped.
type broadcaster struct {
	ln      net.Listener
	mu      sync.Mutex
	clients map[net.Conn]struct{}
}

func listen(ctx context.Context, addr string) (*broadcaster, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	b := &broadcaster{ln: ln, clients: make(map[net.Conn]struct{})}
	slog.Info("Serving NMEA", slog.String("addr", ln.Addr().String()))
	go b.accept()
	return b, nil
}

func (b *broadcaster) accept() {
	for {
		c, err := b.ln.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				slog.Error("Failed to accept NMEA client", slog.Any("error", err))
			}
			return
		}
		slog.Info("NMEA client connected", slog.String("remote", c.RemoteAddr().String()))
		b.mu.Lock()
		b.clients[c] = struct{}{}
		b.mu.Unlock()
	}
}

// Write never fails; clients that fail are dropped.
func (b *broadcaster) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for c := range b.clients {
		_ = c.SetWriteDeadline(time.Now().Add(time.Second)) // A failure shows up in Write.
		if _, err := c.Write(p); err != nil {
			slog.Info("NMEA client dropped", slog.String("remote", c.RemoteAddr().String()), slog.Any("error", err))
			_ = c.Close() // Already failed.
			delete(b.clients, c)
		}
	}
	return len(p), nil
}

func (b *broadcaster) Close() error {
	err := b.ln.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	for c := range b.clients {
		_ = c.Close() // Shutting down.
	}
	return err
}

// startNTRIP connects to an NTRIP caster and forwards its corrections to src in the background,
// sending src's position back every 10 seconds.
func startNTRIP(ctx context.Context, rawURL string, src gps.Source) error {
	dst, ok := src.(ntrip.FrameWriter)
	if !ok {
		return errors.New("-ntrip needs a serial receiver")
	}
	caster, err := ntrip.Parse(rawURL)
	if err != nil {
		return err
	}
	var gga string
	if f, ok := src.Fix(); ok {
		gga = string(ntrip.GGA(f))
	}
	s, err := caster.Connect(ctx, "", gga)
	if err != nil {
		return fmt.Errorf("ntrip: %w", err)
	}
	slog.Info("NTRIP connected", slog.String("caster", caster.URL.Redacted()))
	go func() {
		err := s.Forward(ctx, dst, src.Fix, 10*time.Second)
		if !errors.Is(err, context.Canceled) {
			slog.Error("NTRIP stream ended", slog.Any("error", err), slog.Any("stats", s.Stats()))
		}
	}()
	return nil
}
