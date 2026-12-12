package gpsd

import (
	"time"

	"samuelks.com/gps"
)

type TPV struct {
	Class       string         `json:"class"`
	Device      string         `json:"device"`
	Mode        gps.FixMode    `json:"mode"`
	Status      *gps.FixStatus `json:"status"`
	Time        *time.Time     `json:"time"`
	LeapSeconds *int           `json:"leapseconds"`
	Lat         *float64       `json:"lat"`
	Lon         *float64       `json:"lon"`
	AltHAE      *float64       `json:"altHAE"`
	AltMSL      *float64       `json:"altMSL"`
	Alt         *float64       `json:"alt"`
	Speed       *float64       `json:"speed"`
	Climb       *float64       `json:"climb"`
	Track       *float64       `json:"track"`
	MagTrack    *float64       `json:"magtrack"`
	MagVar      *float64       `json:"magvar"`
	VelN        *float64       `json:"velN"`
	VelE        *float64       `json:"velE"`
	VelD        *float64       `json:"velD"`
	ECEFx       *float64       `json:"ecefx"`
	ECEFy       *float64       `json:"ecefy"`
	ECEFz       *float64       `json:"ecefz"`
	ECEFvx      *float64       `json:"ecefvx"`
	ECEFvy      *float64       `json:"ecefvy"`
	ECEFvz      *float64       `json:"ecefvz"`
	ECEFpAcc    *float64       `json:"ecefpAcc"`
	ECEFvAcc    *float64       `json:"ecefvAcc"`
	EPT         *float64       `json:"ept"`
	EPX         *float64       `json:"epx"`
	EPY         *float64       `json:"epy"`
	EPV         *float64       `json:"epv"`
	EPH         *float64       `json:"eph"`
	EPS         *float64       `json:"eps"`
	EPC         *float64       `json:"epc"`
	EPD         *float64       `json:"epd"`
	Sep         *float64       `json:"sep"`
	GeoidSep    *float64       `json:"geoidSep"`
	Datum       *string        `json:"datum"`
	Depth       *float64       `json:"depth"`
	DGPSAge     *float64       `json:"dgpsAge"`
	DGPSSta     *int           `json:"dgpsSta"`
	Jam         *int           `json:"jam"`
	Temp        *float64       `json:"temp"`
	ClockBias   *float64       `json:"clockbias"`
	ClockDrift  *float64       `json:"clockdrift"`
	Ant         *int           `json:"ant"`
	AntPwr      *int           `json:"antPwr"`
	WAngleM     *float64       `json:"wanglem"`
	WAngleR     *float64       `json:"wangler"`
	WAngleT     *float64       `json:"wanglet"`
	WSpeedR     *float64       `json:"wspeedr"`
	WSpeedT     *float64       `json:"wspeedt"`
	WTemp       *float64       `json:"wtemp"`
	RelN        *float64       `json:"relN"`
	RelE        *float64       `json:"relE"`
	RelD        *float64       `json:"relD"`
}

type Satellite struct {
	PRN    int      `json:"PRN"`
	Az     *float64 `json:"az"`
	El     *float64 `json:"el"`
	SS     *float64 `json:"ss"`
	Used   bool     `json:"used"`
	GnssID *int     `json:"gnssid"`
	SvID   *int     `json:"svid"`
	SigID  *int     `json:"sigid"`
	FreqID *int     `json:"freqid"`
	Health *int     `json:"health"`
}

type Sky struct {
	Class      string      `json:"class"`
	Device     string      `json:"device"`
	Time       *time.Time  `json:"time"`
	XDop       *float64    `json:"xdop"`
	YDop       *float64    `json:"ydop"`
	VDop       *float64    `json:"vdop"`
	TDop       *float64    `json:"tdop"`
	HDop       *float64    `json:"hdop"`
	PDop       *float64    `json:"pdop"`
	GDop       *float64    `json:"gdop"`
	NSat       *int        `json:"nSat"`
	USat       *int        `json:"uSat"`
	Satellites []Satellite `json:"satellites"`
}

type GST struct {
	Class  string     `json:"class"`
	Device string     `json:"device"`
	Time   *time.Time `json:"time"`
	RMS    *float64   `json:"rms"`
	Major  *float64   `json:"major"`
	Minor  *float64   `json:"minor"`
	Orient *float64   `json:"orient"`
	Lat    *float64   `json:"lat"`
	Lon    *float64   `json:"lon"`
	Alt    *float64   `json:"alt"`
	VE     *float64   `json:"ve"`
	VN     *float64   `json:"vn"`
	VU     *float64   `json:"vu"`
}

type attFields struct {
	Device   string     `json:"device"`
	Time     *time.Time `json:"time"`
	TimeTag  *string    `json:"timeTag"`
	Heading  *float64   `json:"heading"`
	MagSt    *string    `json:"mag_st"`
	MHeading *float64   `json:"mheading"`
	Pitch    *float64   `json:"pitch"`
	PitchSt  *string    `json:"pitch_st"`
	Yaw      *float64   `json:"yaw"`
	YawSt    *string    `json:"yaw_st"`
	Roll     *float64   `json:"roll"`
	RollSt   *string    `json:"roll_st"`
	ROT      *float64   `json:"rot"`
	Dip      *float64   `json:"dip"`
	MagLen   *float64   `json:"mag_len"`
	MagX     *float64   `json:"mag_x"`
	MagY     *float64   `json:"mag_y"`
	MagZ     *float64   `json:"mag_z"`
	AccLen   *float64   `json:"acc_len"`
	AccX     *float64   `json:"acc_x"`
	AccY     *float64   `json:"acc_y"`
	AccZ     *float64   `json:"acc_z"`
	GyroX    *float64   `json:"gyro_x"`
	GyroY    *float64   `json:"gyro_y"`
	GyroZ    *float64   `json:"gyro_z"`
	Depth    *float64   `json:"depth"`
	Temp     *float64   `json:"temp"`
}

type Att struct {
	Class string `json:"class"`
	attFields
}

type IMU struct {
	Class string `json:"class"`
	attFields
}

type timingFields struct {
	Device    string  `json:"device"`
	RealSec   float64 `json:"real_sec"`
	RealNSec  float64 `json:"real_nsec"`
	ClockSec  float64 `json:"clock_sec"`
	ClockNSec float64 `json:"clock_nsec"`
}

type Toff struct {
	Class string `json:"class"`
	timingFields
}

type PPS struct {
	Class string `json:"class"`
	timingFields
	Precision float64  `json:"precision"`
	SHM       string   `json:"shm"`
	QErr      *float64 `json:"qErr"`
}

type Osc struct {
	Class       string  `json:"class"`
	Device      string  `json:"device"`
	Running     bool    `json:"running"`
	Reference   bool    `json:"reference"`
	Disciplined bool    `json:"disciplined"`
	Delta       float64 `json:"delta"`
}

type Version struct {
	Class      string `json:"class"`
	Release    string `json:"release"`
	Rev        string `json:"rev"`
	ProtoMajor int    `json:"proto_major"`
	ProtoMinor int    `json:"proto_minor"`
	Remote     string `json:"remote"`
}

// DeviceInfo is a DEVICE report.
type DeviceInfo struct {
	Class     string     `json:"class"`
	Path      string     `json:"path"`
	Activated *time.Time `json:"activated"`
	Driver    string     `json:"driver"`
	Subtype   string     `json:"subtype"`
	Subtype1  string     `json:"subtype1"`
	SerNum    string     `json:"sernum"`
	BPS       *int       `json:"bps"`
	Parity    string     `json:"parity"`
	StopBits  *int       `json:"stopbits"`
	Native    *int       `json:"native"`
	Cycle     *float64   `json:"cycle"`
	MinCycle  *float64   `json:"mincycle"`
	Flags     *int       `json:"flags"`
	ReadOnly  *bool      `json:"readonly"`
}

type Devices struct {
	Class   string       `json:"class"`
	Devices []DeviceInfo `json:"devices"`
	Remote  string       `json:"remote"`
}

type Watch struct {
	Class   string `json:"class"`
	Enable  *bool  `json:"enable"`
	JSON    *bool  `json:"json"`
	NMEA    *bool  `json:"nmea"`
	Raw     *int   `json:"raw"`
	Scaled  *bool  `json:"scaled"`
	Split24 *bool  `json:"split24"`
	PPS     *bool  `json:"pps"`
	Device  string `json:"device"`
	Remote  string `json:"remote"`
}

// ErrorReport is an ERROR report, sent in response to a bad command.
type ErrorReport struct {
	Class   string `json:"class"`
	Message string `json:"message"`
}

func (e *ErrorReport) Error() string {
	return "gpsd: " + e.Message
}

type Poll struct {
	Class  string     `json:"class"`
	Time   *time.Time `json:"time"`
	Active int        `json:"active"`
	TPV    []TPV      `json:"tpv"`
	Sky    []Sky      `json:"sky"`
}
