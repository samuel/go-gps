# gps

[![Go Reference](https://pkg.go.dev/badge/samuelks.com/gps.svg)](https://pkg.go.dev/samuelks.com/gps)
[![CI](https://github.com/samuel/go-gps/actions/workflows/ci.yml/badge.svg)](https://github.com/samuel/go-gps/actions/workflows/ci.yml)

Go library for GNSS receivers: NMEA 0183 and u-blox UBX over a serial port, or through
[gpsd](https://gpsd.io). Includes receiver configuration, NTRIP/RTCM3 corrections, and session
record and replay. Pure Go, no cgo; builds for Linux, macOS and Windows on amd64 and ARM.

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
| `samuelks.com/gps/ubx` | u-blox binary protocol messages, encode and decode, no I/O |
| `samuelks.com/gps/ublox` | u-blox receiver: fixes from UBX or NMEA, requests, configuration |
| `samuelks.com/gps/mtk` | MediaTek PMTK commands: fix rate, sentence selection, baud, restarts |
| `samuelks.com/gps/ntrip` | NTRIP client: RTCM3 corrections from a caster to an RTK receiver |
| `samuelks.com/gps/record` | Record a serial or gpsd session to a file and replay it as a connection |

`nmea.Receiver`, `ublox.Receiver` and `gpsd.Client` implement `gps.Source`, so code written
against the interface works with any of them.

## Supported devices

| Device | Through | Tested on hardware |
| --- | --- | --- |
| Any NMEA 0183 receiver | `nmea.Receiver` over a serial port or any stream | Yes: the two receivers below |
| u-blox generation 6-8 (protocol 13-23) | `ublox.Receiver`, legacy CFG messages | Generation 7: MAX-7Q on a RAK2245 Pi HAT |
| u-blox generation 9-10 (protocol 27+) | `ublox.Receiver`, configuration keys | No; simulated only |
| u-blox-protocol clones | `ublox.Receiver`, NMEA fallback | Yes: the uConsole GPS module |
| MediaTek (PMTK) receivers | `nmea.Receiver` and `mtk` | No; simulated only |
| RTK receivers taking RTCM3 | `ntrip` into `nmea` or `ublox` receivers | No; against a fake caster |
| gpsd 3.x | `gpsd.Client` | Yes: gpsd 3.25 on the uConsole |

Serial ports open through `samuelks.com/serial` on Linux, macOS and Windows; port discovery ranks
u-blox receivers first, then common USB-serial bridges.

## Example

```go
port, err := serial.Open("/dev/ttyACM0", serial.WithBaud(9600))
if err != nil {
	return err
}
src := nmea.New(port) // or ublox.New(port), or gpsd.Dial(ctx, gpsd.DefaultAddr)
defer src.Close()

fix, err := gps.WaitFix(ctx, src)
if err != nil {
	return err
}
fmt.Printf("%.6f %.6f ±%.1f m at %s\n", fix.Lat, fix.Lon, fix.EPH, fix.Time)
```

## Data model

Units are degrees, meters, meters per second and UTC. Floating-point fields the source did not
report are `NaN`; `Fix.HasPosition` reports whether a fix has a usable latitude and longitude.
Estimated errors (`EPX`, `EPY`, `EPH`, `EPV`) are at 95% confidence.

Satellites are identified by constellation and number within it (`Satellite.System`,
`Satellite.SVID`), using u-blox/gpsd numbering regardless of the source.

| Field | Unit |
| --- | --- |
| `Lat`, `Lon`, `Track`, `MagVar` | degrees (north, east, true north; magnetic variation east) |
| `AltMSL`, `AltHAE`, `GeoidSep` | meters |
| `Speed`, `Climb` | meters per second |
| `EPX`, `EPY`, `EPH`, `EPV` | meters, 95% confidence |
| `HDOP`, `VDOP`, `PDOP` | unitless |
| `Time` | UTC; `Received` is the local clock when the epoch completed |
| `Satellite.Elevation`, `Azimuth` | degrees |
| `Satellite.SNR` | dB-Hz |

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
	case gps.TimeEvent: // PPS or time offset from gpsd, TIM-TP from u-blox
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
`Request` sends a sentence and waits for the first line a match function accepts.

`nmea.NewParser` is the go-nmea parser used throughout, extended with GST and the u-blox
proprietary `$PUBX,00` (position), `03` (satellites) and `04` (time) sentences; `PUBXRates` and
`PUBXPort` build the `$PUBX,40` and `$PUBX,41` commands.

### MediaTek receivers

`mtk.New(r)` sends PMTK commands through an `nmea.Receiver` and turns the `$PMTK001`
acknowledgement into an error: `SetRate`, `SetOutput` (sentence selection), `SetSBAS`, `SetGNSS`,
`Standby`, `Firmware`, and the unacknowledged `SetBaud` and `Restart`.

### NMEA output

`nmea.Writer` writes `FixEvent`s and `SkyEvent`s as RMC, GGA, VTG, GSA, ZDA and GSV, so any source
can feed software that reads NMEA. `gpsmon -serve :10110` serves its source this way over TCP, for
example to gpsd (`gpsd tcp://host:10110`).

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

## u-blox (UBX)

The `ubx` package encodes and decodes u-blox binary messages: `Decode` turns a verified payload
into a typed message (unknown ones become `Raw`), `Append` builds a frame, and `Poll` builds the
query for a message's current value. Where the protocol varies across receiver generations, every
form encodes and decodes — CFG-MSG sets one port's rate in 3 bytes or all ports' in 8, CFG-CFG
comes in 12- and 13-byte forms, NAV-PVT in 84- and 92-byte forms, CFG-NMEA in 4, 12 and 20. The generation
9/10 configuration key database (`CfgValset` and friends) covers the port, rate, signal and
message-rate keys, including `KeyMsgOut` for the per-port output rate of a message.

```go
// Ask a receiver for its firmware and hardware versions.
msg, err := ubx.Decode(cls, id, payload)
if ver, ok := msg.(*ubx.MonVer); ok {
	fmt.Println(ver.SW, ver.HW, ver.Extensions)
}
```

### Device control

`ublox.Receiver` reads a u-blox receiver (or a u-blox-protocol clone) and implements `gps.Source`.
Fixes come from NAV-PVT, with HDOP and VDOP from the same epoch's NAV-DOP, and satellite views
from NAV-SAT; while the receiver does not send those, its NMEA output is used instead.

```go
port, err := serial.Open("/dev/ttyACM0", serial.WithBaud(9600))
if err != nil {
	return err
}
r := ublox.New(port)
defer r.Close()

info, err := r.Identify(ctx) // MON-VER: generation, protocol version, firmware
if err != nil {
	return err
}
if err := r.SetMessageRate(ctx, ubx.ClassNAV, ubx.MsgNavPvt, 1); err != nil {
	return err
}
```

`Poll` asks for a message's current value and `Send` waits for a CFG message's ACK, returning
`ErrNAK`, `ErrNoResponse` (acknowledged without an answer) or `ErrTimeout`. Requests run one at
a time and ACKs are matched by the class and ID they carry. The configuration methods (`SetBaud`,
`SetRate`, `SetMessageRate`, `SetProtocols`, `SetDynamicModel`, `SetGNSS`, `SetPowerSave`,
`SetJammingDetection`, `SetNMEAVersion`, `SetTextLevels`) use configuration keys on generation 9
and later and legacy CFG messages otherwise, including on clones that reject MON-VER. Changes go
to the working configuration; `Save`, `Load` and `ResetToDefaults` manage the stored one, and
`Restart` does a hot, warm or cold GNSS restart. Two recipes: `RestoreNMEA` brings back standard
NMEA output on a receiver another program left silent (not saved), and `ApplyLowPowerPreset` sets
up a battery-powered tracker (saved).

The `ubx` package also covers dead reckoning (HNR-PVT, HNR-ATT, CFG-HNR, ESF-INS, ESF-STATUS,
ESF-MEAS), RTK moving base (NAV-RELPOSNED in both forms) and timing (TIM-TP). `ublox.Receiver`
turns a TIM-TP into a `TimeEvent` announcing the next pulse (on GPS time it needs the leap
seconds from NAV-TIMEGPS), `WithUBXEvents(&ubx.NavTimeGPS{})` delivers chosen UBX messages
alongside fixes without the NMEA sentences `WithRawEvents` adds, and `WriteFrame`
passes RTCM3 corrections to the receiver.

### Hardware tests

Run these on each rig after changing `ublox` or `ubx`; build with
`GOOS=linux GOARCH=arm64 CGO_ENABLED=0` for the uConsole and `GOOS=linux GOARCH=arm GOARM=7
CGO_ENABLED=0` for the RAK gateway, which also checks the no-cgo build.

- **u-blox 7** (RAK2245 Pi HAT on `ssh pi@rak-gateway`, MAX-7Q on `/dev/ttyAMA0`, 9600 8N1,
  protocol 14; also a USB u-blox 7 on `/dev/cu.usbmodem*`): `ubxtool info` reports generation 7;
  `ubxtool dump` lists port settings and CFG-MSG rates; `gpsmon -ublox` shows fixes from NMEA,
  then from NAV-PVT after `ubxtool set msg NAV-PVT 1`; `ubxtool baud 115200` and back. The
  RAK2245 is the timing reference of a LoRa gateway: a packet forwarder leaves NAV-TIMEGPS on
  UART1, and with NAV-DOP enabled the module sends it after NAV-PVT. CFG-NAV5, CFG-NMEA,
  CFG-RATE, CFG-ITFM, CFG-RXM, CFG-INF and CFG-GNSS round-trip; GPS with GLONASS is NAKed (one
  or the other on this generation), and NMEA 4.0 is ACKed but kept as 2.1, which
  `SetNMEAVersion` reports. PUBX,00/03/04 polls and PUBX,40 work. TIM-TP is on GPS time. Opening
  the Pi UART during the NMEA burst can misread bytes until the line idles, which can cost a poll
  answer; `Poll` asks again once. Restore with `ubxtool load` then
  `ubxtool set msg NAV-TIMEGPS 1`.
- **uConsole GPS** (`ssh uconsole`, `/dev/ttyS0`, 9600 8N1, u-blox-protocol multi-GNSS clone):
  `ubxtool info` reports an unknown generation (MON-VER NAKed); `dump` shows the observed output
  while polls fail (CFG-MSG polls ACKed without an answer). After gpsd its output is
  UBX NAV-SOL/POSECEF/VELECEF/TIMEGPS/DOP plus TXT; `ubxtool preset nmea` restores GGA, GSA, GSV,
  RMC and VTG and `gpsmon -ublox` then shows fixes and sky views through the NMEA fallback.
  CFG-MSG and CFG-RATE sets are accepted (NAV-PVT and NAV-SAT are acknowledged but never sent);
  CFG-NAV5, CFG-GNSS, CFG-ITFM, CFG-RXM, CFG-NMEA and CFG-INF are NAKed. CFG-PRT polls are NAKed
  but CFG-PRT sets are accepted, so `SetBaud` and `SetProtocols` work from the assumed UART1 8N1
  settings: `ubxtool baud 38400` and `baud 115200` and back to 9600 each switched the receiver and
  `gpsmon -baud 0` found the new rate. The clone acknowledges a rate change at the old rate,
  then switches. Answers to every request arrive at the next navigation
  epoch, up to a second late. `ubxtool reset hot` restarts the engine.

## gpsd

```go
c, err := gpsd.Dial(ctx, gpsd.DefaultAddr,
	gpsd.WithReconnect(time.Second, 30*time.Second))
if err != nil {
	return err
}
defer c.Close()
```

TPV and SKY reports become `FixEvent` and `SkyEvent`, PPS and TOFF reports `TimeEvent`; other
reports (DEVICE, ATT, ...) arrive as `RawEvent`. Options select a device (`WithDevice`) and ask gpsd for NMEA (`WithNMEA`), raw data
(`WithRawData`) or PPS reports (`WithPPS`). `Poll` and `Devices` send a request and wait for the
reply.

## NTRIP corrections

```go
caster, err := ntrip.Parse("ntrip://user:pass@caster.example:2101/MOUNT")
...
s, err := caster.Connect(ctx, "", "") // or a GGA sentence for casters that need the position
...
err = s.Forward(ctx, r, r.Fix, 10*time.Second) // r is an nmea or ublox Receiver
```

The client speaks NTRIP 2.0 (HTTP/1.1, chunked) by default and 1.0 (`ICY 200 OK`) with
`Caster.Version = 1`, over TCP or TLS (`https://`). `Mounts` reads the sourcetable. `Forward`
copies each RTCM3 frame to the receiver and sends the receiver's position back as GGA.

## Record and replay

`record.WrapPort` and `record.WrapConn` record everything read from and written to a serial port or
gpsd connection, with timestamps. `record.Open` replays a capture as a connection (`record.Player`,
paced by `WithSpeed`), so the same receivers and clients run offline. Captures in `testdata/` are
regression tests for the uConsole serial stream, its gpsd sessions, and the RAK2245's MAX-7Q.

Captures record where they were made. Before committing or sharing one, relocate it:
`go run ./cmd/relocate -w FILE.rec` (or `record.Relocate`) moves every NMEA, UBX and gpsd position
so the first lands at 30°N 140°W, in the Pacific, and keeps the movement between fixes. The
captures in `testdata/` are relocated. Satellite azimuths and elevations, geoid separation and
magnetic variation are kept, so a capture still places the receiver within a region. Recorders
store the start time in UTC.

## Tools

- `go run ./cmd/gpsmon -serial /dev/ttyUSB0 -baud 9600` or `-gpsd localhost:2947` prints fixes
  and satellite summaries; `-raw` also prints protocol messages, `-baud 0` detects the rate,
  `-ublox` reads the serial receiver through `ublox.Receiver`, and `-list` lists serial ports.
  `-record FILE` captures the session, `-replay FILE` plays one back (`-speed` scales the pacing),
  `-serve ADDR` serves the events as NMEA over TCP, and `-ntrip URL` forwards corrections from an
  NTRIP caster to the serial receiver.
- `go run ./cmd/ubxtool -serial /dev/ttyACM0 COMMAND` inspects and configures u-blox receivers:
  `dump` (observed output, port settings, message rates — the thing to run on a silent receiver),
  `info`, `get`, `set`, `preset lowpower|nmea`, `save`, `load`, `defaults`, `reset hot|warm|cold`
  and `baud`. Run it without arguments for details.
- `go run ./cmd/gpsdcli -addr localhost:2947` shows position and satellites from gpsd.
- `go run ./cmd/relocate -w FILE.rec` moves a capture's positions elsewhere before it is shared.

## Known limits

- gpsd in native u-blox mode can send SKY reports with DOPs and no satellite list, and two TPV and
  SKY reports per epoch; `gpsd.Client` passes them through. Satellite views are validated over
  serial NMEA and UBX.
- Generation 7 u-blox receivers have no NAV-SAT, so `ublox.Receiver` builds their sky views from
  NMEA GSV; NAV-SVINFO is not decoded.
- The uConsole clone acknowledges NAV-PVT and NAV-SAT rates but never sends them, so it yields
  NMEA fixes only; its NAV-SOL output is not converted.
- Generation 9-10 configuration keys, MediaTek commands, NTRIP, HNR/ESF/RELPOSNED, and the gpsd
  PPS/TOFF reports have unit tests against simulated devices but no hardware coverage.
- `Fix.Received` is when the epoch's last message arrived, not the time of the fix; for timing use
  `TimeEvent`s or NAV-TIMEGPS.

## Development

CI (`.github/workflows/ci.yml`) runs `go test -race ./...` on Linux, macOS and Windows (without
`-race` on Windows), short fuzzing of the framer, `golangci-lint`, `goimports` and `go fix`
checks, and `CGO_ENABLED=0` builds for Linux, macOS and Windows on amd64 and arm64, plus Linux
armv7. The same checks locally:

```
go test -race ./...
golangci-lint run ./...
GOOS=windows CGO_ENABLED=0 go build ./...
```

## License

MIT
