package profile_test

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/brunoga/sofabaton/profile"
)

// projector is a device that takes several steps to switch off: Power,
// a wait, Power again (a projector asks "are you sure?").
const projector = `device: ZZ Projector
ir: {protocol: NEC, system: 0x00CE}
commands:
  - {name: Power On, code: 0xE5}
  - {name: Power Off, code: 0xE6}
  - {name: OK, code: 0x28}
power:
  on: Power On
  off: [Power Off, {wait: 2}, Power Off]
`

func TestPowerSequenceYAML(t *testing.T) {
	d, err := profile.Load(strings.NewReader(projector))
	if err != nil {
		t.Fatal(err)
	}
	want := profile.PowerSteps{{Command: "Power Off"}, {Seconds: 2}, {Command: "Power Off"}}
	if d.Power.On.Command() != "Power On" || !slices.Equal(d.Power.Off, want) {
		t.Fatalf("power %+v", d.Power)
	}
	var out bytes.Buffer
	if err := d.Encode(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "power:\n  \"on\": Power On\n  \"off\": [Power Off, {wait: 2}, Power Off]\n") {
		t.Fatalf("encoded:\n%s", out.String())
	}
	if s := d.Power.Off.String(); s != "Power Off, wait 2, Power Off" {
		t.Fatalf("String %q", s)
	}

	// Baton's pages sent a command's name before power sequences; both
	// forms are read.
	var p profile.Power
	if err := json.Unmarshal([]byte(`{"On":"Power On","Off":[{"Command":"Power Off"},{"Command":"","Seconds":3}]}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.On.Command() != "Power On" || len(p.Off) != 2 || p.Off[1].Seconds != 3 {
		t.Fatalf("from JSON %+v", p)
	}

	for _, bad := range []string{
		"power: {on: Power On, off: [{wait: 2}]}",       // no command
		"power: {on: Power On, off: [Power Off, Nope]}", // not a command
		"power: {on: Power On, off: [{wait: 0}]}",       // a wait of nothing
	} {
		text := strings.Replace(projector, "power:\n  on: Power On\n  off: [Power Off, {wait: 2}, Power Off]\n", bad+"\n", 1)
		if _, err := profile.Load(strings.NewReader(text)); err == nil {
			t.Errorf("%s: loaded", bad)
		}
	}
}

func TestPowerSequenceOnHub(t *testing.T) {
	ctx := context.Background()
	c := simulated(t)
	d, err := profile.Load(strings.NewReader(projector))
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	id, err := profile.Create(ctx, c, d, func(s string) { steps = append(steps, s) })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(steps, `macro       POWER_OFF -> Power Off, wait 2, Power Off`) || !slices.Contains(steps, `macro       POWER_ON -> "Power On"`) {
		t.Fatalf("steps:\n%s", strings.Join(steps, "\n"))
	}
	read := func() (*profile.State, *profile.Device) {
		t.Helper()
		st, err := profile.Read(ctx, c, id)
		if err != nil {
			t.Fatal(err)
		}
		devs, _ := c.Devices(ctx)
		back, err := profile.FromHub(devs[len(devs)-1], st)
		if err != nil {
			t.Fatal(err)
		}
		return st, back
	}
	st, back := read()
	if changes, _, err := profile.Plan(d, st, true); err != nil || len(changes) != 0 {
		t.Fatalf("after the create: %v %v", changes, err)
	}
	if back.Power == nil || back.Power.On.Command() != "Power On" || !slices.Equal(back.Power.Off, d.Power.Off) {
		t.Fatalf("read back %+v", back.Power)
	}

	// A longer start: only POWER_ON is rewritten (and the device synced
	// to the remotes).
	d.Power.On = profile.PowerSteps{{Command: "Power On"}, {Seconds: 30}, {Command: "OK", Hold: 2}}
	changes, _, err := profile.Plan(d, st, false)
	if err != nil || len(changes) != 2 || changes[1].Kind != profile.Sync || changes[0].Kind != profile.PowerMacro || changes[0].String() != "macro       POWER_ON -> Power On, wait 30, OK (hold 2)" {
		t.Fatalf("plan: %v %v", changes, err)
	}
	if err := profile.Apply(ctx, c, changes, func(profile.Change) {}); err != nil {
		t.Fatal(err)
	}
	st, back = read()
	if changes, _, err := profile.Plan(d, st, true); err != nil || len(changes) != 0 {
		t.Fatalf("after the change: %v %v", changes, err)
	}
	if on := back.Power.On; len(on) != 3 || on[1].Seconds != 30 || on[2].Command != "OK" {
		t.Fatalf("read back on %+v", on)
	}
	if err := c.DeleteDevice(ctx, id); err != nil {
		t.Fatal(err)
	}
}

func TestPowerSequenceEdits(t *testing.T) {
	pj, err := profile.Load(strings.NewReader(projector))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &profile.Config{Devices: []*profile.Device{pj}}
	if err := cfg.RenameCommand("ZZ Projector", "Power Off", "Off"); err != nil {
		t.Fatal(err)
	}
	d := cfg.Device("ZZ Projector")
	if d.Power.Off.String() != "Off, wait 2, Off" {
		t.Fatalf("renamed: %s", d.Power.Off)
	}
	// Removing OK, which power does not use, keeps it.
	if err := cfg.RemoveCommand("ZZ Projector", "OK"); err != nil || d.Power == nil {
		t.Fatalf("%v %+v", err, d.Power)
	}
	// Removing Off leaves power off with only a wait: the setup goes.
	if err := cfg.RemoveCommand("ZZ Projector", "Off"); err != nil || d.Power != nil {
		t.Fatalf("%v %+v", err, d.Power)
	}
}
