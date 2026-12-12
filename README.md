# gps

Go library for GPS receivers, either directly over a serial port (NMEA 0183) or through
[gpsd](https://gpsd.io). Pure Go, no cgo; builds for Linux, macOS and Windows.

```
go get samuelks.com/gps
```

## Packages

| Package | Purpose |
| --- | --- |
| `samuelks.com/gps` | Shared model: `Fix`, `SkyView`, `Satellite`, events, and the `Source` interface |
| `samuelks.com/gps/nmea` | NMEA receiver over any `io.ReadCloser`, assembling sentences into fixes |
| `samuelks.com/gps/gpsd` | gpsd JSON client |
| `samuelks.com/gps/serial` | Open a serial port for a receiver |

Both `nmea.Receiver` and `gpsd.Client` implement `gps.Source`, so code written against the
interface works with either.

## Data model

Units are degrees, meters, meters per second and UTC. Floating-point fields the source did not
report are `NaN`; `Fix.HasPosition` reports whether a fix has a usable latitude and longitude.
Estimated errors (`EPX`, `EPY`, `EPH`, `EPV`) are at 95% confidence.

Satellites are identified by constellation and number within it (`Satellite.System`,
`Satellite.SVID`), using u-blox/gpsd numbering regardless of the source.

## Events

```go
for {
	ev, err := src.Next(ctx)
	if err != nil {
		return err // gps.ErrClosed after Close, io.EOF when the device or server went away
	}
	switch e := ev.(type) {
	case gps.FixEvent: // one per epoch, including epochs without a fix
	case gps.SkyEvent: // satellites in view
	case gps.RawEvent: // protocol message: a go-nmea Sentence or a gpsd report
	}
}
```

Events are buffered (16 by default, `WithBuffer` to change). When the reader falls behind, the
oldest are dropped and counted in `Stats().Dropped`. `Fix()` and `Sky()` return the latest state at
any time, and `gps.WaitFix` blocks until a fix with a position arrives.

## Serial (NMEA)

```go
port, err := serial.Open("/dev/ttyUSB0", serial.WithBaud(9600))
if err != nil {
	return err
}
r := nmea.New(port)
defer r.Close()

fix, err := gps.WaitFix(ctx, r)
```

The receiver groups each epoch's sentences (RMC, GGA, GNS, GLL, GSA, VTG, GST, ZDA) into one
`Fix` and multi-part GSV sentences into one `SkyView`. It learns which sentence ends the receiver's
output cycle, so fixes are delivered as soon as an epoch is complete. `WithRawEvents` also delivers
every parsed sentence.

## gpsd

```go
c, err := gpsd.Dial(ctx, gpsd.DefaultAddr,
	gpsd.WithReconnect(time.Second, 30*time.Second))
if err != nil {
	return err
}
defer c.Close()
```

TPV and SKY reports become `FixEvent` and `SkyEvent`; other reports (DEVICE, PPS, ...) arrive as
`RawEvent`. Options select a device (`WithDevice`) and ask gpsd for NMEA (`WithNMEA`), raw data
(`WithRawData`) or PPS reports (`WithPPS`). `Poll` and `Devices` send a request and wait for the
reply.

## Tools

- `go run ./cmd/gpsmon -serial /dev/ttyUSB0 -baud 9600` or `-gpsd localhost:2947` prints fixes
  and satellite summaries; `-raw` also prints protocol messages.
- `go run ./cmd/gpsdcli -addr localhost:2947` shows position and satellites from gpsd.

## License

MIT
