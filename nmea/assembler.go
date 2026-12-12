package nmea

import (
	"math"
	"slices"
	"strconv"
	"time"

	gonmea "github.com/adrianmo/go-nmea"
	"samuelks.com/gps"
)

const (
	knotsToMPS = 1852.0 / 3600.0
	kphToMPS   = 1000.0 / 3600.0
	// sigmaTo95 scales a 1-sigma error to 95% confidence for a normal distribution.
	sigmaTo95 = 1.96
)

// sentenceKey identifies a sentence by type and its occurrence within an epoch, so a receiver that
// sends one GSA per constellation has distinct keys for each.
type sentenceKey struct {
	typ string
	n   int
}

type satKey struct {
	system gps.GNSS
	svid   int
}

// assembler combines the sentences of one measurement epoch into a fix and a sky view. Receivers
// send a burst of sentences per epoch with no end marker, so the assembler learns which sentence
// ends the burst: when an epoch starts, the last sentence of the previous one becomes the ender, and
// later epochs are emitted as soon as their ender arrives. Until then an epoch is emitted when the
// next one starts. Satellite views (GSV) are handled the same way using the last GSV group of a run.
type assembler struct {
	date    gonmea.Date // last date seen, applied to time-only sentences
	refYear int         // full year from ZDA, used for the century of two-digit years

	// Fix epoch.
	started   bool
	flushed   bool
	epochTime gonmea.Time
	seen      map[string]int
	last      sentenceKey
	ender     sentenceKey
	fix       gps.Fix
	gsaMode   gps.FixMode
	posValid  bool
	noFix     bool
	hasAlt    bool
	usedCur   map[satKey]bool
	usedPrev  map[satKey]bool

	// Sky view.
	inGSV      bool
	skyEmitted bool
	skySats    []gps.Satellite
	runGroups  map[string]bool
	lastGroup  string
	skyEnder   string
}

func newAssembler() *assembler {
	return &assembler{
		seen:      make(map[string]int),
		runGroups: make(map[string]bool),
	}
}

func isFixSentence(typ string) bool {
	switch typ {
	case gonmea.TypeRMC, gonmea.TypeGGA, gonmea.TypeGLL, gonmea.TypeGNS, gonmea.TypeGSA,
		gonmea.TypeVTG, gonmea.TypeZDA, TypeGST:
		return true
	}
	return false
}

// sentenceTime returns the UTC time-of-day carried by s, if its type has one. Time-bearing types
// appear once per epoch.
func sentenceTime(s gonmea.Sentence) (gonmea.Time, bool) {
	switch m := s.(type) {
	case gonmea.RMC:
		return m.Time, true
	case gonmea.GGA:
		return m.Time, true
	case gonmea.GLL:
		return m.Time, true
	case gonmea.GNS:
		return m.Time, true
	case gonmea.ZDA:
		return m.Time, true
	case GST:
		return m.Time, true
	}
	return gonmea.Time{}, false
}

// add processes one sentence received at now and returns any completed events.
func (a *assembler) add(s gonmea.Sentence, now time.Time) []gps.Event {
	var events []gps.Event
	if m, ok := s.(gonmea.GSV); ok {
		return a.addGSV(m)
	}
	if a.inGSV {
		events = a.endGSVRun(events)
	}

	typ := s.DataType()
	if !isFixSentence(typ) {
		return events
	}
	t, timed := sentenceTime(s)
	if a.started && timed {
		if a.seen[typ] > 0 || (t.Valid && a.epochTime.Valid && t != a.epochTime) {
			events = a.endEpoch(events)
		}
	}
	if !a.started {
		a.startEpoch(now)
	}
	if timed && t.Valid {
		a.epochTime = t
	}
	a.seen[typ]++
	key := sentenceKey{typ: typ, n: a.seen[typ]}
	a.apply(s)
	a.last = key
	if !a.flushed && key == a.ender {
		events = append(events, a.flush())
	}
	return events
}

// finish emits whatever is pending, for when the input ends.
func (a *assembler) finish() []gps.Event {
	var events []gps.Event
	if a.inGSV {
		events = a.endGSVRun(events)
	}
	if a.started && !a.flushed {
		events = append(events, a.flush())
	}
	return events
}

func (a *assembler) startEpoch(now time.Time) {
	a.started = true
	a.flushed = false
	a.epochTime = gonmea.Time{}
	clear(a.seen)
	a.fix = gps.NewFix()
	a.fix.Received = now
	a.gsaMode = gps.FixUnknown
	a.posValid = false
	a.noFix = false
	a.hasAlt = false
	a.usedCur = nil
}

func (a *assembler) endEpoch(events []gps.Event) []gps.Event {
	if !a.flushed {
		events = append(events, a.flush())
	}
	a.ender = a.last
	if a.usedCur != nil {
		a.usedPrev = a.usedCur
	}
	a.started = false
	return events
}

func (a *assembler) flush() gps.Event {
	a.flushed = true
	f := a.fix
	switch {
	case a.gsaMode != gps.FixUnknown:
		f.Mode = a.gsaMode
	case a.posValid && a.hasAlt:
		f.Mode = gps.Fix3D
	case a.posValid:
		f.Mode = gps.Fix2D
	case a.noFix:
		f.Mode = gps.FixNone
	}
	if f.Mode < gps.Fix2D {
		f.Lat, f.Lon = math.NaN(), math.NaN()
	}
	if f.Mode >= gps.Fix2D && f.Status == gps.StatusUnknown {
		f.Status = gps.StatusGPS
	}
	f.Time = gonmea.DateTime(a.refYear, a.date, a.epochTime)
	if !math.IsNaN(f.AltMSL) && !math.IsNaN(f.GeoidSep) {
		f.AltHAE = f.AltMSL + f.GeoidSep
	}
	if !math.IsNaN(f.EPX) && !math.IsNaN(f.EPY) {
		f.EPH = math.Hypot(f.EPX, f.EPY)
	}
	return gps.FixEvent{Fix: f}
}

// field returns the value of raw field i and whether it is present and non-empty.
func field(s gonmea.BaseSentence, i int) (string, bool) {
	if i >= len(s.Fields) || s.Fields[i] == "" {
		return "", false
	}
	return s.Fields[i], true
}

// floatField returns raw field i as a float, or NaN if it is empty or malformed.
func floatField(s gonmea.BaseSentence, i int) float64 {
	v, ok := field(s, i)
	if !ok {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

func setIfKnown(dst *float64, v float64) {
	if !math.IsNaN(v) {
		*dst = v
	}
}

var ggaStatus = map[string]gps.FixStatus{
	gonmea.GPS:  gps.StatusGPS,
	gonmea.DGPS: gps.StatusDGPS,
	gonmea.PPS:  gps.StatusPY,
	gonmea.RTK:  gps.StatusRTKFixed,
	gonmea.FRTK: gps.StatusRTKFloat,
	gonmea.EST:  gps.StatusDR,
}

var gnsStatus = map[string]gps.FixStatus{
	gonmea.AutonomousGNS:        gps.StatusGPS,
	gonmea.DifferentialGNS:      gps.StatusDGPS,
	gonmea.PreciseGNS:           gps.StatusPY,
	gonmea.RealTimeKinematicGNS: gps.StatusRTKFixed,
	gonmea.FloatRTKGNS:          gps.StatusRTKFloat,
	gonmea.EstimatedGNS:         gps.StatusDR,
	gonmea.SimulatorGNS:         gps.StatusSimulated,
}

func (a *assembler) setPosition(lat, lon float64) {
	a.posValid = true
	a.fix.Lat = lat
	a.fix.Lon = lon
}

func (a *assembler) apply(s gonmea.Sentence) {
	f := &a.fix
	switch m := s.(type) {
	case gonmea.RMC:
		if m.Date.Valid {
			a.date = m.Date
		}
		if m.Validity != gonmea.ValidRMC {
			a.noFix = true
			return
		}
		a.setPosition(m.Latitude, m.Longitude)
		if v := floatField(m.BaseSentence, 6); !math.IsNaN(v) {
			f.Speed = v * knotsToMPS
		}
		setIfKnown(&f.Track, floatField(m.BaseSentence, 7))
		if _, ok := field(m.BaseSentence, 9); ok {
			f.MagVar = m.Variation
		}
	case gonmea.GGA:
		status, ok := ggaStatus[m.FixQuality]
		if !ok {
			a.noFix = true
			return
		}
		a.setPosition(m.Latitude, m.Longitude)
		f.Status = status
		f.NumUsed = int(m.NumSatellites)
		setIfKnown(&f.HDOP, floatField(m.BaseSentence, 7))
		if v := floatField(m.BaseSentence, 8); !math.IsNaN(v) {
			f.AltMSL = v
			a.hasAlt = true
		}
		setIfKnown(&f.GeoidSep, floatField(m.BaseSentence, 10))
	case gonmea.GNS:
		status := gps.StatusUnknown
		for _, c := range m.Mode {
			if st, ok := gnsStatus[c]; ok && st > status {
				status = st
			}
		}
		if status == gps.StatusUnknown {
			a.noFix = true
			return
		}
		a.setPosition(m.Latitude, m.Longitude)
		f.Status = status
		f.NumUsed = int(m.SVs)
		setIfKnown(&f.HDOP, floatField(m.BaseSentence, 7))
		if v := floatField(m.BaseSentence, 8); !math.IsNaN(v) {
			f.AltMSL = v
			a.hasAlt = true
		}
		setIfKnown(&f.GeoidSep, floatField(m.BaseSentence, 9))
	case gonmea.GLL:
		if m.Validity != gonmea.ValidGLL {
			a.noFix = true
			return
		}
		a.setPosition(m.Latitude, m.Longitude)
	case gonmea.GSA:
		var mode gps.FixMode
		switch m.FixType {
		case gonmea.FixNone:
			mode = gps.FixNone
		case gonmea.Fix2D:
			mode = gps.Fix2D
		case gonmea.Fix3D:
			mode = gps.Fix3D
		}
		a.gsaMode = max(a.gsaMode, mode)
		setIfKnown(&f.PDOP, floatField(m.BaseSentence, 14))
		setIfKnown(&f.HDOP, floatField(m.BaseSentence, 15))
		setIfKnown(&f.VDOP, floatField(m.BaseSentence, 16))
		talker := m.TalkerID()
		if t, ok := systemTalkers[m.SystemID]; ok {
			talker = t
		}
		for _, sv := range m.SV {
			prn, err := strconv.Atoi(sv)
			if err != nil {
				continue
			}
			sys, id := satelliteID(talker, prn)
			if a.usedCur == nil {
				a.usedCur = make(map[satKey]bool)
			}
			a.usedCur[satKey{sys, id}] = true
		}
	case gonmea.VTG:
		if math.IsNaN(f.Track) {
			setIfKnown(&f.Track, floatField(m.BaseSentence, 0))
		}
		if v := floatField(m.BaseSentence, 6); !math.IsNaN(v) && math.IsNaN(f.Speed) {
			f.Speed = v * kphToMPS
		}
	case gonmea.ZDA:
		if m.Year > 0 {
			a.refYear = int(m.Year)
			a.date = gonmea.Date{Valid: true, DD: int(m.Day), MM: int(m.Month), YY: int(m.Year % 100)}
		}
	case GST:
		if m.LatDeviation.Valid {
			f.EPY = m.LatDeviation.Value * sigmaTo95
		}
		if m.LonDeviation.Valid {
			f.EPX = m.LonDeviation.Value * sigmaTo95
		}
		if m.AltDeviation.Valid {
			f.EPV = m.AltDeviation.Value * sigmaTo95
		}
	}
}

func (a *assembler) addGSV(m gonmea.GSV) []gps.Event {
	var events []gps.Event
	group := m.TalkerID() + "/" + strconv.FormatInt(m.SignalID, 10)
	if a.inGSV && m.MessageNumber == 1 && a.runGroups[group] {
		// The same group started again with nothing in between: a new epoch.
		events = a.endGSVRun(events)
	}
	if !a.inGSV {
		a.inGSV = true
		a.skyEmitted = false
		a.skySats = nil
		clear(a.runGroups)
	}
	a.runGroups[group] = true
	a.lastGroup = group

	for i, info := range m.Info {
		base := 3 + 4*i
		if _, ok := field(m.BaseSentence, base); !ok {
			continue
		}
		sys, id := satelliteID(m.TalkerID(), int(info.SVPRNNumber))
		a.skySats = append(a.skySats, gps.Satellite{
			System:    sys,
			SVID:      id,
			Elevation: floatField(m.BaseSentence, base+1),
			Azimuth:   floatField(m.BaseSentence, base+2),
			SNR:       floatField(m.BaseSentence, base+3),
			Signal:    int(m.SignalID),
		})
	}

	if m.MessageNumber == m.TotalMessages && group == a.skyEnder && !a.skyEmitted {
		events = append(events, a.emitSky())
	}
	return events
}

func (a *assembler) endGSVRun(events []gps.Event) []gps.Event {
	a.inGSV = false
	a.skyEnder = a.lastGroup
	if !a.skyEmitted {
		events = append(events, a.emitSky())
	}
	return events
}

func (a *assembler) emitSky() gps.Event {
	a.skyEmitted = true
	used := a.usedCur
	if used == nil {
		used = a.usedPrev
	}
	sats := slices.Clone(a.skySats)
	for i := range sats {
		sats[i].Used = used[satKey{sats[i].System, sats[i].SVID}]
	}
	return gps.SkyEvent{Sky: gps.SkyView{
		Time:       gonmea.DateTime(a.refYear, a.date, a.epochTime),
		Satellites: sats,
	}}
}

// Assembler parses NMEA sentences and groups them into fixes and satellite views the way Receiver
// does, for callers that read the connection themselves, such as a receiver that mixes NMEA with
// a binary protocol. It is not safe for concurrent use.
type Assembler struct {
	parser gonmea.SentenceParser
	asm    *assembler
}

// NewAssembler returns an Assembler with no epoch in progress.
func NewAssembler() *Assembler {
	return &Assembler{
		parser: gonmea.SentenceParser{
			CustomParsers: map[string]gonmea.ParserFunc{TypeGST: parseGST},
		},
		asm: newAssembler(),
	}
}

// Parse parses one sentence without its line terminator, including the GST type go-nmea lacks.
func (a *Assembler) Parse(line string) (gonmea.Sentence, error) {
	return a.parser.Parse(line)
}

// Add processes a sentence received at now and returns the events it completes.
func (a *Assembler) Add(s gonmea.Sentence, now time.Time) []gps.Event {
	return a.asm.add(s, now)
}

// Finish returns the pending epoch's events, for when the input ends.
func (a *Assembler) Finish() []gps.Event {
	return a.asm.finish()
}
