package gpsd_test

import (
	"context"
	"fmt"
	"time"

	"samuelks.com/gps"
	"samuelks.com/gps/gpsd"
)

func Example() {
	ctx := context.Background()
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := gpsd.Dial(dialCtx, gpsd.DefaultAddr, gpsd.WithReconnect(time.Second, 30*time.Second))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer c.Close() //nolint:errcheck // Nothing useful to do with a close error here.

	f, err := gps.WaitFix(ctx, c)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%.6f %.6f\n", f.Lat, f.Lon)
}
