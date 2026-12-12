// Package serial opens serial ports for GPS receivers.
package serial

import (
	"samuelks.com/serial"
)

// DefaultBaudRate is the NMEA 0183 standard line speed.
const DefaultBaudRate = 9600

// Option configures Open.
type Option func(*serial.Mode)

// WithBaud sets the line speed. The default is DefaultBaudRate.
func WithBaud(rate int) Option {
	return func(m *serial.Mode) { m.BaudRate = rate }
}

// Open opens a serial port, 8N1 at DefaultBaudRate unless options say otherwise.
func Open(path string, opts ...Option) (*serial.Port, error) {
	m := serial.Mode{BaudRate: DefaultBaudRate, DataBits: 8}
	for _, opt := range opts {
		opt(&m)
	}
	return serial.Open(path, m)
}
