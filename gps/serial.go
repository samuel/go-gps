package gps

import (
	"samuelks.com/serial"
)

// DefaultBaudRate is the NMEA 0183 standard line speed.
const DefaultBaudRate = 9600

// OpenSerial opens a serial port at the given baud rate, 8N1.
func OpenSerial(device string, baudRate int) (*serial.Port, error) {
	return serial.Open(device, serial.Mode{
		BaudRate: baudRate,
		DataBits: 8,
	})
}
