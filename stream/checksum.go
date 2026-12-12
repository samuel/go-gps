package stream

// nmeaChecksum is the XOR of the bytes between '$' or '!' and '*'.
func nmeaChecksum(b []byte) byte {
	var c byte
	for _, x := range b {
		c ^= x
	}
	return c
}

// ubxChecksum is the 8-bit Fletcher checksum over class, ID, length, and payload.
func ubxChecksum(b []byte) (byte, byte) {
	var a, c byte
	for _, x := range b {
		a += x
		c += a
	}
	return a, c
}

var crc24qTable = func() (t [256]uint32) {
	const poly = 0x1864CFB
	for i := range t {
		crc := uint32(i) << 16
		for range 8 {
			crc <<= 1
			if crc&0x1000000 != 0 {
				crc ^= poly
			}
		}
		t[i] = crc & 0xFFFFFF
	}
	return t
}()

// crc24q is the RTCM3 CRC over the header and payload.
func crc24q(b []byte) uint32 {
	var crc uint32
	for _, x := range b {
		crc = (crc << 8 & 0xFFFFFF) ^ crc24qTable[byte(crc>>16)^x]
	}
	return crc
}
