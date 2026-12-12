package ubx

import (
	"bytes"
	"encoding/hex"
	"testing"
	"time"
)

func TestNavRelPosNEDForms(t *testing.T) {
	v1 := &NavRelPosNED{
		Version: 1, RefStationID: 7, ITOW: 1000, RelPosN: -150, RelPosE: 230, RelPosD: 5,
		RelPosLength: 275, Heading: 12345678, RelPosHPN: -3, RelPosHPE: 4, RelPosHPD: -1, RelPosHPLen: 2,
		AccN: 11, AccE: 12, AccD: 13, AccLength: 14, AccHeading: 15,
		Flags: RelPosGNSSFixOK | RelPosValid | 2<<3 | RelPosHeadingValid,
	}
	roundTrip(t, v1)
	b, _ := v1.MarshalBinary()
	if len(b) != 64 || b[0] != 1 || u32(b, 24) != 12345678 || int8(b[35]) != 2 || u32(b, 52) != 15 || u32(b, 60) != v1.Flags {
		t.Errorf("version 1 payload = % X", b)
	}
	if v1.CarrierSolution() != 2 {
		t.Errorf("CarrierSolution = %d", v1.CarrierSolution())
	}
	if n := v1.North(); n < -1.5004 || n > -1.5002 {
		t.Errorf("North = %v", n)
	}

	v0 := &NavRelPosNED{RefStationID: 3, ITOW: 2000, RelPosN: 1, RelPosE: 2, RelPosD: 3,
		RelPosHPN: 4, RelPosHPE: 5, RelPosHPD: 6, AccN: 7, AccE: 8, AccD: 9, Flags: RelPosDiffSoln}
	roundTrip(t, v0)
	b, _ = v0.MarshalBinary()
	if len(b) != 40 || b[20] != 4 || u32(b, 32) != 9 || u32(b, 36) != RelPosDiffSoln {
		t.Errorf("version 0 payload = % X", b)
	}

	if err := new(NavRelPosNED).UnmarshalBinary(append([]byte{1}, make([]byte, 50)...)); err == nil {
		t.Error("accepted a short version 1 payload")
	}
	if err := new(NavRelPosNED).UnmarshalBinary(nil); err == nil {
		t.Error("accepted an empty payload")
	}
}

func TestTimTp(t *testing.T) {
	m := &TimTp{TowMS: 345600000, TowSubMS: 1 << 31, QErr: -1234, Week: 2400, Flags: TimTpTimeBaseUTC | TimTpUTCAvailable, RefInfo: 0x30}
	roundTrip(t, m)
	b, _ := m.MarshalBinary()
	want := []byte{0x00, 0x70, 0x99, 0x14, 0, 0, 0, 0x80, 0x2E, 0xFB, 0xFF, 0xFF, 0x60, 0x09, 0x03, 0x30}
	if !bytes.Equal(b, want) {
		t.Errorf("payload = % X, want % X", b, want)
	}
}

func TestHnr(t *testing.T) {
	pvt := &HnrPvt{ITOW: 1, Year: 2026, Month: 12, Day: 12, Hour: 1, Min: 2, Sec: 3, Valid: PVTValidDate | PVTValidTime,
		Nano: -5, GPSFix: Fix3D, Flags: HNRFlagsGNSSFixOK | HNRFlagsHeadVehValid, Lon: -1403908873, Lat: 302057298,
		Height: 36900, HMSL: 62300, GSpeed: 5144, Speed: 5150, HeadMot: 9025000, HeadVeh: 9000000,
		HAcc: 500, VAcc: 800, SAcc: 100, HeadAcc: 200000}
	roundTrip(t, pvt)
	b, _ := pvt.MarshalBinary()
	if len(b) != 72 || b[16] != Fix3D || i32(b, 20) != pvt.Lon || i32(b, 48) != pvt.HeadVeh || u32(b, 64) != pvt.HeadAcc {
		t.Errorf("HNR-PVT payload = % X", b)
	}
	roundTrip(t, &HnrAtt{ITOW: 9, Version: 1, Roll: -100, Pitch: 200, Heading: 18000000, AccRoll: 1, AccPitch: 2, AccHeading: 3})
	cfg := &CfgHnr{Rate: 30}
	roundTrip(t, cfg)
	if b, _ := cfg.MarshalBinary(); !bytes.Equal(b, []byte{30, 0, 0, 0}) {
		t.Errorf("CFG-HNR payload = % X", b)
	}
}

func TestEsf(t *testing.T) {
	ins := &EsfIns{Bitfield0: 1 | ESFInsZAngRateValid | ESFInsXAccelValid, ITOW: 5, ZAngRate: -1500, XAccel: 981}
	roundTrip(t, ins)

	st := &EsfStatus{ITOW: 77, Version: 2, FusionMode: FusionActive, Sensors: []EsfSensor{
		{Status1: 5 | 0x40 | 0x80, Status2: 3, Freq: 100},
		{Status1: 11, Status2: 1, Freq: 10, Faults: 1},
	}}
	roundTrip(t, st)
	if s := st.Sensors[0]; s.Type() != 5 || !s.Used() || !s.Ready() || s.Calibration() != 3 {
		t.Errorf("sensor = %+v", s)
	}
	if err := new(EsfStatus).UnmarshalBinary(append(make([]byte, 15), 3)); err == nil {
		t.Error("ESF-STATUS accepted missing sensor blocks")
	}

	tag := uint32(123456)
	meas := &EsfMeas{TimeTag: 42, Flags: 1, Provider: 0, CalibTTag: &tag, Data: []EsfMeasData{
		{Type: 11, Value: -8388608}, {Type: 12, Value: 8388607}, {Type: 5, Value: -1},
	}}
	roundTrip(t, meas)
	b, _ := meas.MarshalBinary()
	if len(b) != 24 || u16(b, 4) != 1|1<<3|3<<11 || u32(b, 8) != 11<<24|0x800000 || u32(b, 20) != tag {
		t.Errorf("ESF-MEAS payload = % X", b)
	}
	var short EsfMeas
	if err := short.UnmarshalBinary(b[:20]); err == nil {
		t.Error("ESF-MEAS accepted a payload without its calibration time tag")
	}
	if _, err := (&EsfMeas{Data: make([]EsfMeasData, 32)}).MarshalBinary(); err == nil {
		t.Error("ESF-MEAS accepted 32 measurements")
	}
}

func TestSensorDecode(t *testing.T) {
	for _, msg := range []Message{&NavRelPosNED{Version: 1}, &TimTp{}, &HnrPvt{}, &HnrAtt{}, &CfgHnr{}, &EsfIns{}, &EsfStatus{}, &EsfMeas{}} {
		b, err := msg.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(msg.Class(), msg.ID(), b)
		if err != nil {
			t.Fatalf("%T: %v", msg, err)
		}
		if _, raw := got.(*Raw); raw {
			t.Errorf("%T decoded to Raw", msg)
		}
		if MessageName(msg.Class(), msg.ID()) == "" {
			t.Errorf("%T has no name", msg)
		}
	}
}

// Frames from real receivers and reference implementations.
func TestGoldenWireFrames(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  Message
		want string
	}{
		// u-blox protocol description example: poll UART1 settings.
		{"CFG-PRT poll", Poll(&CfgPrt{PortID: PortUART1}), "b5620600010001" + "0822"},
		// libloragw lgw_gps_enable: NAV-TIMEGPS on UART1 and UART2.
		{"CFG-MSG NAV-TIMEGPS", &CfgMsg{MsgClass: ClassNAV, MsgID: MsgNavTimeGPS, Rates: []uint8{0, 1, 1, 0, 0, 0}}, "b56206010800012000010100000032" + "94"},
	} {
		if got := hex.EncodeToString(mustAppend(t, tc.msg)); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestGoldenNavTimeGPS(t *testing.T) {
	// RAK2245 (u-blox MAX-7Q), 2026-12-12 17:07:54 UTC.
	m, ok := frameToMessage(t, hexFrame(t, "b5620120100060809322547d0300900912070800000054b3")).(*NavTimeGPS)
	if !ok {
		t.Fatal("not a NavTimeGPS")
	}
	want := NavTimeGPS{ITOW: 580092000, FTOW: 228692, Week: 2448, LeapS: 18, Valid: 7, TAcc: 8}
	if *m != want {
		t.Errorf("NavTimeGPS = %+v, want %+v", *m, want)
	}
	utc, ok := m.UTC()
	if wantUTC := time.Date(2026, 12, 12, 17, 7, 54, 228692, time.UTC); !ok || !utc.Equal(wantUTC) {
		t.Errorf("UTC = %v, %v, want %v", utc, ok, wantUTC)
	}
	if d := m.GPSTime().Sub(utc); d != 18*time.Second {
		t.Errorf("GPS - UTC = %v", d)
	}
	roundTrip(t, m)
	m.Valid &^= TimeGPSValidLeapS
	if _, ok := m.UTC(); ok {
		t.Error("UTC valid without leap seconds")
	}
}
