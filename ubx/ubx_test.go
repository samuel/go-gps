package ubx

import (
	"bytes"
	"encoding/hex"
	"math"
	"reflect"
	"testing"
	"time"

	"samuelks.com/gps/stream"
)

// mustAppend frames msg and fails the test if it will not encode.
func mustAppend(t testing.TB, msg Message) []byte {
	t.Helper()
	b, err := Append(nil, msg)
	if err != nil {
		t.Fatalf("Append %T: %v", msg, err)
	}
	return b
}

// frameToMessage runs a payload through the framer, the way a receiver port
// would deliver it.
func frameToMessage(t testing.TB, frame []byte) Message {
	t.Helper()
	frames := stream.NewReader(bytes.NewReader(frame))
	f, err := frames.Next()
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	cls, id, payload := f.UBX()
	msg, err := Decode(cls, id, payload)
	if err != nil {
		t.Fatalf("Decode %02X %02X: %v", cls, id, err)
	}
	return msg
}

// roundTrip marshals msg, decodes the frame, and compares the result.
func roundTrip(t testing.TB, msg Message) Message {
	t.Helper()
	got := frameToMessage(t, mustAppend(t, msg))
	if !reflect.DeepEqual(msg, got) {
		t.Errorf("round trip changed %T:\n got %+v\nwant %+v", msg, got, msg)
	}
	return got
}

func hexFrame(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex: %v", err)
	}
	return b
}

// Golden frames captured from receivers, cross-checked against the gpsd
// reference decoder's expected output for the same captures.

// A MAX-M8 receiver with GLONASS tracking, 2D fix, GPS week rollover date.
const goldenNavPvt = "b56201075c00b02fa412e707061c0e340c67610000006e1000000200e603cffe68162744242129250300f6f00200986f00009b0b010009000000edffffff0000000015000000889f0c0277020000793522000f2700005c40562f0000000000000000478b"

func TestGoldenNavPvt(t *testing.T) {
	msg := frameToMessage(t, hexFrame(t, goldenNavPvt))
	m, ok := msg.(*NavPvt)
	if !ok {
		t.Fatalf("decoded %T, want *NavPvt", msg)
	}
	want := NavPvt{
		ITOW: 312750000,
		Year: 2023, Month: 6, Day: 28, Hour: 14, Min: 52, Sec: 12,
		Valid: 0x67, TAcc: 97, Nano: 4206,
		FixType: Fix2D, Flags: 0, Flags2: 0xE6, NumSV: 3,
		Lon: 375979727, Lat: 556024871,
		Height: 206121, HMSL: 192758, HAcc: 28568, VAcc: 68507,
		VelN: 9, VelE: -19, VelD: 0, GSpeed: 21, HeadMot: 34381704,
		SAcc: 631, HeadAcc: 2241913,
		PDOP: 9999, Flags3: 0, HeadVeh: 0, MagDec: 0, MagAcc: 0,
	}
	if *m != want {
		t.Errorf("NavPvt = %+v, want %+v", *m, want)
	}
	if got, want := m.Valid, PVTValidDate|PVTValidTime|PVTValidFullyResolved; got&want != want {
		t.Errorf("Valid = %#x, missing %#x", got, want)
	}
	for _, tc := range [...]struct {
		name string
		got  float64
		want float64
	}{
		{"lat", float64(m.Lat) / 1e7, 55.6024871},
		{"lon", float64(m.Lon) / 1e7, 37.5979727},
		{"altMSL", float64(m.HMSL) / 1000, 192.758},
		{"speed", float64(m.GSpeed) / 1000, 0.021},
		{"track", float64(m.HeadMot) / 1e5, 343.81704},
		{"eph", float64(m.HAcc) / 1000, 28.568},
	} {
		if math.Abs(tc.got-tc.want) > 1e-6 {
			t.Errorf("%s = %f, want %f", tc.name, tc.got, tc.want)
		}
	}
	if got, want := Time(m.Year, m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Nano),
		time.Date(2023, 6, 28, 14, 52, 12, 4206, time.UTC); !got.Equal(want) {
		t.Errorf("Time = %v, want %v", got, want)
	}
	// The reserved bytes at 80..83 carry garbage in the capture; encoding
	// zeroes them. Everything else must survive an encode-decode cycle.
	frame := mustAppend(t, msg)
	var again NavPvt
	if err := again.UnmarshalBinary(frame[6 : len(frame)-2]); err != nil {
		t.Fatal(err)
	}
	if again != want {
		t.Errorf("re-decode = %+v, want %+v", again, want)
	}
}

func TestGoldenNavDop(t *testing.T) {
	frame := hexFrame(t, "b56201041200c82ba4120f270f270f2764000f270f270f276861")
	m, ok := frameToMessage(t, frame).(*NavDop)
	if !ok {
		t.Fatal("not a NavDop")
	}
	want := NavDop{ITOW: 312749000, GDOP: 9999, PDOP: 9999, TDOP: 9999, VDOP: 100, HDOP: 9999, NDOP: 9999, EDOP: 9999}
	if *m != want {
		t.Errorf("NavDop = %+v, want %+v", *m, want)
	}
	if got := mustAppend(t, m); !bytes.Equal(got, frame) {
		t.Errorf("re-encoded frame = % X, want % X", got, frame)
	}
}

func TestGoldenNavSat(t *testing.T) {
	frame := hexFrame(t, "b5620135a0019024a20d01220000000400083d01000010120000000500135500000011190000000900005f01000011120000000b00022200000010120000000c000474000000101200000010000e29010000111200000012262bb00015001e19000000140d102f0000001412000000191623790000001c190000001a1c2b2a01dbff1c190000001c142edd002b001c190000001d29453700ebff1e190000001f19340701c9ff1c1900000178001dd400000001070000017b2120a10000001319000001880022ba00000011120000020300093f01000010120000020500070f01000011120000020a1414c200000014120000020c202ab4000000151200000218183a2c019fff1c190000021900062b01000010120000021a00142900000011120000021f214375004e001f1900000221193c520017001c190000060500064201000011120000060600081300000011120000060c14128e0022001c190000060d1d419300e1ff1e190000060e15313e01efff1c190000060f000041010000101200000616121726000000141900000617244e2e002a001d1900000618222ad700d1ff1d1900005848")
	m, ok := frameToMessage(t, frame).(*NavSat)
	if !ok {
		t.Fatal("not a NavSat")
	}
	if m.ITOW != 228730000 || m.Version != 1 || len(m.Sats) != 34 {
		t.Fatalf("header = %+v, %d satellites", *m, len(m.Sats))
	}
	wantFirst := []Sat{
		{GNSSID: GNSSIDGPS, SVID: 4, Elev: 8, Azim: 317, Flags: 0x1210},
		{GNSSID: GNSSIDGPS, SVID: 5, Elev: 19, Azim: 85, Flags: 0x1911},
		{GNSSID: GNSSIDGPS, SVID: 9, Azim: 351, Flags: 0x1211},
		{GNSSID: GNSSIDGPS, SVID: 11, Elev: 2, Azim: 34, Flags: 0x1210},
	}
	if !reflect.DeepEqual(m.Sats[:4], wantFirst) {
		t.Errorf("first satellites = %+v, want %+v", m.Sats[:4], wantFirst)
	}
	sat5 := m.Sats[1]
	if sat5.Flags&SatQualityMask != 1 || sat5.Flags&SatUsed != 0 || sat5.Flags&SatHealthMask != 0x10 {
		t.Errorf("satellite 5 flags %#x: quality %d used %t health %#x",
			sat5.Flags, sat5.Flags&SatQualityMask, sat5.Flags&SatUsed != 0, sat5.Flags&SatHealthMask)
	}
	if got := mustAppend(t, m); !bytes.Equal(got, frame) {
		t.Errorf("re-encoded frame is %d bytes, want %d", len(got), len(frame))
	}
}

func TestGoldenNavStatus(t *testing.T) {
	frame := hexFrame(t, "b562010310000f14fa04039f0000844600000ee61700ac84")
	m, ok := frameToMessage(t, frame).(*NavStatus)
	if !ok {
		t.Fatal("not a NavStatus")
	}
	want := NavStatus{ITOW: 83497999, GPSFix: Fix3D, Flags: 0x9F, FixStat: 0, Flags2: 0, TTFF: 18052, MSSS: 1566222}
	if *m != want {
		t.Errorf("NavStatus = %+v, want %+v", *m, want)
	}
	if m.Flags&StatFixOK == 0 || m.Flags&StatDiffSoln == 0 || m.Flags&StatWKNSet == 0 {
		t.Errorf("Flags %#x missing fix/diff/week bits", m.Flags)
	}
	if got := mustAppend(t, m); !bytes.Equal(got, frame) {
		t.Errorf("re-encoded frame = % X, want % X", got, frame)
	}
}

func TestGoldenNavTimeUTC(t *testing.T) {
	frame := hexFrame(t, "b562012114000f14fa04060000005bbaf0ffd7070c17170b1807a398")
	m, ok := frameToMessage(t, frame).(*NavTimeUTC)
	if !ok {
		t.Fatal("not a NavTimeUTC")
	}
	want := NavTimeUTC{
		ITOW: 83497999, TAcc: 6, Nano: -1000869,
		Year: 2007, Month: 12, Day: 23, Hour: 23, Min: 11, Sec: 24,
		Valid: UTCValidTOW | UTCValidWKN | UTCValidUTC,
	}
	if *m != want {
		t.Errorf("NavTimeUTC = %+v, want %+v", *m, want)
	}
	// The negative nanoseconds borrow from the seconds the way time.Date
	// normalizes: 23:11:24 - 1.000869 ms.
	gotTime := Time(m.Year, m.Month, m.Day, m.Hour, m.Min, m.Sec, m.Nano)
	if wantTime := time.Date(2007, 12, 23, 23, 11, 23, 998999131, time.UTC); !gotTime.Equal(wantTime) {
		t.Errorf("Time = %v, want %v", gotTime, wantTime)
	}
	if got := mustAppend(t, m); !bytes.Equal(got, frame) {
		t.Errorf("re-encoded frame = % X, want % X", got, frame)
	}
}

func TestTime(t *testing.T) {
	if got := Time(0, 0, 0, 0, 0, 0, 0); !got.IsZero() {
		t.Errorf("Time(0, ...) = %v, want the zero time", got)
	}
	if got, want := Time(2026, 12, 31, 23, 59, 60, 500000000),
		time.Date(2026, 12, 31, 23, 59, 60, 500000000, time.UTC); !got.Equal(want) {
		t.Errorf("leap second = %v, want %v", got, want)
	}
}

// The MON-VER poll from the u-blox protocol specification.
func TestMonVerPoll(t *testing.T) {
	frame, err := Append(nil, Poll(&MonVer{}))
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{0xB5, 0x62, 0x0A, 0x04, 0x00, 0x00, 0x0E, 0x34}; !bytes.Equal(frame, want) {
		t.Errorf("MON-VER poll = % X, want % X", frame, want)
	}
}

// The strings a u-blox 7 reports at startup, from a captured receiver.
func TestMonVer(t *testing.T) {
	want := &MonVer{
		SW: "ROM CORE 1.00 (59842)",
		HW: "00070000",
		Extensions: []string{
			"PROTVER 14.00",
			"ANTSUPERV=AC SD PDoS SR",
			"ANTSTATUS=OK",
		},
	}
	roundTrip(t, want)
}

func TestAck(t *testing.T) {
	// An ACK-ACK for a CFG-CFG save.
	frame, err := stream.AppendUBX(nil, ClassACK, MsgAckAck, []byte{ClassCFG, MsgCfgCfg})
	if err != nil {
		t.Fatal(err)
	}
	msg := frameToMessage(t, frame)
	m, ok := msg.(*AckAck)
	if !ok {
		t.Fatalf("decoded %T, want *AckAck", msg)
	}
	if m.ClsID != ClassCFG || m.MsgID != MsgCfgCfg {
		t.Errorf("ACK-ACK = %02X %02X", m.ClsID, m.MsgID)
	}
	roundTrip(t, m)

	// u-blox-protocol clones answer a MON-VER poll with an ACK-NAK.
	nak, err := stream.AppendUBX(nil, ClassACK, MsgAckNak, []byte{ClassMON, MsgMonVer})
	if err != nil {
		t.Fatal(err)
	}
	msg = frameToMessage(t, nak)
	if n, ok := msg.(*AckNak); !ok {
		t.Fatalf("decoded %T, want *AckNak", msg)
	} else {
		roundTrip(t, n)
		if n.ClsID != ClassMON || n.MsgID != MsgMonVer {
			t.Errorf("ACK-NAK = %02X %02X", n.ClsID, n.MsgID)
		}
	}
}

func TestInf(t *testing.T) {
	want := &Inf{Level: MsgInfNotice, Text: "ANTENNA OPEN"}
	roundTrip(t, want)
	if got := frameToMessage(t, mustAppend(t, want)).(*Inf); got.ID() != MsgInfNotice {
		t.Errorf("Inf ID = %02X, want %02X", got.ID(), MsgInfNotice)
	}
}

func TestCfgMsgForms(t *testing.T) {
	// Poll: what rate is RMC on?
	poll := &CfgMsg{MsgClass: ClassNMEA, MsgID: MsgNmeaRMC}
	roundTrip(t, poll)
	if got, err := poll.MarshalBinary(); err != nil || len(got) != 2 {
		t.Errorf("poll payload = % X, %v", got, err)
	}

	// Generation 6 form: one rate for every port.
	gen6 := &CfgMsg{MsgClass: ClassNMEA, MsgID: MsgNmeaRMC, Rates: []byte{1}}
	roundTrip(t, gen6)
	got, err := gen6.MarshalBinary()
	if err != nil || !bytes.Equal(got, []byte{0xF0, 0x04, 1}) {
		t.Errorf("gen 6 payload = % X, %v", got, err)
	}

	// Generation 8 form: one rate per port.
	gen8 := &CfgMsg{MsgClass: ClassNMEA, MsgID: MsgNmeaRMC, Rates: []byte{1, 1, 0, 1, 0, 0}}
	roundTrip(t, gen8)
	got, err = gen8.MarshalBinary()
	if err != nil || len(got) != 8 || got[3] != 1 || got[4] != 0 {
		t.Errorf("gen 8 payload = % X, %v", got, err)
	}

	// A poll response for every NMEA sentence gpsd turns off.
	for _, id := range []byte{MsgNmeaGGA, MsgNmeaGLL, MsgNmeaGSA, MsgNmeaGSV, MsgNmeaRMC, MsgNmeaVTG} {
		m := &CfgMsg{MsgClass: ClassNMEA, MsgID: id}
		if got := frameToMessage(t, mustAppend(t, m)).(*CfgMsg); !reflect.DeepEqual(m, got) {
			t.Errorf("CFG-MSG %02X round trip = %+v", id, got)
		}
	}

	bad := &CfgMsg{Rates: []byte{1, 2}}
	if _, err := bad.MarshalBinary(); err == nil {
		t.Error("CFG-MSG accepted 2 rates")
	}
}

// Restoring a receiver another owner left UBX-only: point UART1 at 9600 8N1
// with NMEA and UBX both coming out.
func TestCfgPrtForms(t *testing.T) {
	poll := &CfgPrt{PortID: PortUART1}
	roundTrip(t, poll)
	if got, err := poll.MarshalBinary(); err != nil || !bytes.Equal(got, []byte{PortUART1}) {
		t.Errorf("poll payload = % X, %v", got, err)
	}

	want := &CfgPrt{
		PortID:   PortUART1,
		Mode:     UARTMode8N1,
		Baud:     9600,
		InProto:  ProtoUBX | ProtoNMEA,
		OutProto: ProtoUBX | ProtoNMEA,
	}
	roundTrip(t, want)
	got, err := want.MarshalBinary()
	if err != nil || len(got) != 20 {
		t.Fatalf("set payload = % X, %v", got, err)
	}
	if u32(got, 8) != 9600 || u16(got, 12) != ProtoUBX|ProtoNMEA {
		t.Errorf("set payload = % X", got)
	}

	// Mode bits: 7..6 character length, 11..9 parity (000 even, 001 odd,
	// 10x none), bit 4 set for compatibility.
	for _, tc := range []struct {
		name string
		mode uint32
		want uint32
	}{
		{"8N1", UARTMode8N1, 0b11<<6 | 0b100<<9 | 1<<4},
		{"8E1", UARTMode8E1, 0b11<<6 | 0b000<<9 | 1<<4},
		{"8O1", UARTMode8O1, 0b11<<6 | 0b001<<9 | 1<<4},
	} {
		if tc.mode != tc.want {
			t.Errorf("UARTMode%s = %#04x, want %#04x", tc.name, tc.mode, tc.want)
		}
	}
}

func TestCfgRate(t *testing.T) {
	want := &CfgRate{MeasRate: 1000, NavRate: 1, TimeRef: TimeRefUTC}
	roundTrip(t, want)
}

func TestCfgCfgForms(t *testing.T) {
	if CfgAll != 0x61F {
		t.Errorf("CfgAll = %#x, want %#x", CfgAll, 0x61F)
	}

	// Generation 6 form, the 12-byte load of every section.
	load := &CfgCfg{LoadMask: CfgAll}
	roundTrip(t, load)
	got, err := load.MarshalBinary()
	if err != nil || len(got) != 12 || u32(got, 8) != CfgAll {
		t.Errorf("load payload = % X, %v", got, err)
	}

	// Generation 8 form saves to BBR and flash.
	save := &CfgCfg{SaveMask: CfgAll, DeviceMask: DevBBR | DevFlash}
	roundTrip(t, save)
	got, err = save.MarshalBinary()
	if err != nil || len(got) != 13 || got[12] != DevBBR|DevFlash {
		t.Errorf("save payload = % X, %v", got, err)
	}
}

func TestCfgRst(t *testing.T) {
	cold := &CfgRst{NavBBRMask: BBRCold, ResetMode: ResetSoftwareGNSS}
	roundTrip(t, cold)
	got, err := cold.MarshalBinary()
	if err != nil || len(got) != 4 || u16(got, 0) != 0xFFFF {
		t.Errorf("cold start payload = % X, %v", got, err)
	}
	hot := &CfgRst{NavBBRMask: BBRHot, ResetMode: ResetSoftware}
	roundTrip(t, hot)
}

func TestCfgNav5(t *testing.T) {
	want := &CfgNav5{
		Mask: Nav5Dyn, DynModel: DynAirborne1G, FixMode: NavFixAuto,
		MinElev: 5, PDOP: 250, TDOP: 250, PAcc: 100, TAcc: 300,
	}
	roundTrip(t, want)
	got, err := want.MarshalBinary()
	if err != nil || len(got) != 36 {
		t.Fatalf("payload len = %d, %v", len(got), err)
	}
	if got[2] != DynAirborne1G || got[3] != NavFixAuto || u16(got, 14) != 250 {
		t.Errorf("payload = % X", got)
	}
}

// The GPS and SBAS blocks of a generation 6 receiver's GNSS configuration.
func TestCfgGnss(t *testing.T) {
	want := &CfgGnss{
		NumTrkChUse: 0xFF,
		Blocks: []GnssBlock{
			{GNSSID: GNSSIDGPS, ResTrkCh: 0x08, MaxTrkCh: 0x10, Flags: GnssEnable | GnssSigL1},
			{GNSSID: GNSSIDSBAS, ResTrkCh: 0x01, MaxTrkCh: 0x03, Flags: GnssEnable | GnssSigL1},
		},
	}
	roundTrip(t, want)
	got, err := want.MarshalBinary()
	if err != nil || len(got) != 20 {
		t.Fatalf("payload = % X, %v", got, err)
	}
	if u32(got, 8) != 0x00010001 {
		t.Errorf("GPS flags = %#x", u32(got, 8))
	}
}

func TestRxmPMReqForms(t *testing.T) {
	// The backup request ubxtool sends: duration 0, flags 0x02.
	short := &RxmPMReq{Duration: 0, Flags: PMReqBackup}
	roundTrip(t, short)
	got, err := short.MarshalBinary()
	if want := []byte{0, 0, 0, 0, 0x02, 0, 0, 0}; err != nil || !bytes.Equal(got, want) {
		t.Errorf("8-byte form = % X, %v, want % X", got, err, want)
	}
	long := &RxmPMReq{Duration: 10_000, Flags: PMReqBackup, Wakeup: PMReqWakeupUartRx}
	roundTrip(t, long)
	got, err = long.MarshalBinary()
	if err != nil || len(got) != 16 || got[0] != 0 || u32(got, 12) != 0x08 {
		t.Errorf("16-byte form = % X, %v", got, err)
	}

	// A duration-only request, which generation 6 receivers accept.
	var m RxmPMReq
	if err := m.UnmarshalBinary([]byte{0x10, 0x27, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if m.Duration != 10000 || m.Flags != 0 || m.Wakeup != 0 {
		t.Errorf("4-byte form = %+v", m)
	}
}

func TestCfgValset(t *testing.T) {
	want := &CfgValset{
		Layers: LayerRAM | LayerBBR,
		Items: []Item{
			{Key: KeyRateMeas, Value: 1000},
			{Key: KeyUart1Baudrate, Value: 115200},
			{Key: KeySignalGPSEna, Value: 1},
			{Key: KeySbasPrnScanMask, Value: 0x0000000000010102},
		},
	}
	roundTrip(t, want)
	got, err := want.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4+6+8+5+12 {
		t.Errorf("payload len = %d", len(got))
	}
	// Version, layers, transaction, reserved.
	if got[0] != 0 || got[1] != LayerRAM|LayerBBR || got[2] != TransactionNone {
		t.Errorf("header = % X", got[:4])
	}

	if _, err := (&CfgValset{Items: []Item{{Key: Key(0x60310001), Value: 1}}}).MarshalBinary(); err == nil {
		t.Error("VALSET accepted a key with an unknown size code")
	}
}

func TestCfgValgetForms(t *testing.T) {
	request := &CfgValget{Layer: ValGetRAM, Keys: []Key{KeyRateMeas, KeyRateNav}}
	roundTrip(t, request)
	got, err := request.MarshalBinary()
	if err != nil || len(got) != 12 || got[0] != 0 {
		t.Errorf("request = % X, %v", got, err)
	}

	response := &CfgValget{
		Layer: ValGetRAM,
		Items: []Item{
			{Key: KeyRateMeas, Value: 1000},
			{Key: KeyUart1Baudrate, Value: 9600},
		},
	}
	roundTrip(t, response)
	got, err = response.MarshalBinary()
	if err != nil || got[0] != 1 {
		t.Errorf("response = % X, %v", got, err)
	}

	bad := &CfgValget{Keys: []Key{KeyRateMeas}, Items: []Item{{Key: KeyRateNav, Value: 1}}}
	if _, err := bad.MarshalBinary(); err == nil {
		t.Error("VALGET accepted both keys and items")
	}
}

func TestCfgValdel(t *testing.T) {
	want := &CfgValdel{Layers: LayerRAM, Keys: []Key{KeyItfmEnable, KeyPMOperateMode}}
	roundTrip(t, want)
}

func TestKeys(t *testing.T) {
	for _, tc := range [...]struct {
		key  Key
		size int
	}{
		{KeyRateMeas, 2},
		{KeyRateNav, 2},
		{KeyUart1Baudrate, 4},
		{KeyUart1Stopbits, 1},
		{KeySignalGPSEna, 1},
		{KeySbasPrnScanMask, 8},
		{Key(0x60310001), 0},
		{Key(0x70510001), 0},
	} {
		if got := tc.key.Size(); got != tc.size {
			t.Errorf("Key(%#08X).Size() = %d, want %d", uint32(tc.key), got, tc.size)
		}
	}
	for _, tc := range [...]struct {
		cls, id byte
		port    int
		want    Key
	}{
		{ClassNAV, MsgNavPvt, PortUART1, 0x20910007},
		{ClassNAV, MsgNavPvt, PortUSB, 0x20910009},
		{ClassNAV, MsgNavSat, PortUART1, 0x20910016},
		{ClassNMEA, MsgNmeaGGA, PortUSB, 0x209100BD},
		{ClassNMEA, MsgNmeaRMC, PortUART1, 0x209100AC},
		{ClassNMEA, MsgNmeaTXT, PortUART1, 0},
		{ClassNAV, MsgNavPvt, 5, 0},
		{ClassNAV, MsgNavPvt, -1, 0},
	} {
		got, ok := KeyMsgOut(tc.cls, tc.id, tc.port)
		if tc.want == 0 {
			if ok {
				t.Errorf("KeyMsgOut(%02X, %02X, %d) = %#08X, want none", tc.cls, tc.id, tc.port, uint32(got))
			}
			continue
		}
		if !ok || got != tc.want {
			t.Errorf("KeyMsgOut(%02X, %02X, %d) = %#08X %t, want %#08X", tc.cls, tc.id, tc.port, uint32(got), ok, uint32(tc.want))
		}
	}
	if got, want := KeyName(KeyUart1Baudrate), "CFG-UART1-BAUDRATE"; got != want {
		t.Errorf("KeyName = %q, want %q", got, want)
	}
	if got, want := KeyName(mustKeyMsgOut(t, ClassNAV, MsgNavPvt, PortUART1)), "CFG-MSGOUT-UBX_NAV_PVT_UART1"; got != want {
		t.Errorf("KeyName = %q, want %q", got, want)
	}
	if got, want := KeyName(Key(0x00000001)), "0x00000001"; got != want {
		t.Errorf("KeyName = %q, want %q", got, want)
	}
}

func mustKeyMsgOut(t testing.TB, cls, id byte, port int) Key {
	t.Helper()
	k, ok := KeyMsgOut(cls, id, port)
	if !ok {
		t.Fatalf("no key for %02X %02X port %d", cls, id, port)
	}
	return k
}

func TestPoll(t *testing.T) {
	for _, tc := range [...]struct {
		msg     Message
		payload []byte
	}{
		{&MonVer{}, nil},
		{&NavPvt{}, nil},
		{&CfgRate{}, nil},
		{&CfgMsg{MsgClass: ClassNMEA, MsgID: MsgNmeaGGA}, []byte{ClassNMEA, MsgNmeaGGA}},
		{&CfgPrt{PortID: PortUART2}, []byte{PortUART2}},
	} {
		got := Poll(tc.msg)
		if got.ClsID != tc.msg.Class() || got.MsgID != tc.msg.ID() || !bytes.Equal(got.Payload, tc.payload) {
			t.Errorf("Poll(%T) = %02X %02X % X, want %02X %02X % X",
				tc.msg, got.ClsID, got.MsgID, got.Payload, tc.msg.Class(), tc.msg.ID(), tc.payload)
		}
	}
}

func TestRawUnknown(t *testing.T) {
	// RXM-RAWX, which this package does not model.
	frame, err := stream.AppendUBX(nil, 0x02, 0x15, []byte{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	msg := frameToMessage(t, frame)
	m, ok := msg.(*Raw)
	if !ok {
		t.Fatalf("decoded %T, want *Raw", msg)
	}
	if m.Class() != 0x02 || m.ID() != 0x15 || !bytes.Equal(m.Payload, []byte{1, 2, 3, 4}) {
		t.Errorf("Raw = %+v", m)
	}
}

func TestDecodeExtraBytes(t *testing.T) {
	// Receivers extend payloads across firmware versions; trailing bytes are
	// ignored, not rejected.
	var m NavDop
	if err := m.UnmarshalBinary(make([]byte, 19)); err != nil {
		t.Errorf("19-byte NAV-DOP: %v", err)
	}
}

func TestDecodeShortPayloads(t *testing.T) {
	// Through Decode, not just UnmarshalBinary.
	if _, err := Decode(ClassNAV, MsgNavPvt, make([]byte, 10)); err == nil {
		t.Error("Decode accepted a runt NAV-PVT")
	}
	for _, tc := range [...]struct {
		msg    Message
		length int
	}{
		{&AckAck{}, 1},
		{&NavDop{}, 17},
		{&NavPvt{}, 83},
		{&NavStatus{}, 15},
		{&NavTimeUTC{}, 19},
		{&CfgRate{}, 5},
		{&CfgRst{}, 3},
		{&CfgNav5{}, 35},
		{&CfgCfg{}, 11},
		{&CfgPrt{}, 0},
		{&MonVer{}, 39},
		{&NavSat{}, 7},
	} {
		if err := tc.msg.UnmarshalBinary(make([]byte, tc.length)); err == nil {
			t.Errorf("%T accepted a %d-byte payload", tc.msg, tc.length)
		}
	}
}

func TestCfgInf(t *testing.T) {
	poll := &CfgInf{ProtocolID: InfProtoNMEA}
	roundTrip(t, poll)
	if got := Poll(poll); !bytes.Equal(got.Payload, []byte{InfProtoNMEA}) {
		t.Errorf("poll payload = % X", got.Payload)
	}
	// Turning TXT sentences off on every port.
	off := &CfgInf{ProtocolID: InfProtoNMEA, Masks: make([]byte, 6)}
	roundTrip(t, off)
	got, err := off.MarshalBinary()
	if want := []byte{1, 0, 0, 0, 0, 0, 0, 0, 0, 0}; err != nil || !bytes.Equal(got, want) {
		t.Errorf("payload = % X, %v, want % X", got, err, want)
	}
	if _, err := (&CfgInf{Masks: []byte{1}}).MarshalBinary(); err == nil {
		t.Error("CFG-INF accepted one mask")
	}
}

func TestCfgRxm(t *testing.T) {
	m := &CfgRxm{LPMode: RxmPowerSave}
	roundTrip(t, m)
	if got, _ := m.MarshalBinary(); !bytes.Equal(got, []byte{8, 1}) {
		t.Errorf("payload = % X", got)
	}
}

func TestCfgItfm(t *testing.T) {
	m := &CfgItfm{Config: ItfmDefaultConfig | ItfmEnable, Config2: ItfmDefaultConfig2}
	roundTrip(t, m)
	// The bytes common receiver setup code sends for generations 6 and 7.
	got, _ := m.MarshalBinary()
	if want := []byte{0xF3, 0xAC, 0x62, 0xAD, 0x1E, 0x03, 0x00, 0x00}; !bytes.Equal(got, want) {
		t.Errorf("payload = % X, want % X", got, want)
	}
}

func TestCfgNmeaForms(t *testing.T) {
	for _, m := range []*CfgNmea{
		{Form: 4, NMEAVersion: NMEAVersion23, Flags: 0x02},
		{Form: 12, NMEAVersion: NMEAVersion23, GNSSToFilter: 0x10, MainTalkerID: 1},
		{Form: 20, NMEAVersion: NMEAVersion41, NumSV: 12, BdsTalkerID: [2]byte{'G', 'B'}},
	} {
		roundTrip(t, m)
		got, err := m.MarshalBinary()
		if err != nil || len(got) != m.Form || got[1] != m.NMEAVersion {
			t.Errorf("form %d payload = % X, %v", m.Form, got, err)
		}
		if m.Form == 20 && got[11] != 1 {
			t.Errorf("form 20 version = %d, want 1", got[11])
		}
	}
	if got, _ := (&CfgNmea{}).MarshalBinary(); len(got) != 20 {
		t.Errorf("zero form encodes %d bytes, want 20", len(got))
	}
	if _, err := (&CfgNmea{Form: 8}).MarshalBinary(); err == nil {
		t.Error("CFG-NMEA accepted an 8-byte form")
	}
}

func TestNames(t *testing.T) {
	if got := MessageName(ClassNAV, MsgNavPvt); got != "NAV-PVT" {
		t.Errorf("MessageName = %q", got)
	}
	if got := MessageName(0x02, 0x15); got != "02-15" {
		t.Errorf("MessageName = %q", got)
	}
	if cls, id, ok := MessageByName("NMEA-GSV"); !ok || cls != ClassNMEA || id != MsgNmeaGSV {
		t.Errorf("MessageByName = %02X %02X %v", cls, id, ok)
	}
	if k, ok := KeyByName("CFG-MSGOUT-NMEA_ID_GGA_USB"); !ok || k != mustKeyMsgOut(t, ClassNMEA, MsgNmeaGGA, PortUSB) {
		t.Errorf("KeyByName = %v, %v", k, ok)
	}
	if _, ok := KeyByName("CFG-NOPE"); ok {
		t.Error("KeyByName found an unknown name")
	}
}
