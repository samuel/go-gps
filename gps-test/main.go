package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	"github.com/samuel/go-gps/gps"
)

func main() {
	flagDevice := flag.String("d", "/dev/ttyUSB0", "Path to serial device")
	flag.Parse()
	d, err := gps.OpenSerial(*flagDevice)
	if err != nil {
		log.Fatal(err)
	}

	gd := gps.New(d)
	//nolint:errcheck
	defer gd.Stop()

	stopCh := make(chan os.Signal, 1)
	signal.Notify(stopCh, os.Interrupt)

	gpsCh := gd.Chan()
	for {
		select {
		case s := <-gpsCh:
			fmt.Print(gps.SentenceToString(s))
		case <-stopCh:
			return
		}
	}
}
