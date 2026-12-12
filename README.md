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
| `samuelks.com/gps/serial` | Open serial ports, list likely GNSS ports, detect the baud rate |
| `samuelks.com/gps/stream` | Split a byte stream into NMEA, UBX and RTCM3 frames; encode frames |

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

The receiver reads through `stream.Reader`, so UBX or RTCM3 binary data on the same port is
skipped cleanly. It groups each epoch's sentences (RMC, GGA, GNS, GLL, GSA, VTG, GST, ZDA) into one
`Fix` and multi-part GSV sentences into one `SkyView`. It learns which sentence ends the receiver's
output cycle, so fixes are delivered as soon as an epoch is complete. `WithRawEvents` also delivers
every parsed sentence and every binary frame (`stream.Frame`).

If the connection is writable (a serial port is), `Send` writes a command sentence such as
`r.Send(ctx, "PMTK220,1000")`, and `WriteFrame` writes any encoded frame, while reading continues.

### Finding the port and baud rate

```go
ports, err := serial.Ports() // u-blox receivers first, then common USB-serial bridges
...
port, err := serial.Open(ports[0].Path)
rate, err := serial.DetectBaud(ctx, port) // leaves the port at the detected rate
```

`DetectBaud` tries `serial.CommonBaudRates` and accepts the first rate that yields a frame with a
valid checksum.

## Frames

`stream.Reader` returns checksum-verified frames from any `io.Reader`. Bytes that are not part of a
valid frame are skipped one at a time and counted, so a corrupt frame never hides the next one.
`stream.AppendNMEA`, `AppendUBX` and `AppendRTCM3` build frames, and `stream.Writer` sends whole
frames from concurrent goroutines without interleaving.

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
  and satellite summaries; `-raw` also prints protocol messages, `-baud 0` detects the rate, and
  `-list` lists serial ports.
- `go run ./cmd/gpsdcli -addr localhost:2947` shows position and satellites from gpsd.

## License

MIT
