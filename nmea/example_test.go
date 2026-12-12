package nmea_test

import (
	"context"
	"fmt"
	"io"
	"strings"

	"samuelks.com/gps"
	"samuelks.com/gps/nmea"
)

func Example() {
	// A serial port from samuelks.com/gps/serial works the same way.
	data := "$GPRMC,043256.00,A,3012.3456,N,14023.4567,W,10.0,90.0,111226,,,A*45\r\n" +
		"$GPGGA,043256.00,3012.3456,N,14023.4567,W,1,08,0.82,59.8,M,-25.4,M,,*50\r\n"
	r := nmea.New(io.NopCloser(strings.NewReader(data)))
	defer r.Close() //nolint:errcheck // Nothing useful to do with a close error here.

	for {
		ev, err := r.Next(context.Background())
		if err != nil {
			fmt.Println("stopped:", err)
			return
		}
		if fe, ok := ev.(gps.FixEvent); ok {
			f := fe.Fix
			fmt.Printf("%s %s %.4f %.4f %.1fm %.2fm/s\n", f.Time.Format("2006-01-02 15:04:05"), f.Mode, f.Lat, f.Lon, f.AltMSL, f.Speed)
		}
	}
	// Output:
	// 2026-12-11 04:32:56 3D 30.2058 -140.3909 59.8m 5.14m/s
	// stopped: EOF
}
