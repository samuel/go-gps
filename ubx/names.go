package ubx

import "fmt"

var messageNames = map[[2]byte]string{
	{ClassACK, MsgAckAck}: "ACK-ACK",
	{ClassACK, MsgAckNak}: "ACK-NAK",

	{ClassCFG, MsgCfgMsg}:    "CFG-MSG",
	{ClassCFG, MsgCfgInf}:    "CFG-INF",
	{ClassCFG, MsgCfgPrt}:    "CFG-PRT",
	{ClassCFG, MsgCfgRst}:    "CFG-RST",
	{ClassCFG, MsgCfgRate}:   "CFG-RATE",
	{ClassCFG, MsgCfgCfg}:    "CFG-CFG",
	{ClassCFG, MsgCfgRxm}:    "CFG-RXM",
	{ClassCFG, MsgCfgNmea}:   "CFG-NMEA",
	{ClassCFG, MsgCfgNav5}:   "CFG-NAV5",
	{ClassCFG, MsgCfgItfm}:   "CFG-ITFM",
	{ClassCFG, MsgCfgGnss}:   "CFG-GNSS",
	{ClassCFG, MsgCfgHnr}:    "CFG-HNR",
	{ClassCFG, MsgCfgValset}: "CFG-VALSET",
	{ClassCFG, MsgCfgValget}: "CFG-VALGET",
	{ClassCFG, MsgCfgValdel}: "CFG-VALDEL",

	{ClassINF, MsgInfError}:   "INF-ERROR",
	{ClassINF, MsgInfWarning}: "INF-WARNING",
	{ClassINF, MsgInfNotice}:  "INF-NOTICE",
	{ClassINF, MsgInfTest}:    "INF-TEST",
	{ClassINF, MsgInfDebug}:   "INF-DEBUG",
	{ClassINF, MsgInfUser}:    "INF-USER",

	{ClassMON, MsgMonVer}: "MON-VER",

	{ClassNAV, MsgNavPosecef}:   "NAV-POSECEF",
	{ClassNAV, MsgNavPosllh}:    "NAV-POSLLH",
	{ClassNAV, MsgNavStatus}:    "NAV-STATUS",
	{ClassNAV, MsgNavDop}:       "NAV-DOP",
	{ClassNAV, MsgNavSol}:       "NAV-SOL",
	{ClassNAV, MsgNavPvt}:       "NAV-PVT",
	{ClassNAV, MsgNavVelecef}:   "NAV-VELECEF",
	{ClassNAV, MsgNavVelned}:    "NAV-VELNED",
	{ClassNAV, MsgNavTimeGPS}:   "NAV-TIMEGPS",
	{ClassNAV, MsgNavTimeUTC}:   "NAV-TIMEUTC",
	{ClassNAV, MsgNavClock}:     "NAV-CLOCK",
	{ClassNAV, MsgNavSVInfo}:    "NAV-SVINFO",
	{ClassNAV, MsgNavSat}:       "NAV-SAT",
	{ClassNAV, MsgNavRelPosNED}: "NAV-RELPOSNED",

	{ClassTIM, MsgTimTp}: "TIM-TP",

	{ClassESF, MsgEsfMeas}:   "ESF-MEAS",
	{ClassESF, MsgEsfStatus}: "ESF-STATUS",
	{ClassESF, MsgEsfIns}:    "ESF-INS",

	{ClassHNR, MsgHnrPvt}: "HNR-PVT",
	{ClassHNR, MsgHnrAtt}: "HNR-ATT",

	{ClassRXM, MsgRxmPMReq}: "RXM-PMREQ",

	{ClassNMEA, MsgNmeaGGA}: "NMEA-GGA",
	{ClassNMEA, MsgNmeaGLL}: "NMEA-GLL",
	{ClassNMEA, MsgNmeaGSA}: "NMEA-GSA",
	{ClassNMEA, MsgNmeaGSV}: "NMEA-GSV",
	{ClassNMEA, MsgNmeaRMC}: "NMEA-RMC",
	{ClassNMEA, MsgNmeaVTG}: "NMEA-VTG",
	{ClassNMEA, MsgNmeaGST}: "NMEA-GST",
	{ClassNMEA, MsgNmeaZDA}: "NMEA-ZDA",
	{ClassNMEA, MsgNmeaGBS}: "NMEA-GBS",
	{ClassNMEA, MsgNmeaTXT}: "NMEA-TXT",
}

var messageIDs = make(map[string][2]byte, len(messageNames))

func init() {
	for k, name := range messageNames {
		messageIDs[name] = k
	}
}

// MessageName returns the u-blox name of a message, such as "NAV-PVT", or
// its class and ID in hexadecimal when the name is unknown. ClassNMEA names
// are "NMEA-" and the sentence type.
func MessageName(cls, id byte) string {
	if n, ok := messageNames[[2]byte{cls, id}]; ok {
		return n
	}
	return fmt.Sprintf("%02X-%02X", cls, id)
}

// MessageByName returns the class and ID of a message MessageName names.
func MessageByName(name string) (cls, id byte, ok bool) {
	k, ok := messageIDs[name]
	return k[0], k[1], ok
}
