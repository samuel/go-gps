package gps

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	nmea "github.com/adrianmo/go-nmea"
)

type Device struct {
	cn io.ReadWriteCloser
	br *bufio.Reader
	ch chan nmea.Sentence

	mu    sync.Mutex
	state State
}

type State struct {
	UpdateTime time.Time
	Latitude   float64
	Longitude  float64
	Altitude   float64
	Speed      float64
	Course     float64
}

func New(cn io.ReadWriteCloser) *Device {
	br := bufio.NewReader(cn)
	d := &Device{
		cn: cn,
		br: br,
		ch: make(chan nmea.Sentence, 8),
	}
	go d.readLoop()
	return d
}

func (d *Device) Stop() error {
	if err := d.cn.Close(); err != nil {
		return err
	}
	close(d.ch)
	return nil
}

func (d *Device) Chan() <-chan nmea.Sentence {
	return d.ch
}

func (d *Device) State() State {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state
}

func (d *Device) readLoop() {
	//nolint:errcheck
	defer d.cn.Close()
	for {
		line, err := d.br.ReadString('\n')
		if err != nil {
			log.Printf("Read failed: %s", err)
			return
		}
		line = strings.TrimSpace(line)
		s, err := nmea.Parse(line)
		if err != nil {
			log.Printf("Failed to parse %q: %s", line, err)
			continue
		}
		select {
		case d.ch <- s:
		default:
			// If the channel is full then remove the oldest item first. The insert then
			// should succeed since there should be no other writes.
			<-d.ch
			d.ch <- s
			switch s.DataType() {
			case nmea.TypeGGA: // Global positioning system (GPS) fix data
				m := s.(nmea.GGA)
				d.mu.Lock()
				d.state.UpdateTime = time.Now()
				d.state.Latitude = m.Latitude
				d.state.Longitude = m.Longitude
				d.state.Altitude = m.Altitude
				d.mu.Unlock()
			case nmea.TypeGLL:
				m := s.(nmea.GLL)
				d.mu.Lock()
				d.state.UpdateTime = time.Now()
				d.state.Latitude = m.Latitude
				d.state.Longitude = m.Longitude
				d.mu.Unlock()
			case nmea.TypeGSA: // GNSS DOP and active satellites
			case nmea.TypeGSV: // GNSS satellites in view
			case nmea.TypeRMC: // Recommended minimum specific GNSS data
				m := s.(nmea.RMC)
				d.mu.Lock()
				d.state.UpdateTime = time.Now()
				d.state.Latitude = m.Latitude
				d.state.Longitude = m.Longitude
				d.state.Speed = m.Speed
				d.state.Course = m.Course
				d.mu.Unlock()
			case nmea.TypeTXT:
			case nmea.TypeVTG: // VTG represents track & speed data.
			default:
				// fmt.Printf("%+#v\n", s)
			}
		}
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
