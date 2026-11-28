package profile_test

import (
	"context"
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
