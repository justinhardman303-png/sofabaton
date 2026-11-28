package webapp

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/hubsim"
	"github.com/brunoga/sofabaton/profile"
	"github.com/brunoga/sofabaton/record"
	"github.com/brunoga/sofabaton/session"
	"github.com/brunoga/sofabaton/templates"
	"github.com/brunoga/sofabaton/transport"
	"github.com/brunoga/sofabaton/wire"
)

// DemoAddr is the address the demo hub is given: one of the
// documentation range, which no real hub has.
var DemoAddr = netip.MustParseAddr("192.0.2.1")

// demoActivity is the demo hub's activity.
const demoActivity = `activity: Watch a Movie
devices:
  - {device: Receiver, input: Input Blu-ray}
  - {device: Projector}
  - {device: Media Player}
buttons:
  Vol+: 'Receiver: Volume Up'
  Vol-: 'Receiver: Volume Down'
  Mute: 'Receiver: Mute'
  Up: 'Media Player: Up'
  Down: 'Media Player: Down'
  OK: 'Media Player: OK'
  Back: 'Media Player: Back'
  Home: 'Media Player: Home'
  Play: 'Media Player: Play/Pause'
power_on:
  - power on: Receiver
  - power on: Projector
  - wait: 2
  - power on: Media Player
  - input: Receiver
power_off:
  - power off: Media Player
  - power off: Projector
  - power off: Receiver
`

// demoLatency, set by tests, has the demo hub take that long to take
// each frame, as a real hub does.
var demoLatency time.Duration

type slowConn struct{ session.FrameConn }

func (s slowConn) WriteFrame(f wire.Frame) error {
	time.Sleep(demoLatency)
	return s.FrameConn.WriteFrame(f)
}

// Demo returns options for a server of a simulated X2 hub, made from
// sbx's device templates: a receiver, a projector and a media player, and
// an activity with them. Changes stay in memory.
func Demo(ctx context.Context, opts Options) (Options, error) {
	m := &hubsim.Model{Info: &record.HubInfo{Marker: 0x64, Model: 0x03, Firmware: 9, Name: "Demo Hub"}}
	// Learning in the demo learns an NEC-like code.
	if code, err := (record.RawIR{Carrier: 38000, Timings: []uint32{9000, 4500, 560, 560, 560, 1690, 560, 40000}}).Encode(); err == nil {
		m.Learned = code
	}
	dial := func(ctx context.Context, _ netip.Addr, o hub.Options) (*hub.Client, error) {
		var conn session.FrameConn = hubsim.Pipe(hubsim.FromModel(m))
		if demoLatency > 0 {
			conn = slowConn{conn}
		}
		return hub.Open(ctx, conn, o)
	}
	c, err := dial(ctx, DemoAddr, hub.Options{})
	if err != nil {
		return opts, err
	}
	defer func() { _ = c.Close() }()
	for _, t := range []struct{ template, name string }{
		{"ir/denon/avr-x8500h", "Receiver"},
		{"ir/awol-vision/aetherion", "Projector"},
		{"ir/ugoos/am6b-plus", "Media Player"},
	} {
		data, err := templates.Read(t.template)
		if err != nil {
			return opts, err
		}
		d, err := profile.LoadTemplate(data)
		if err != nil {
			return opts, err
		}
		d.Name = t.name
		if _, err := profile.Create(ctx, c, d, nil); err != nil {
			return opts, fmt.Errorf("demo: creating %s: %w", t.name, err)
		}
	}
	a, err := profile.LoadActivity(strings.NewReader(demoActivity))
	if err != nil {
		return opts, err
	}
	if _, err := profile.CreateActivity(ctx, c, a, nil); err != nil {
		return opts, fmt.Errorf("demo: creating the activity: %w", err)
	}
	opts.Demo, opts.Hub, opts.Config = true, DemoAddr, ""
	opts.Dial = dial
	opts.Discover = func(context.Context) ([]transport.Announcement, error) {
		return []transport.Announcement{{Addr: DemoAddr, Info: m.Info}}, nil
	}
	return opts, nil
}
