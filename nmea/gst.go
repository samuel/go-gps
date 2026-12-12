package nmea

import (
	gonmea "github.com/adrianmo/go-nmea"
)

// TypeGST is the GNSS pseudorange error statistics sentence.
const TypeGST = "GST"

// GST reports the receiver's error estimates. Deviations are 1-sigma, in meters.
type GST struct {
	gonmea.BaseSentence
	Time         gonmea.Time
	RMS          gonmea.Float64 // RMS of the pseudorange residuals
	SemiMajor    gonmea.Float64 // error ellipse semi-major axis
	SemiMinor    gonmea.Float64 // error ellipse semi-minor axis
	Orientation  gonmea.Float64 // error ellipse orientation, degrees from true north
	LatDeviation gonmea.Float64
	LonDeviation gonmea.Float64
	AltDeviation gonmea.Float64
}

func parseGST(s gonmea.BaseSentence) (gonmea.Sentence, error) {
	p := gonmea.NewParser(s)
	p.AssertType(TypeGST)
	m := GST{
		BaseSentence: s,
		Time:         p.Time(0, "time"),
		RMS:          p.NullFloat64(1, "rms"),
		SemiMajor:    p.NullFloat64(2, "semi-major"),
		SemiMinor:    p.NullFloat64(3, "semi-minor"),
		Orientation:  p.NullFloat64(4, "orientation"),
		LatDeviation: p.NullFloat64(5, "latitude deviation"),
		LonDeviation: p.NullFloat64(6, "longitude deviation"),
		AltDeviation: p.NullFloat64(7, "altitude deviation"),
	}
	return m, p.Err()
}
