package ubx

import "fmt"

// Key identifies a configuration item for CfgValset, CfgValget, and CfgValdel
// on generation 9 and later receivers. Bits 30..28 encode the value size:
// 1 one bit, 2 one byte, 3 two bytes, 4 four bytes, 5 eight bytes.
type Key uint32

// Size returns the number of bytes the value occupies on the wire, or 0 when
// the key encodes an unknown size.
func (k Key) Size() int {
	switch k >> 28 & 0x07 {
	case 1, 2:
		return 1
	case 3:
		return 2
	case 4:
		return 4
	case 5:
		return 8
	}
	return 0
}

// Named configuration keys of generation 9 and 10 receivers, from the u-blox
// interface descriptions. A key's group is its upper 16 bits; the comment on
// each block names the group.
const (
	// CFG-RATE
	KeyRateMeas    Key = 0x30210001 // U2, measurement interval, ms
	KeyRateNav     Key = 0x30210002 // U2, navigation solutions per measurement
	KeyRateTimeRef Key = 0x20210003 // E1, 0 UTC, 1 GPS, 2 GLONASS, 3 BeiDou, 4 Galileo

	// CFG-UART1 serial format
	KeyUart1Baudrate Key = 0x40520001 // U4, bit rate
	KeyUart1Stopbits Key = 0x20520002 // E1, stop bits
	KeyUart1Databits Key = 0x20520003 // E1, data bits
	KeyUart1Parity   Key = 0x20520004 // E1, parity

	// CFG-UART2 serial format
	KeyUart2Baudrate Key = 0x40530001 // U4, bit rate
	KeyUart2Stopbits Key = 0x20530002 // E1, stop bits
	KeyUart2Databits Key = 0x20530003 // E1, data bits
	KeyUart2Parity   Key = 0x20530004 // E1, parity

	// CFG-*-INPROT, input protocol masks (bit keys)
	KeyUart1InProtUBX    Key = 0x10730001
	KeyUart1InProtNMEA   Key = 0x10730002
	KeyUart1InProtRTCM2X Key = 0x10730003
	KeyUart1InProtRTCM3X Key = 0x10730004
	KeyUart2InProtUBX    Key = 0x10750001
	KeyUart2InProtNMEA   Key = 0x10750002
	KeyUart2InProtRTCM2X Key = 0x10750003
	KeyUart2InProtRTCM3X Key = 0x10750004
	KeyI2CInProtUBX      Key = 0x10710001
	KeyI2CInProtNMEA     Key = 0x10710002
	KeyI2CInProtRTCM2X   Key = 0x10710003
	KeyI2CInProtRTCM3X   Key = 0x10710004
	KeyUsbInProtUBX      Key = 0x10770001
	KeyUsbInProtNMEA     Key = 0x10770002
	KeyUsbInProtRTCM2X   Key = 0x10770003
	KeyUsbInProtRTCM3X   Key = 0x10770004
	KeySpiInProtUBX      Key = 0x10790001
	KeySpiInProtNMEA     Key = 0x10790002
	KeySpiInProtRTCM2X   Key = 0x10790003
	KeySpiInProtRTCM3X   Key = 0x10790004

	// CFG-*-OUTPROT, output protocol masks (bit keys)
	KeyUart1OutProtUBX    Key = 0x10740001
	KeyUart1OutProtNMEA   Key = 0x10740002
	KeyUart1OutProtRTCM3X Key = 0x10740004
	KeyUart2OutProtUBX    Key = 0x10760001
	KeyUart2OutProtNMEA   Key = 0x10760002
	KeyUart2OutProtRTCM3X Key = 0x10760004
	KeyI2COutProtUBX      Key = 0x10720001
	KeyI2COutProtNMEA     Key = 0x10720002
	KeyI2COutProtRTCM3X   Key = 0x10720004
	KeyUsbOutProtUBX      Key = 0x10780001
	KeyUsbOutProtNMEA     Key = 0x10780002
	KeyUsbOutProtRTCM3X   Key = 0x10780004
	KeySpiOutProtUBX      Key = 0x107A0001
	KeySpiOutProtNMEA     Key = 0x107A0002
	KeySpiOutProtRTCM3X   Key = 0x107A0004

	// CFG-NAVSPG, navigation engine settings
	KeyNavspgDynmodel    Key = 0x20110021 // E1, Dyn constants
	KeyNavspgFixmode     Key = 0x20110011 // E1, NavFix constants
	KeyNavspgUTCStandard Key = 0x2011001C // E1, UTC standard

	// CFG-PM and CFG-ITFM, power and interference
	KeyPMOperateMode Key = 0x20D00001 // E1, power management mode
	KeyItfmEnable    Key = 0x1041000D // bit, jamming and interference detection

	// CFG-SIGNAL, whole constellations (bit keys)
	KeySignalGPSEna   Key = 0x1031001F
	KeySignalSBASEna  Key = 0x10310020
	KeySignalGalEna   Key = 0x10310021
	KeySignalBdsEna   Key = 0x10310022
	KeySignalQzssEna  Key = 0x10310024
	KeySignalGloEna   Key = 0x10310025
	KeySignalNavICEna Key = 0x10310026

	// CFG-SIGNAL, single signals (bit keys)
	KeySignalGPSL1CAEna Key = 0x10310001
	KeySignalGPSL2CEna  Key = 0x10310003
	KeySignalGPSL5Ena   Key = 0x10310004
	KeySignalSBASL1Ena  Key = 0x10310005
	KeySignalGalE1Ena   Key = 0x10310007
	KeySignalBdsB1Ena   Key = 0x1031000D
	KeySignalQzssL1Ena  Key = 0x10310012
	KeySignalGloL1Ena   Key = 0x10310018

	// CFG-INFMSG, INF level masks (InfMask bits) per protocol and port
	KeyInfmsgUBXI2C    Key = 0x20920001
	KeyInfmsgUBXUart1  Key = 0x20920002
	KeyInfmsgUBXUart2  Key = 0x20920003
	KeyInfmsgUBXUsb    Key = 0x20920004
	KeyInfmsgUBXSpi    Key = 0x20920005
	KeyInfmsgNMEAI2C   Key = 0x20920006
	KeyInfmsgNMEAUart1 Key = 0x20920007
	KeyInfmsgNMEAUart2 Key = 0x20920008
	KeyInfmsgNMEAUsb   Key = 0x20920009
	KeyInfmsgNMEASpi   Key = 0x2092000A

	// CFG-NMEA
	KeyNMEAProtVer Key = 0x20930001 // E1, 21, 23, 40, 41, or 42 for 4.11

	// CFG-SBAS, a bitfield wide enough to need all eight bytes
	KeySbasPrnScanMask Key = 0x50360006 // X8, PRN scan mask
)

// msgOutKeys maps a message to the key that sets its rate on the DDC port.
// The keys for the other ports follow it in PortDDC order.
var msgOutKeys = map[[2]byte]struct {
	base Key
	name string
}{
	{ClassNAV, MsgNavPvt}:       {0x20910006, "UBX_NAV_PVT"},
	{ClassNAV, MsgNavSat}:       {0x20910015, "UBX_NAV_SAT"},
	{ClassNAV, MsgNavStatus}:    {0x2091001A, "UBX_NAV_STATUS"},
	{ClassNAV, MsgNavPosllh}:    {0x20910029, "UBX_NAV_POSLLH"},
	{ClassNAV, MsgNavDop}:       {0x20910038, "UBX_NAV_DOP"},
	{ClassNAV, MsgNavTimeUTC}:   {0x2091005B, "UBX_NAV_TIMEUTC"},
	{ClassNAV, MsgNavRelPosNED}: {0x2091008D, "UBX_NAV_RELPOSNED"},
	{ClassTIM, MsgTimTp}:        {0x2091017D, "UBX_TIM_TP"},
	{ClassESF, MsgEsfIns}:       {0x20910114, "UBX_ESF_INS"},
	{ClassESF, MsgEsfStatus}:    {0x20910105, "UBX_ESF_STATUS"},
	{ClassESF, MsgEsfMeas}:      {0x20910277, "UBX_ESF_MEAS"},
	{ClassNMEA, MsgNmeaGGA}:     {0x209100BA, "NMEA_ID_GGA"},
	{ClassNMEA, MsgNmeaGLL}:     {0x209100C9, "NMEA_ID_GLL"},
	{ClassNMEA, MsgNmeaGSA}:     {0x209100BF, "NMEA_ID_GSA"},
	{ClassNMEA, MsgNmeaGSV}:     {0x209100C4, "NMEA_ID_GSV"},
	{ClassNMEA, MsgNmeaRMC}:     {0x209100AB, "NMEA_ID_RMC"},
	{ClassNMEA, MsgNmeaVTG}:     {0x209100B0, "NMEA_ID_VTG"},
	{ClassNMEA, MsgNmeaGST}:     {0x209100D3, "NMEA_ID_GST"},
	{ClassNMEA, MsgNmeaZDA}:     {0x209100D8, "NMEA_ID_ZDA"},
	{ClassNMEA, MsgNmeaGBS}:     {0x209100DD, "NMEA_ID_GBS"},
}

// KeyMsgOut returns the key that sets the output rate of one message on one
// port. Port follows the Port constants. The second result is false when the
// message has no rate key.
func KeyMsgOut(cls, id byte, port int) (Key, bool) {
	if port < PortDDC || port > PortSPI {
		return 0, false
	}
	entry, ok := msgOutKeys[[2]byte{cls, id}]
	if !ok {
		return 0, false
	}
	return entry.base + Key(port), true
}

var keyNames = map[Key]string{
	KeyRateMeas:           "CFG-RATE-MEAS",
	KeyRateNav:            "CFG-RATE-NAV",
	KeyRateTimeRef:        "CFG-RATE-TIMEREF",
	KeyUart1Baudrate:      "CFG-UART1-BAUDRATE",
	KeyUart1Stopbits:      "CFG-UART1-STOPBITS",
	KeyUart1Databits:      "CFG-UART1-DATABITS",
	KeyUart1Parity:        "CFG-UART1-PARITY",
	KeyUart2Baudrate:      "CFG-UART2-BAUDRATE",
	KeyUart2Stopbits:      "CFG-UART2-STOPBITS",
	KeyUart2Databits:      "CFG-UART2-DATABITS",
	KeyUart2Parity:        "CFG-UART2-PARITY",
	KeyUart1InProtUBX:     "CFG-UART1INPROT-UBX",
	KeyUart1InProtNMEA:    "CFG-UART1INPROT-NMEA",
	KeyUart1InProtRTCM2X:  "CFG-UART1INPROT-RTCM2X",
	KeyUart1InProtRTCM3X:  "CFG-UART1INPROT-RTCM3X",
	KeyUart2InProtUBX:     "CFG-UART2INPROT-UBX",
	KeyUart2InProtNMEA:    "CFG-UART2INPROT-NMEA",
	KeyUart2InProtRTCM2X:  "CFG-UART2INPROT-RTCM2X",
	KeyUart2InProtRTCM3X:  "CFG-UART2INPROT-RTCM3X",
	KeyI2CInProtUBX:       "CFG-I2CINPROT-UBX",
	KeyI2CInProtNMEA:      "CFG-I2CINPROT-NMEA",
	KeyI2CInProtRTCM2X:    "CFG-I2CINPROT-RTCM2X",
	KeyI2CInProtRTCM3X:    "CFG-I2CINPROT-RTCM3X",
	KeyUsbInProtUBX:       "CFG-USBINPROT-UBX",
	KeyUsbInProtNMEA:      "CFG-USBINPROT-NMEA",
	KeyUsbInProtRTCM2X:    "CFG-USBINPROT-RTCM2X",
	KeyUsbInProtRTCM3X:    "CFG-USBINPROT-RTCM3X",
	KeySpiInProtUBX:       "CFG-SPIINPROT-UBX",
	KeySpiInProtNMEA:      "CFG-SPIINPROT-NMEA",
	KeySpiInProtRTCM2X:    "CFG-SPIINPROT-RTCM2X",
	KeySpiInProtRTCM3X:    "CFG-SPIINPROT-RTCM3X",
	KeyUart1OutProtUBX:    "CFG-UART1OUTPROT-UBX",
	KeyUart1OutProtNMEA:   "CFG-UART1OUTPROT-NMEA",
	KeyUart1OutProtRTCM3X: "CFG-UART1OUTPROT-RTCM3X",
	KeyUart2OutProtUBX:    "CFG-UART2OUTPROT-UBX",
	KeyUart2OutProtNMEA:   "CFG-UART2OUTPROT-NMEA",
	KeyUart2OutProtRTCM3X: "CFG-UART2OUTPROT-RTCM3X",
	KeyI2COutProtUBX:      "CFG-I2COUTPROT-UBX",
	KeyI2COutProtNMEA:     "CFG-I2COUTPROT-NMEA",
	KeyI2COutProtRTCM3X:   "CFG-I2COUTPROT-RTCM3X",
	KeyUsbOutProtUBX:      "CFG-USBOUTPROT-UBX",
	KeyUsbOutProtNMEA:     "CFG-USBOUTPROT-NMEA",
	KeyUsbOutProtRTCM3X:   "CFG-USBOUTPROT-RTCM3X",
	KeySpiOutProtUBX:      "CFG-SPIOUTPROT-UBX",
	KeySpiOutProtNMEA:     "CFG-SPIOUTPROT-NMEA",
	KeySpiOutProtRTCM3X:   "CFG-SPIOUTPROT-RTCM3X",
	KeyNavspgDynmodel:     "CFG-NAVSPG-DYNMODEL",
	KeyNavspgFixmode:      "CFG-NAVSPG-FIXMODE",
	KeyNavspgUTCStandard:  "CFG-NAVSPG-UTCSTANDARD",
	KeyPMOperateMode:      "CFG-PM-OPERATEMODE",
	KeyItfmEnable:         "CFG-ITFM-ENABLE",
	KeySignalGPSEna:       "CFG-SIGNAL-GPS_ENA",
	KeySignalSBASEna:      "CFG-SIGNAL-SBAS_ENA",
	KeySignalGalEna:       "CFG-SIGNAL-GAL_ENA",
	KeySignalBdsEna:       "CFG-SIGNAL-BDS_ENA",
	KeySignalQzssEna:      "CFG-SIGNAL-QZSS_ENA",
	KeySignalGloEna:       "CFG-SIGNAL-GLO_ENA",
	KeySignalNavICEna:     "CFG-SIGNAL-NAVIC_ENA",
	KeySignalGPSL1CAEna:   "CFG-SIGNAL-GPS_L1CA_ENA",
	KeySignalGPSL2CEna:    "CFG-SIGNAL-GPS_L2C_ENA",
	KeySignalGPSL5Ena:     "CFG-SIGNAL-GPS_L5_ENA",
	KeySignalSBASL1Ena:    "CFG-SIGNAL-SBAS_L1CA_ENA",
	KeySignalGalE1Ena:     "CFG-SIGNAL-GAL_E1_ENA",
	KeySignalBdsB1Ena:     "CFG-SIGNAL-BDS_B1_ENA",
	KeySignalQzssL1Ena:    "CFG-SIGNAL-QZSS_L1CA_ENA",
	KeySignalGloL1Ena:     "CFG-SIGNAL-GLO_L1_ENA",
	KeySbasPrnScanMask:    "CFG-SBAS-PRNSCANMASK",
	KeyInfmsgUBXI2C:       "CFG-INFMSG-UBX_I2C",
	KeyInfmsgUBXUart1:     "CFG-INFMSG-UBX_UART1",
	KeyInfmsgUBXUart2:     "CFG-INFMSG-UBX_UART2",
	KeyInfmsgUBXUsb:       "CFG-INFMSG-UBX_USB",
	KeyInfmsgUBXSpi:       "CFG-INFMSG-UBX_SPI",
	KeyInfmsgNMEAI2C:      "CFG-INFMSG-NMEA_I2C",
	KeyInfmsgNMEAUart1:    "CFG-INFMSG-NMEA_UART1",
	KeyInfmsgNMEAUart2:    "CFG-INFMSG-NMEA_UART2",
	KeyInfmsgNMEAUsb:      "CFG-INFMSG-NMEA_USB",
	KeyInfmsgNMEASpi:      "CFG-INFMSG-NMEA_SPI",
	KeyNMEAProtVer:        "CFG-NMEA-PROTVER",
}

var keysByName = make(map[string]Key)

var msgOutPorts = [...]string{"I2C", "UART1", "UART2", "USB", "SPI"}

func init() {
	for _, entry := range msgOutKeys {
		for port, suffix := range msgOutPorts {
			keyNames[entry.base+Key(port)] = "CFG-MSGOUT-" + entry.name + "_" + suffix
		}
	}
	for k, name := range keyNames {
		keysByName[name] = k
	}
}

// KeyByName returns the key KeyName names.
func KeyByName(name string) (Key, bool) {
	k, ok := keysByName[name]
	return k, ok
}

// KeyName returns the u-blox name of a key, or its value in hexadecimal when
// the key is not in the database.
func KeyName(k Key) string {
	if n, ok := keyNames[k]; ok {
		return n
	}
	return fmt.Sprintf("0x%08X", uint32(k))
}
