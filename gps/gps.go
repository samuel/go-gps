package gps

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	nmea "github.com/adrianmo/go-nmea"
)

const knotsToMPS = 1852.0 / 3600.0

// Device reads NMEA sentences from a GPS receiver and tracks the latest position.
type Device struct {
	cn        io.ReadWriteCloser
	br        *bufio.Reader
	ch        chan nmea.Sentence
	closeOnce sync.Once
	closeErr  error

	mu      sync.Mutex
	state   State
	err     error
	closing bool
}

// State is the latest valid position reported by the receiver.
type State struct {
	// UpdateTime is the local time the state was last updated.
	UpdateTime time.Time
	// Time is the UTC time reported by the receiver in the last RMC sentence.
	Time      time.Time
	Latitude  float64 // degrees
	Longitude float64 // degrees
	Altitude  float64 // meters above mean sea level
	Speed     float64 // meters per second over ground
	Course    float64 // degrees true
}

// New starts reading NMEA sentences from cn. The Device owns cn and closes it when reading stops.
func New(cn io.ReadWriteCloser) *Device {
	d := &Device{
		cn: cn,
		br: bufio.NewReader(cn),
		ch: make(chan nmea.Sentence, 8),
	}
	go d.readLoop()
	return d
}

// Close closes the underlying connection. The channel returned by Chan is closed once the read
// loop exits.
func (d *Device) Close() error {
	d.mu.Lock()
	d.closing = true
	d.mu.Unlock()
	return d.closeConn()
}

func (d *Device) closeConn() error {
	d.closeOnce.Do(func() {
		d.closeErr = d.cn.Close()
	})
	return d.closeErr
}

// Chan returns the parsed sentences. When the buffer is full the oldest sentence is dropped. The
// channel is closed when reading stops, after which Err reports why.
func (d *Device) Chan() <-chan nmea.Sentence {
	return d.ch
}

// Err returns the error that stopped reading, or nil if reading is ongoing or was stopped by Close.
func (d *Device) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.err
}

// State returns the latest valid position.
func (d *Device) State() State {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state
}

func (d *Device) readLoop() {
	defer close(d.ch)
	for {
		line, err := d.br.ReadString('\n')
		if err != nil {
			d.mu.Lock()
			if !d.closing {
				d.err = err
			}
			d.mu.Unlock()
			if err := d.closeConn(); err != nil {
				slog.Debug("Failed to close GPS connection", slog.Any("error", err))
			}
			return
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		s, err := nmea.Parse(line)
		if err != nil {
			slog.Debug("Failed to parse NMEA sentence", slog.String("line", line), slog.Any("error", err))
			continue
		}
		d.update(s)
		d.send(s)
	}
}

// send delivers s, dropping the oldest buffered sentence if the channel is full. It never blocks.
func (d *Device) send(s nmea.Sentence) {
	for {
		select {
		case d.ch <- s:
			return
		default:
		}
		select {
		case <-d.ch:
		default:
		}
	}
}

func (d *Device) update(s nmea.Sentence) {
	switch m := s.(type) {
	case nmea.GGA: // Global positioning system (GPS) fix data
		if m.FixQuality == nmea.Invalid {
			return
		}
		d.mu.Lock()
		d.state.UpdateTime = time.Now()
		d.state.Latitude = m.Latitude
		d.state.Longitude = m.Longitude
		d.state.Altitude = m.Altitude
		d.mu.Unlock()
	case nmea.GLL:
		if m.Validity != nmea.ValidGLL {
			return
		}
		d.mu.Lock()
		d.state.UpdateTime = time.Now()
		d.state.Latitude = m.Latitude
		d.state.Longitude = m.Longitude
		d.mu.Unlock()
	case nmea.RMC: // Recommended minimum specific GNSS data
		if m.Validity != nmea.ValidRMC {
			return
		}
		d.mu.Lock()
		d.state.UpdateTime = time.Now()
		if t := nmea.DateTime(0, m.Date, m.Time); !t.IsZero() {
			d.state.Time = t
		}
		d.state.Latitude = m.Latitude
		d.state.Longitude = m.Longitude
		d.state.Speed = m.Speed * knotsToMPS
		d.state.Course = m.Course
		d.mu.Unlock()
	}
}

func SentenceToString(s nmea.Sentence) string {
	switch s.DataType() {
	case nmea.TypeGGA: // Global positioning system (GPS) fix data
		m := s.(nmea.GGA)
		return fmt.Sprintf("GGA\n"+
			"\tTime: %s\n"+
			"\tLatitude: %f\n"+
			"\tLongitude: %f\n"+
			"\tFixQuality: %s\n"+
			"\tNumSatellites: %d\n"+
			"\tHDOP: %f\n"+
			"\tAltitude: %f\n"+
			"\tSeparation: %f\n"+
			"\tDGPSAge: %s\n"+
			"\tDGPSId: %s\n",
			m.Time, m.Latitude, m.Longitude, m.FixQuality, m.NumSatellites, m.HDOP,
			m.Altitude, m.Separation, m.DGPSAge, m.DGPSId)
	case nmea.TypeGLL:
		m := s.(nmea.GLL)
		return fmt.Sprintf("GLL\n"+
			"\tLatitude: %f\n"+
			"\tLongitude: %f\n"+
			"\tTime: %s\n"+
			"\tValidity: %s\n"+
			"\tFFAMode: %s\n",
			m.Latitude, m.Longitude, m.Time, m.Validity, m.FFAMode)
	case nmea.TypeGSA: // GNSS DOP and active satellites
		m := s.(nmea.GSA)
		return fmt.Sprintf("GSA\n"+
			"\tMode: %s\n"+
			"\tFixType: %s\n"+
			"\tSV: %v\n"+
			"\tPDOP: %f\n"+
			"\tHDOP: %f\n"+
			"\tVDOP: %f\n"+
			"\tSystemID: %d\n",
			m.Mode, m.FixType, m.SV, m.PDOP, m.HDOP, m.VDOP, m.SystemID)
	case nmea.TypeGSV: // GNSS satellites in view
		m := s.(nmea.GSV)
		return fmt.Sprintf("GSV\n"+
			"\tTotalMessages: %d\n"+
			"\tMessageNumber: %d\n"+
			"\tNumberSVsInView: %d\n"+
			"\tInfo: %v\n"+
			"\tSystemID: %d\n",
			m.TotalMessages, m.MessageNumber, m.NumberSVsInView, m.Info, m.SystemID)
	case nmea.TypeRMC: // Recommended minimum specific GNSS data
		m := s.(nmea.RMC)
		return fmt.Sprintf("RMC\n"+
			"\tTime: %s\n"+
			"\tValidity: %s\n"+
			"\tLatitude: %s / %s / %f\n"+
			"\tLongitude: %s / %s / %f\n"+
			"\tSpeed: %f\n"+
			"\tCourse: %f\n"+
			"\tDate: %s\n"+
			"\tVariation: %f\n",
			m.Time, m.Validity,
			nmea.FormatGPS(m.Latitude), nmea.FormatDMS(m.Latitude), m.Latitude,
			nmea.FormatGPS(m.Longitude), nmea.FormatDMS(m.Longitude), m.Longitude,
			m.Speed, m.Course, m.Date, m.Variation)
	case nmea.TypeTXT:
		m := s.(nmea.TXT)
		return fmt.Sprintf("TXT: total=%d num=%d id=%d : %s\n", m.TotalNumber, m.Number, m.ID, m.Message)
	case nmea.TypeVTG: // VTG represents track & speed data.
		m := s.(nmea.VTG)
		return fmt.Sprintf("VTG\n"+
			"\tTrueTrack: %f\n"+
			"\tMagneticTrack: %f\n"+
			"\tGroundSpeedKnots: %f\n"+
			"\tGroundSpeedKPH: %f\n"+
			"\tFFAMode: %s\n",
			m.TrueTrack, m.MagneticTrack, m.GroundSpeedKnots, m.GroundSpeedKPH, m.FFAMode)
	}
	return fmt.Sprintf("%+#v\n", s)
}
