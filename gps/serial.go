//go:build linux || darwin

package gps

import (
	"io"

	"github.com/jacobsa/go-serial/serial"
)

func OpenSerial(device string) (io.ReadWriteCloser, error) {
	options := serial.OpenOptions{
		PortName:        device,
		BaudRate:        9600,
		DataBits:        8,
		ParityMode:      serial.PARITY_NONE,
		StopBits:        1,
		MinimumReadSize: 1,
	}
	return serial.Open(options)
}
