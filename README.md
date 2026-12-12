# gps

Go library for reading GPS receivers, either directly over a serial port (NMEA 0183) or through
[gpsd](https://gpsd.io). Pure Go, no cgo; builds for Linux, macOS and Windows.

```
go get samuelks.com/gps
```

## Serial (NMEA)

```go
port, err := gps.OpenSerial("/dev/ttyUSB0", gps.DefaultBaudRate)
if err != nil {
	return err
}
d := gps.New(port)
defer d.Close()

for s := range d.Chan() {
	fmt.Println(s.DataType())
	st := d.State() // latest valid position
	fmt.Println(st.Latitude, st.Longitude, st.Speed)
}
if err := d.Err(); err != nil {
	return err // why reading stopped
}
```

`State` is updated from valid GGA, GLL and RMC sentences. Units are degrees, meters above mean sea
level, meters per second and degrees true. `State.Time` is the receiver's UTC time from RMC;
`State.UpdateTime` is the local time of the last update.

`Chan` holds the 8 most recent sentences; when the reader falls behind, the oldest are dropped. The
channel is closed when reading stops.

## gpsd

```go
c, err := gpsd.Dial(gpsd.DefaultAddr)
if err != nil {
	return err
}
defer c.Close()

for msg := range c.Chan() {
	switch m := msg.(type) {
	case *gpsd.TPV:
		// position, velocity, time
	case *gpsd.Sky:
		// satellites and DOP
	}
}
```

`TPV()` and `Sky()` return the latest reports. `Err()` reports why the connection ended.

## Tools

- `go run ./gps-test -d /dev/ttyUSB0 -b 9600` prints parsed NMEA sentences.
- `go run ./cmd/gpsdcli -addr localhost:2947` shows position and satellites from gpsd.

## License

MIT
