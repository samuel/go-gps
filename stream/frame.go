// Package stream splits the byte stream from a GNSS receiver into NMEA 0183, UBX, and RTCM3
// frames, and encodes frames for sending.
package stream

import (
	"errors"
	"strconv"
)

// Protocol identifies a frame's protocol.
type Protocol int

const (
	NMEA  Protocol = iota + 1 // NMEA 0183 sentence, '$' or '!' to CR LF
	UBX                       // u-blox binary
	RTCM3                     // RTCM 10403 version 3
)

func (p Protocol) String() string {
	switch p {
	case NMEA:
		return "NMEA"
	case UBX:
		return "UBX"
	case RTCM3:
		return "RTCM3"
	}
	return "Protocol(" + strconv.Itoa(int(p)) + ")"
}

const (
	ubxSync1 = 0xB5
	ubxSync2 = 0x62
	rtcmSync = 0xD3

	ubxHeaderLen  = 6 // sync, class, ID, length
	ubxOverhead   = ubxHeaderLen + 2
	rtcmHeaderLen = 3
	rtcmOverhead  = rtcmHeaderLen + 3
	// MaxRTCM3Payload is the largest payload the RTCM3 length field can hold.
	MaxRTCM3Payload = 1023
	// MaxUBXPayload is the largest payload the UBX length field can hold.
	MaxUBXPayload = 65535
)

// Frame is one complete, checksum-verified frame.
type Frame struct {
	Protocol Protocol
	// Data is the frame as received, including sync bytes, checksum, and for NMEA the line
	// terminator. Frames returned by Reader.Next share the reader's buffer and are valid only
	// until the next call.
	Data []byte
}

// Sentence returns an NMEA frame without its line terminator.
func (f Frame) Sentence() string {
	b := f.Data
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return string(b)
}

// UBX returns a UBX frame's class, message ID, and payload.
func (f Frame) UBX() (class, id byte, payload []byte) {
	return f.Data[2], f.Data[3], f.Data[ubxHeaderLen : len(f.Data)-2]
}

// RTCM3 returns an RTCM3 frame's payload and message number (the first 12 bits of the payload,
// 0 for an empty payload).
func (f Frame) RTCM3() (msgType int, payload []byte) {
	payload = f.Data[rtcmHeaderLen : len(f.Data)-3]
	if len(payload) >= 2 {
		msgType = int(payload[0])<<4 | int(payload[1])>>4
	}
	return msgType, payload
}

// Clone returns a copy of the frame that does not share the reader's buffer.
func (f Frame) Clone() Frame {
	return Frame{Protocol: f.Protocol, Data: append([]byte(nil), f.Data...)}
}

var errPayloadTooLarge = errors.New("stream: payload too large")

const hexDigits = "0123456789ABCDEF"

// AppendNMEA appends a sentence built from body, the text between '$' and '*' (such as
// "PUBX,00"), with its checksum and CR LF.
func AppendNMEA(dst []byte, body string) []byte {
	c := nmeaChecksum([]byte(body))
	dst = append(dst, '$')
	dst = append(dst, body...)
	return append(dst, '*', hexDigits[c>>4], hexDigits[c&0xF], '\r', '\n')
}

// AppendUBX appends a UBX frame.
func AppendUBX(dst []byte, class, id byte, payload []byte) ([]byte, error) {
	if len(payload) > MaxUBXPayload {
		return dst, errPayloadTooLarge
	}
	start := len(dst)
	dst = append(dst, ubxSync1, ubxSync2, class, id, byte(len(payload)), byte(len(payload)>>8))
	dst = append(dst, payload...)
	a, b := ubxChecksum(dst[start+2:])
	return append(dst, a, b), nil
}

// AppendRTCM3 appends an RTCM3 frame.
func AppendRTCM3(dst []byte, payload []byte) ([]byte, error) {
	if len(payload) > MaxRTCM3Payload {
		return dst, errPayloadTooLarge
	}
	start := len(dst)
	dst = append(dst, rtcmSync, byte(len(payload)>>8), byte(len(payload)))
	dst = append(dst, payload...)
	crc := crc24q(dst[start:])
	return append(dst, byte(crc>>16), byte(crc>>8), byte(crc)), nil
}
