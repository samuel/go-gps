//go:build linux || darwin

package gps

import (
	"io"

	"samuelks.com/serial"
)

func OpenSerial(device string) (io.ReadWriteCloser, error) {
	return serial.Open(device, serial.Mode{
		BaudRate: 9600,
		DataBits: 8,
	})
}
