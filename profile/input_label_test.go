package profile_test

import (
	"context"
	"strings"
	"testing"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/hubsim"
	"github.com/brunoga/sofabaton/profile"
	"github.com/brunoga/sofabaton/record"
	"github.com/brunoga/sofabaton/wire"
)

// A device whose inputs the app stored with codes of their own, no
// command of the device's behind them (a soundbar from the catalog, on
// our user's X2): the activity's input is read by its label, and the
// exported profile applies back with no change; another of its inputs
// can be picked by label.
func TestActivityInputWithoutCommand(t *testing.T) {
	bar, _ := record.NewEntity(wire.X2)
	bar.ID, bar.Name, bar.Class = 8, "TCL Sound", record.ClassIR
	act, _ := record.NewEntity(wire.X2)
	act.ID, act.Name = 0x65, "Watch TV"
	vol, _ := record.ParseCommand(wire.X2, make([]byte, 70))
	vol.Device, vol.ID, vol.Label = 8, 1, "Volume Up"
	in, _ := record.NewInputs(wire.X2, 8, record.InputsDirect)
	in.Entries = []record.InputEntry{{Ordinal: 1, Label: "HDMI IN"}, {Ordinal: 2, Label: "HDMI eARC"}, {Ordinal: 3, Label: "Optical "}}
	on, _ := record.NewMacro(wire.X2, 0x65, record.MacroPowerOn, "POWER_ON")
	// In the layout the X2 app wrote on that hub: zeros where sbx writes
	// 0xFF, and a wait with device 0 and a code tail of zeros.
	appWait := record.Step{Device: 0, Command: 0xFF, Code: [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0, 0}, Delay: 2}
	on.Steps = []record.Step{{Device: 8, Command: 0xC6}, {Device: 8, Command: 0xC5, Duration: 2}, appWait, {Device: 8, Command: 1}}
	off, _ := record.NewMacro(wire.X2, 0x65, record.MacroPowerOff, "POWER_OFF")
	off.Steps = []record.Step{{Device: 8, Command: 0xC7}}
	m := &hubsim.Model{
		Info:       &record.HubInfo{Marker: 0x64, Model: 0x03, Firmware: 8, Name: "X2 HUB"},
		Devices:    []*record.Entity{bar},
		Activities: []*record.Entity{act},
		Commands:   map[byte][]*record.Command{8: {vol}},
		Macros:     map[byte][]*record.Macro{0x65: {on, off}},
		Inputs:     map[byte]*record.Inputs{8: in},
		Members:    map[byte][]byte{0x65: {8}},
	}
	ctx := context.Background()
	c, err := hub.Open(ctx, hubsim.Pipe(hubsim.FromModel(m)), hub.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	st, err := profile.ReadActivity(ctx, c, 0x65)
	if err != nil {
		t.Fatal(err)
	}
	a, err := profile.ActivityFromHub(st)
	if err != nil {
		t.Fatal(err)
	}
	if a.Devices[0].Input != "HDMI eARC" {
		t.Fatalf("input %q", a.Devices[0].Input)
	}
	changes, err := profile.PlanActivity(a, st, true)
	if err != nil || len(changes) != 0 {
		t.Fatalf("exported, plans %v, %v", changes, err)
	}
	// Another input, by its label (spaces and case aside), is an input
	// step to its ordinal.
	a.Devices[0].Input = "optical"
	changes, err = profile.PlanActivity(a, st, true)
	if err != nil || len(changes) == 0 {
		t.Fatalf("a new input plans %v, %v", changes, err)
	}
	if err := profile.ApplyActivity(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range m.Macros[0x65][0].Steps {
		if s.Command == 0xC5 && s.Duration != 3 {
			t.Fatalf("input step to ordinal %d, want 3", s.Duration)
		}
	}
	a.Devices[0].Input = "Coaxial"
	if _, err := profile.PlanActivity(a, st, true); err == nil {
		t.Fatal("an input the device lacks was planned")
	}
}

// A device whose inputs the app stored with codes of their own: its
// profile lists them by label, applies back with no change, and they can
// be reordered and removed, and a command added among them, keeping
// their codes.
func TestDeviceInputsWithoutCommand(t *testing.T) {
	bar, _ := record.NewEntity(wire.X2)
	bar.ID, bar.Name, bar.Class = 8, "TCL Sound", record.ClassIR
	vol, _ := record.ParseCommand(wire.X2, make([]byte, 70))
	vol.Device, vol.ID, vol.Label = 8, 1, "Volume Up"
	in, _ := record.NewInputs(wire.X2, 8, record.InputsDirect)
	in.Entries = []record.InputEntry{
		{Command: 0x30, Code: [6]byte{1}, Ordinal: 1, Label: "HDMI IN"},
		{Command: 0x31, Code: [6]byte{2}, Ordinal: 2, Label: "HDMI eARC"},
		{Command: 0x32, Code: [6]byte{3}, Ordinal: 3, Label: "Optical "},
	}
	m := &hubsim.Model{
		Info:     &record.HubInfo{Marker: 0x64, Model: 0x03, Firmware: 8, Name: "X2 HUB"},
		Devices:  []*record.Entity{bar},
		Commands: map[byte][]*record.Command{8: {vol}},
		Data:     map[byte]map[byte][]byte{8: {1: make([]byte, 4)}},
		Inputs:   map[byte]*record.Inputs{8: in},
	}
	ctx := context.Background()
	c, err := hub.Open(ctx, hubsim.Pipe(hubsim.FromModel(m)), hub.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	st, err := profile.Read(ctx, c, 8)
	if err != nil {
		t.Fatal(err)
	}
	d, err := profile.FromHub(bar, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.Inputs, ","); got != "HDMI IN,HDMI eARC,Optical" {
		t.Fatalf("inputs %q", got)
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	changes, _, err := profile.Plan(d, st, false)
	if err != nil || len(changes) != 0 {
		t.Fatalf("exported, plans %v, %v", changes, err)
	}
	d.Inputs = profile.InputList{"Optical", "Volume Up", "hdmi earc"}
	changes, _, err = profile.Plan(d, st, false)
	if err != nil {
		t.Fatal(err)
	}
	var page *record.Inputs
	for _, ch := range changes {
		if ch.Kind == profile.Inputs {
			page = ch.Page
		}
	}
	if page == nil || len(page.Entries) != 3 {
		t.Fatalf("plan %v", changes)
	}
	want := []record.InputEntry{
		{Command: 0x32, Code: [6]byte{3}, Ordinal: 1},
		{Command: 1, Ordinal: 2},
		{Command: 0x31, Code: [6]byte{2}, Ordinal: 3},
	}
	for i, e := range page.Entries {
		if e.Command != want[i].Command || e.Ordinal != want[i].Ordinal || (e.Command != 1 && e.Code != want[i].Code) {
			t.Fatalf("entry %d: %+v, want %+v", i, e, want[i])
		}
	}
	d.Inputs = profile.InputList{"Coaxial"}
	if _, _, err := profile.Plan(d, st, false); err == nil {
		t.Fatal("an input the hub lacks was planned")
	}
}

// The inputs of a soundbar from the app's catalog as our user's X2 holds
// them: mode 2, entries with no command and no code. They are listed,
// apply back with no change, keep their mode when reordered, and
// commands are not mixed in among them.
func TestCatalogInputs(t *testing.T) {
	bar, _ := record.NewEntity(wire.X2)
	bar.ID, bar.Name, bar.Class = 8, "TCL Sound", record.ClassIR
	vol, _ := record.ParseCommand(wire.X2, make([]byte, 70))
	vol.Device, vol.ID, vol.Label = 8, 1, "Volume Up"
	in, _ := record.NewInputs(wire.X2, 8, 2)
	in.Entries = []record.InputEntry{{Ordinal: 1, Label: "HDMI IN"}, {Ordinal: 2, Label: "HDMI eARC"}, {Ordinal: 3, Label: "Optical "}}
	m := &hubsim.Model{
		Info:     &record.HubInfo{Marker: 0x64, Model: 0x03, Firmware: 8, Name: "X2 HUB"},
		Devices:  []*record.Entity{bar},
		Commands: map[byte][]*record.Command{8: {vol}},
		Data:     map[byte]map[byte][]byte{8: {1: make([]byte, 4)}},
		Inputs:   map[byte]*record.Inputs{8: in},
	}
	ctx := context.Background()
	c, err := hub.Open(ctx, hubsim.Pipe(hubsim.FromModel(m)), hub.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	st, err := profile.Read(ctx, c, 8)
	if err != nil {
		t.Fatal(err)
	}
	d, err := profile.FromHub(bar, st)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(d.Inputs, ","); got != "HDMI IN,HDMI eARC,Optical" {
		t.Fatalf("inputs %q", got)
	}
	if changes, _, err := profile.Plan(d, st, false); err != nil || len(changes) != 0 {
		t.Fatalf("exported, plans %v, %v", changes, err)
	}
	d.Inputs = profile.InputList{"HDMI eARC", "HDMI IN"}
	changes, _, err := profile.Plan(d, st, false)
	if err != nil {
		t.Fatal(err)
	}
	var page *record.Inputs
	for _, ch := range changes {
		if ch.Kind == profile.Inputs {
			page = ch.Page
		}
		if ch.Kind == profile.Record {
			t.Fatalf("the device's record rewritten: %v", ch)
		}
	}
	if page == nil || page.Mode != 2 || len(page.Entries) != 2 || page.Entries[0].Label != "HDMI eARC" || page.Entries[0].Ordinal != 1 {
		t.Fatalf("page %+v", page)
	}
	d.Inputs = profile.InputList{"HDMI IN", "Volume Up"}
	if _, _, err := profile.Plan(d, st, false); err == nil {
		t.Fatal("a command mixed among the catalog's inputs")
	}
}

// The X2 app writes waits of 0 seconds; a profile read with them loads.
func TestWaitZero(t *testing.T) {
	a, err := profile.LoadActivity(strings.NewReader("activity: A\ndevices: [{device: TV}]\npower_on: [{power on: TV}, {wait: 0}]\n"))
	if err != nil || a.PowerOn[1].Kind != profile.StepWait || a.PowerOn[1].Seconds != 0 {
		t.Fatalf("%+v %v", a, err)
	}
}

// A key may run something on a long press only: it loads, validates,
// plans to a binding with no short press, and reads back the same.
func TestHoldOnlyKey(t *testing.T) {
	a, err := profile.LoadActivity(strings.NewReader("activity: A\ndevices: [{device: TV}]\nbuttons:\n  Red: {long: 'TV: Off'}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if k := a.Buttons["Red"]; k.Short != "" || k.Long != "TV: Off" {
		t.Fatalf("key %+v", k)
	}
	var b strings.Builder
	if err := a.Encode(&b); err != nil || !strings.Contains(b.String(), "Red: {long: 'TV: Off'}") {
		t.Fatalf("encoded %q %v", b.String(), err)
	}
	if _, err := profile.LoadActivity(strings.NewReader("activity: A\ndevices: [{device: TV}]\nbuttons:\n  Red: {short: '', long: ''}\n")); err == nil {
		t.Fatal("a key that runs nothing loaded")
	}
	d, err := profile.Load(strings.NewReader("device: TV\nir: {protocol: NEC, system: 0x0004}\ncommands:\n  - {name: Off, code: 0x08}\nbuttons:\n  Red: {long: Off}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Buttons["Red"].Long != "Off" {
		t.Fatalf("device key %+v", d.Buttons["Red"])
	}
}
