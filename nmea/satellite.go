package nmea

import "samuelks.com/gps"

// systemTalkers maps the NMEA 4.10 GSA system ID to the matching talker ID.
var systemTalkers = map[int64]string{
	1: "GP",
	2: "GL",
	3: "GA",
	4: "GB",
	5: "GQ",
	6: "GI",
}

// satelliteID converts an NMEA satellite number to a constellation and u-blox style svId. The
// talker decides the constellation when it names one. Otherwise (GP, GN) the number ranges of
// NMEA 4.0 and the u-blox extended numbering are used.
func satelliteID(talker string, prn int) (gps.GNSS, int) {
	switch talker {
	case "GL":
		if prn >= 65 && prn <= 96 {
			return gps.GLONASS, prn - 64
		}
		return gps.GLONASS, prn
	case "GA":
		if prn > 300 {
			return gps.Galileo, prn - 300
		}
		return gps.Galileo, prn
	case "GB", "BD":
		switch {
		case prn > 400:
			return gps.BeiDou, prn - 400
		case prn > 200:
			return gps.BeiDou, prn - 200
		}
		return gps.BeiDou, prn
	case "GQ":
		if prn >= 193 {
			return gps.QZSS, prn - 192
		}
		return gps.QZSS, prn
	case "GI":
		return gps.NavIC, prn
	}
	switch {
	case prn >= 1 && prn <= 32:
		return gps.GPS, prn
	case prn >= 33 && prn <= 64:
		return gps.SBAS, prn + 87
	case prn >= 65 && prn <= 96:
		return gps.GLONASS, prn - 64
	case prn >= 120 && prn <= 158:
		return gps.SBAS, prn
	case prn >= 193 && prn <= 202:
		return gps.QZSS, prn - 192
	case prn >= 203 && prn <= 263:
		return gps.BeiDou, prn - 200
	case prn >= 301 && prn <= 336:
		return gps.Galileo, prn - 300
	case prn >= 401 && prn <= 463:
		return gps.BeiDou, prn - 400
	}
	return gps.GNSSUnknown, prn
}
