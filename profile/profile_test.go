package profile_test

import (
	"go.yaml.in/yaml/v3"

	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/hubsim"
	"github.com/brunoga/sofabaton/irgen"
	"github.com/brunoga/sofabaton/profile"
	"github.com/brunoga/sofabaton/record"
	"github.com/brunoga/sofabaton/wire"
)

const aetherion = `# AWOL Vision, from the IR list
device: Aetherion Max
brand: AWOL Vision
id: 4
ir: {protocol: NEC, system: 0x00CE}
commands:
  - {name: Power On, code: 0xE5}
  - {name: OK, code: 0x28, comment: was "Ok"}
  - {name: Disney+, code: 0xDE}
  - {name: Focus, code: 0xD9, comment: opens the focus screen}
buttons:
  OK: OK
  Back: {short: ok, long: Focus}
  power: Power On
`

func TestLoad(t *testing.T) {
	d, err := profile.Load(strings.NewReader(aetherion))
	if err != nil {
		t.Fatal(err)
	}
	if d.ID != 4 || d.IR.System != 0x00CE || len(d.Commands) != 4 || d.Commands[0].Code.Value != 0xE5 || d.Commands[0].Code.Decimal {
		t.Fatalf("%+v", d)
	}
	sig, err := d.Commands[3].Signal(d)
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := record.ParseDescriptor(sig); text != "P:NEC R:38400 D:0 S:206 F:217" {
		t.Fatalf("Focus is %q", text)
	}
	var out bytes.Buffer
	if err := d.Encode(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "system: 0x00CE") || !strings.Contains(out.String(), "code: 0xE5") {
		t.Fatalf("encoded:\n%s", out.String())
	}
	again, err := profile.Load(&out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if again.Commands[3].Comment != "opens the focus screen" {
		t.Fatalf("round trip %+v", again.Commands[3])
	}
}

func TestLoadRejects(t *testing.T) {
	for name, text := range map[string]string{
		"unknown field": "device: X\ncommands:\n  - {name: A, cod: 0x01}\n",
		"no signal":     "device: X\ncommands:\n  - {name: A}\n",
		"two signals":   "device: X\nir: {protocol: NEC, system: 0x1}\ncommands:\n  - {name: A, code: 0x01, descriptor: \"P:NEC R:38400 D:0 S:1 F:1\"}\n",
		"code, no ir":   "device: X\ncommands:\n  - {name: A, code: 0x01}\n",
		"duplicate":     "device: X\ncommands:\n  - {name: A, descriptor: \"P:X\"}\n  - {name: a, descriptor: \"P:Y\"}\n",
		"not a byte":    "device: X\nir: {protocol: NEC, system: 0x1}\ncommands:\n  - {name: A, code: 0x100}\n",
		"other proto":   "device: X\nir: {protocol: RC5, system: 0x1}\ncommands:\n  - {name: A, code: 0x01}\n",
		"no such key":   "device: X\ncommands:\n  - {name: A, descriptor: \"P:X\"}\nbuttons:\n  Volume: A\n",
		"no such cmd":   "device: X\ncommands:\n  - {name: A, descriptor: \"P:X\"}\nbuttons:\n  OK: B\n",
		"same key":      "device: X\ncommands:\n  - {name: A, descriptor: \"P:X\"}\nbuttons:\n  OK: A\n  ok: A\n",
		"key field":     "device: X\ncommands:\n  - {name: A, descriptor: \"P:X\"}\nbuttons:\n  OK: {shrt: A}\n",
	} {
		if _, err := profile.Load(strings.NewReader(text)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// simulated is a hub with the Aetherion's device 4 holding three of its
// commands, as Sofabaton's profile named them.
func simulated(t *testing.T) *hub.Client {
	t.Helper()
	dev, _ := record.NewEntity(wire.X2)
	dev.ID, dev.Name, dev.Brand, dev.Class = 4, "Aetherion Max", "AWOL Vision", record.ClassIR
	m := &hubsim.Model{
		Info:    &record.HubInfo{Model: 0x03, Firmware: 9, Name: "X2 HUB"},
		Devices: []*record.Entity{dev},
		// Commands come in through the write handler, as on a hub.
	}
	c, err := hub.Open(context.Background(), hubsim.Pipe(hubsim.FromModel(m)), hub.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	for i, x := range []struct {
		label string
		f     int
	}{{"Power on", 229}, {"Ok", 40}, {"disnesy", 222}, {"Mute", 27}} {
		cmd, _ := record.NewCommand(wire.X2)
		cmd.Device, cmd.ID, cmd.Type, cmd.Label = 4, byte(i+1), record.ClassIR, x.label
		data, _ := record.Descriptor("P:NEC R:38400 D:0 S:206 F:" + itoa(x.f))
		if err := c.WriteCommand(context.Background(), cmd, data); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestPlanAndApply(t *testing.T) {
	ctx := context.Background()
	c := simulated(t)
	d, err := profile.Load(strings.NewReader(aetherion))
	if err != nil {
		t.Fatal(err)
	}
	st, err := profile.Read(ctx, c, 4)
	if err != nil {
		t.Fatal(err)
	}
	changes, kept, err := profile.Plan(d, st, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ch := range changes {
		got = append(got, ch.String())
	}
	want := []string{
		`update    1 rename "Power on" -> "Power On"`,
		`update    2 rename "Ok" -> "OK"`,
		`update    3 rename "disnesy" -> "Disney+"`,
		`add       5 "Focus"`,
		`order       5 commands, as the profile lists them`,
		`button      Power -> "Power On"`,
		`button      OK -> "OK"`,
		`button      Back -> "ok", long "Focus"`,
		`sync        device 4 to the remotes`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("plan:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(kept) != 1 || kept[0].Label != "Mute" {
		t.Fatalf("kept %v", kept)
	}
	if err := profile.Apply(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	st, err = profile.Read(ctx, c, 4)
	if err != nil {
		t.Fatal(err)
	}
	if changes, _, _ := profile.Plan(d, st, false); len(changes) != 0 {
		t.Fatalf("applied, still %v", changes)
	}
	for _, b := range st.Keymap {
		if b.Button == record.ButtonBack && (b.Short.Command != 2 || b.Long.Command != 5) {
			t.Fatalf("Back is bound to %+v", b)
		}
	}
	// Pruning removes what the profile lacks: keys first, then commands.
	delete(d.Buttons, "OK")
	if changes, _, _ := profile.Plan(d, st, false); len(changes) != 0 {
		t.Fatalf("an unbound key, unpruned: %v", changes)
	}
	changes, _, _ = profile.Plan(d, st, true)
	got = nil
	for _, ch := range changes {
		got = append(got, ch.String())
	}
	want = []string{
		`button      OK unbound`,
		`remove    4 "Mute"`,
		`sync        device 4 to the remotes`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("prune:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if err := profile.Apply(ctx, c, changes[:1], nil); err != nil {
		t.Fatal(err)
	}
	st, _ = profile.Read(ctx, c, 4)
	if len(st.Keymap) != 2 || len(st.Commands) != 5 {
		t.Fatalf("after the unbind: keys %v, %d commands", st.Keymap, len(st.Commands))
	}
	d.Buttons["OK"] = profile.Key{Short: "OK"}
	changes, _, _ = profile.Plan(d, st, false)
	if err := profile.Apply(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	st, _ = profile.Read(ctx, c, 4)

	// Export gives back the profile, codes and all.
	devs, _ := c.Devices(ctx)
	exported, err := profile.FromHub(devs[0], st)
	if err != nil {
		t.Fatal(err)
	}
	if exported.IR == nil || exported.IR.System != 0x00CE || len(exported.Commands) != 5 || exported.Commands[3].Name != "Focus" || exported.Commands[4].Name != "Mute" {
		t.Fatalf("exported %+v", exported)
	}
	if k := exported.Buttons["Back"]; len(exported.Buttons) != 3 || k.Short != "OK" || k.Long != "Focus" {
		t.Fatalf("exported buttons %+v", exported.Buttons)
	}
	var out bytes.Buffer
	if err := exported.Encode(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "buttons:\n  Power: Power On\n  OK: OK\n  Back: {short: OK, long: Focus}\n") {
		t.Fatalf("encoded:\n%s", out.String())
	}
}

// A template becomes a profile with its comments, from where it came and
// the name asked for; it is refused as a profile.
func TestFromTemplate(t *testing.T) {
	body := strings.NewReplacer("device: Aetherion Max\n", "", "id: 4\n", "").Replace(aetherion)
	tmpl := "# The Aetherion.\ntemplate: AWOL Vision Aetherion\n" + body
	if !profile.IsTemplate([]byte(tmpl)) || profile.IsTemplate([]byte(aetherion)) {
		t.Fatal("IsTemplate")
	}
	if _, err := profile.Load(strings.NewReader(tmpl)); err == nil {
		t.Error("a template loaded as a profile")
	}
	out, err := profile.FromTemplate([]byte(tmpl), "ir/awol-vision/aetherion", "Projector: Living Room")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "# The Aetherion.\nfrom: ir/awol-vision/aetherion\ndevice: 'Projector: Living Room'\n") {
		t.Fatalf("made:\n%s", out)
	}
	d, err := profile.Load(strings.NewReader(string(out)))
	if err != nil || d.Name != "Projector: Living Room" || d.From != "ir/awol-vision/aetherion" {
		t.Fatalf("%+v, %v", d, err)
	}
	if out, _ := profile.FromTemplate([]byte(tmpl), "x", ""); !strings.Contains(string(out), "\ndevice: AWOL Vision Aetherion\n") {
		t.Errorf("without a name:\n%s", out)
	}
	for _, extra := range []string{"id: 4\n", "device: Aetherion\n"} {
		if _, err := profile.FromTemplate([]byte(tmpl+extra), "x", ""); err == nil {
			t.Errorf("a template with %q", extra)
		}
	}
}

func TestCreate(t *testing.T) {
	ctx := context.Background()
	c := simulated(t)
	d, err := profile.Load(strings.NewReader(aetherion + "power: {on: Power On, off: Power On}\ninputs: [Disney+, Focus]\n"))
	if err != nil {
		t.Fatal(err)
	}
	d.Name, d.Power.Off = "ZZ Test", profile.Single("OK")
	var steps []string
	id, err := profile.Create(ctx, c, d, func(s string) { steps = append(steps, s) })
	// The hub gives the lowest free id: 1 on this one, as on our X2.
	if err != nil || id != 1 {
		t.Fatalf("created %d: %v", id, err)
	}
	if steps[0] != `created device 1 "ZZ Test"` || steps[len(steps)-1] != "sync        device 1 to the remotes" || len(steps) != 1+4+3+2+1+3 || steps[len(steps)-3] != `inputs      ["Disney+" "Focus"]` {
		t.Fatalf("steps:\n%s", strings.Join(steps, "\n"))
	}
	devs, _ := c.Devices(ctx)
	dev := devs[len(devs)-1]
	if tail, _ := dev.DeviceTail(); dev.ID != 1 || dev.Name != "ZZ Test" || tail.Marker != 1 || tail.PowerMode != 1 || tail.InputMode != 1 {
		t.Fatalf("device %+v, tail %+v", dev, tail)
	}
	st, err := profile.Read(ctx, c, id)
	if err != nil {
		t.Fatal(err)
	}
	if changes, _, err := profile.Plan(d, st, true); err != nil || len(changes) != 0 {
		t.Fatalf("after the create: %v %v", changes, err)
	}
	back, err := profile.FromHub(dev, st)
	if err != nil {
		t.Fatal(err)
	}
	if back.Power == nil || back.Power.On.Command() != "Power On" || back.Power.Off.Command() != "OK" || len(back.Inputs) != 2 || back.Inputs[1] != "Focus" || len(back.Buttons) != 3 || len(back.Commands) != 4 {
		t.Fatalf("read back %+v", back)
	}
	if err := c.DeleteDevice(ctx, id); err != nil {
		t.Fatal(err)
	}
	if devs, _ := c.Devices(ctx); len(devs) != 1 {
		t.Fatalf("%d devices after the delete", len(devs))
	}
}

func TestRenameDevice(t *testing.T) {
	ctx := context.Background()
	c := simulated(t)
	st, err := profile.Read(ctx, c, 4)
	if err != nil {
		t.Fatal(err)
	}
	d, err := profile.FromHub(st.Entity, st)
	if err != nil {
		t.Fatal(err)
	}
	d.Name = "Aetherion"
	changes, _, err := profile.Plan(d, st, false)
	if err != nil || len(changes) != 2 || changes[0].Kind != profile.Record ||
		changes[0].String() != `record      rename device "Aetherion Max" -> "Aetherion" (brand "AWOL Vision"), power mode 0 style 0, input mode 0` {
		t.Fatalf("plan %v %v", changes, err)
	}
	if err := profile.Apply(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	if devs, _ := c.Devices(ctx); devs[0].Name != "Aetherion" || devs[0].ID != 4 {
		t.Fatalf("after: %+v", devs[0])
	}
	st, _ = profile.Read(ctx, c, 4)
	if changes, _, _ := profile.Plan(d, st, false); len(changes) != 0 {
		t.Fatalf("again: %v", changes)
	}
}

// Every Denon code on our X2's receiver (Sofabaton's catalog, 2026-10-31)
// parses as DenonK and renders back to the same descriptor, checksum and
// all; its two Sharp power codes do not parse.
func TestDenonK(t *testing.T) {
	raw, err := os.ReadFile("../testdata/x2/receiver-descriptors.txt")
	if err != nil {
		t.Fatal(err)
	}
	four, one := uint8(4), uint8(1)
	d := &profile.Device{Name: "Receiver", IR: &profile.IR{Protocol: "DenonK", Device: &four, Subdevice: &one}}
	n := 0
	for _, desc := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var f uint16
		if _, err := fmt.Sscanf(desc[strings.Index(desc, " F:")+1:], "F:%d", &f); err != nil || !strings.HasPrefix(desc, "P:DenonK") {
			continue
		}
		n++
		sig, err := profile.Command{Name: "x", Code: &profile.Code{Value: f, Decimal: true}}.Signal(d)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := record.ParseDescriptor(sig); got != desc {
			t.Errorf("F:%d renders %q, the hub has %q", f, got, desc)
		}
	}
	if n != 69 {
		t.Fatalf("%d Denon codes", n)
	}
	var out bytes.Buffer
	d.Commands = []profile.Command{{Name: "Volume Up", Code: &profile.Code{Value: 368, Decimal: true}}}
	if err := d.Encode(&out); err != nil || !strings.Contains(out.String(), "code: 368") || !strings.Contains(out.String(), "device: 4") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

// Denon's 15-bit codes, as the hub writes them: the catalog's Power Off is
// the chart's Main Zone Off, 2/122; 2/241 (volume up) is one we wrote and
// our receiver obeyed.
func TestDenon15(t *testing.T) {
	two := uint8(2)
	d := &profile.Device{Name: "Receiver", IR: &profile.IR{Protocol: "Denon", Device: &two}}
	for code, want := range map[uint16]string{
		122: "P:Sharp R:38000 D:1 F:61 C0:0 D_CHECKSUM:17 F_CHECKSUM:194 C1:1 D0:17",
		241: "P:Sharp R:38000 D:17 F:120 C0:0 D_CHECKSUM:1 F_CHECKSUM:135 C1:1 D0:1",
	} {
		sig, err := profile.Command{Name: "x", Code: &profile.Code{Value: code, Decimal: true}}.Signal(d)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := record.ParseDescriptor(sig); got != want {
			t.Errorf("2/%d renders %q, want %q", code, got, want)
		}
	}
	// A device in DenonK with one Denon command exports it with its own ir.
	four, one := uint8(4), uint8(1)
	cmds := []profile.Command{
		{Name: "Volume Up", Code: &profile.Code{Value: 368, Decimal: true}},
		{Name: "Mute", Code: &profile.Code{Value: 370, Decimal: true}},
		{Name: "Main Zone Off", Code: &profile.Code{Value: 122, Decimal: true}, IR: &profile.IR{Protocol: "Denon", Device: &two}},
	}
	src := &profile.Device{Name: "Receiver", IR: &profile.IR{Protocol: "DenonK", Device: &four, Subdevice: &one}, Commands: cmds}
	var out bytes.Buffer
	if err := src.Encode(&out); err != nil {
		t.Fatal(err)
	}
	back, err := profile.Load(&out)
	if err != nil || back.Commands[2].IR == nil || back.Commands[2].IR.Protocol != "Denon" || back.Commands[2].Code.Value != 122 {
		t.Fatalf("%v %+v", err, back)
	}
}

// activityHub is a simulated hub with a TV, an AVR with two inputs and
// an activity of both, with a power macro and a macro of its own.
func activityHub(t *testing.T) *hub.Client {
	t.Helper()
	tv, _ := record.NewEntity(wire.X2)
	tv.ID, tv.Name, tv.Class = 1, "TV", record.ClassIR
	avr, _ := record.NewEntity(wire.X2)
	avr.ID, avr.Name, avr.Class = 2, "AVR", record.ClassIR
	act, _ := record.NewEntity(wire.X2)
	act.ID, act.Name = 0x65, "Watch TV"
	command := func(dev, id byte, label string) *record.Command {
		c, _ := record.ParseCommand(wire.X2, make([]byte, 70))
		c.Device, c.ID, c.Label = dev, id, label
		return c
	}
	in, _ := record.NewInputs(wire.X2, 2, record.InputsDirect)
	in.Entries = []record.InputEntry{{Command: 8, Ordinal: 1, Label: "HDMI 1"}, {Command: 9, Ordinal: 2, Label: "HDMI 2"}}
	on, _ := record.NewMacro(wire.X2, 0x65, record.MacroPowerOn, "POWER_ON")
	wait := record.Step{Device: 0xFF, Command: 0xFF, Code: [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, Duration: 0xFF, Delay: 1}
	on.Steps = []record.Step{{Device: 2, Command: 0xC6, Duration: 1, Delay: 0xFF}, wait, {Device: 1, Command: 0xC6, Duration: 1, Delay: 0xFF}, {Device: 2, Command: 0xC5, Duration: 2, Delay: 0xFF}, {Device: 1, Command: 0xC5, Delay: 0xFF}}
	seq, _ := record.NewMacro(wire.X2, 0x65, 1, "Movie")
	seq.Steps = []record.Step{{Device: 1, Command: 3, Delay: 0xFF}, wait, {Device: 2, Command: 9, Delay: 0xFF}}
	m := &hubsim.Model{
		Info:       &record.HubInfo{Marker: 0x64, Model: 0x03, Firmware: 8, Name: "X2 HUB"},
		Devices:    []*record.Entity{tv, avr},
		Activities: []*record.Entity{act},
		Commands:   map[byte][]*record.Command{1: {command(1, 3, "Menu")}, 2: {command(2, 5, "Volume Up"), command(2, 8, "HDMI 1"), command(2, 9, "HDMI 2")}},
		Keymaps: map[byte][]record.Binding{0x65: {
			{Entity: 0x65, Button: record.ButtonMenu, Short: record.Press{Device: 1, Command: 3}, Long: record.Press{Device: 0x65, Command: 1}},
		}},
		Macros:  map[byte][]*record.Macro{0x65: {on, seq}},
		Inputs:  map[byte]*record.Inputs{2: in},
		Members: map[byte][]byte{0x65: {2, 1}},
	}
	ctx := context.Background()
	c, err := hub.Open(ctx, hubsim.Pipe(hubsim.FromModel(m)), hub.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestActivityExport(t *testing.T) {
	ctx := context.Background()
	c := activityHub(t)
	st, err := profile.ReadActivity(ctx, c, 0x65)
	if err != nil {
		t.Fatal(err)
	}
	a, err := profile.ActivityFromHub(st)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := a.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	const want = `activity: Watch TV
id: 101
devices:
  - device: AVR
    input: HDMI 2
  - device: TV
buttons:
  Menu: {short: 'TV: Menu', long: Movie}
power_on:
  - power on: AVR
  - wait: 1
  - power on: TV
  - input: AVR
  - input: TV
macros:
  - name: Movie
    steps:
      - TV: Menu
      - wait: 1
      - AVR: HDMI 2
`
	if buf.String() != want {
		t.Fatalf("exported\n%s\nwant\n%s", buf.String(), want)
	}
	back, err := profile.LoadActivity(strings.NewReader(want))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(back) != fmt.Sprint(a) {
		t.Fatalf("loaded %+v\nwant %+v", back, a)
	}
	for _, bad := range []string{
		"activity: A\ndevices: []\n",
		"activity: A\ndevices: [{device: TV}]\npower_on: [{power on: AVR}]\n",
		"activity: A\ndevices: [{device: TV}]\nbuttons: {OK: 'AVR: Menu'}\n",
		"activity: A\ndevices: [{device: TV}]\npower_on: [{wait: 255}]\n",
		"activity: A\ndevices: [{device: TV}]\npower_on: [{TV: Menu, wait: 1}]\n",
	} {
		if _, err := profile.LoadActivity(strings.NewReader(bad)); err == nil {
			t.Errorf("loaded %q", bad)
		}
	}
}

// inputs: [] says the device switches no inputs: an empty page and input
// mode 2, as the app wrote for the Ugoos; export gives it back.
func TestNoInputs(t *testing.T) {
	ctx := context.Background()
	c := simulated(t)
	d, err := profile.Load(strings.NewReader(aetherion + "inputs: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Inputs == nil || len(d.Inputs) != 0 {
		t.Fatalf("inputs %#v", d.Inputs)
	}
	st, err := profile.Read(ctx, c, 4)
	if err != nil {
		t.Fatal(err)
	}
	changes, _, err := profile.Plan(d, st, false)
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for _, ch := range changes {
		plan = append(plan, ch.String())
	}
	got := strings.Join(plan, "\n")
	if !strings.Contains(got, "inputs      none: the device does not switch inputs") || !strings.Contains(got, "input mode 2") {
		t.Fatalf("plan:\n%s", got)
	}
	if err := profile.Apply(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	if st, err = profile.Read(ctx, c, 4); err != nil {
		t.Fatal(err)
	}
	if changes, _, _ := profile.Plan(d, st, false); len(changes) != 0 {
		t.Fatalf("applied, still %v", changes)
	}
	if st.Inputs == nil || st.Inputs.Mode != record.InputsNone || len(st.Inputs.Entries) != 0 {
		t.Fatalf("inputs page %+v", st.Inputs)
	}
	exported, err := profile.FromHub(st.Entity, st)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := exported.Encode(&out); err != nil || !strings.Contains(out.String(), "\ninputs: []\n") {
		t.Fatalf("exported %v:\n%s", err, out.String())
	}
}

// An exported activity plans no changes; edits plan and apply, and plan
// nothing once applied; a profile creates a new activity.
func TestActivityApply(t *testing.T) {
	ctx := context.Background()
	c := activityHub(t)
	plan := func(a *profile.Activity, id byte, prune bool) []profile.ActivityChange {
		t.Helper()
		st, err := profile.ReadActivity(ctx, c, id)
		if err != nil {
			t.Fatal(err)
		}
		changes, err := profile.PlanActivity(a, st, prune)
		if err != nil {
			t.Fatal(err)
		}
		return changes
	}
	st, err := profile.ReadActivity(ctx, c, 0x65)
	if err != nil {
		t.Fatal(err)
	}
	a, err := profile.ActivityFromHub(st)
	if err != nil {
		t.Fatal(err)
	}
	if changes := plan(a, 0x65, false); len(changes) != 0 {
		t.Fatalf("exported, plans %v", changes)
	}

	edited := `activity: Watch Films
id: 101
devices:
  - {device: AVR, input: HDMI 1}
  - {device: TV}
buttons:
  Menu: {short: 'TV: Menu', long: Movie}
  OK: Lights
  Vol+: 'AVR: Volume Up'
macros:
  - name: Lights
    steps:
      - AVR: HDMI 2
      - wait: 2
      - TV: Menu
  - name: Movie
    steps:
      - TV: Menu
`
	a, err = profile.LoadActivity(strings.NewReader(edited))
	if err != nil {
		t.Fatal(err)
	}
	changes := plan(a, 0x65, false)
	var got []string
	for _, ch := range changes {
		got = append(got, ch.String())
	}
	want := []string{
		"macro       rewrite POWER_ON, 5 steps", // the AVR's input
		`macro       add "Lights", 3 steps`,
		"macro       rewrite Movie, 1 steps",
		"order       2 macros and favorites",
		`button      OK -> "Lights"`,
		`button      Vol+ -> "AVR: Volume Up"`,
		"sync        activity 101 to the remotes",
		`record      rename activity "Watch TV" -> "Watch Films"`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("plan:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if err := profile.ApplyActivity(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	if changes := plan(a, 0x65, false); len(changes) != 0 {
		t.Fatalf("applied, still %v", changes)
	}
	st, _ = profile.ReadActivity(ctx, c, 0x65)
	for _, b := range st.Keymap {
		if b.Button == record.ButtonOK && (b.Short.Device != 0x65 || b.Short.Command != 2) {
			t.Fatalf("OK runs %+v, not the new macro", b.Short)
		}
	}
	if len(st.Order) != 2 || st.Order[0] != (record.Place{Command: 2, Position: 1}) {
		t.Fatalf("order %v", st.Order)
	}

	// Dropping a macro keeps it, unless pruned.
	a.Macros = a.Macros[:1]
	a.Buttons["Menu"] = profile.Key{Short: "TV: Menu"}
	if changes := plan(a, 0x65, false); len(changes) != 2 || changes[0].Kind != profile.ActBind {
		t.Fatalf("plan without Movie: %v", changes)
	}
	if changes := plan(a, 0x65, true); len(changes) != 4 || changes[0].Kind != profile.ActRemoveMacro || changes[1].Kind != profile.ActOrder {
		t.Fatalf("pruned: %v", changes)
	}

	// A new activity, with the app's power macros.
	created := `activity: Games
devices:
  - {device: TV}
  - {device: AVR, input: HDMI 2}
buttons:
  Vol+: 'AVR: Volume Up'
macros:
  - name: Loud
    steps: [{AVR: Volume Up}, {wait: 1}, {AVR: Volume Up}]
`
	g, err := profile.LoadActivity(strings.NewReader(created))
	if err != nil {
		t.Fatal(err)
	}
	id, err := profile.CreateActivity(ctx, c, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if changes := plan(g, id, false); len(changes) != 0 {
		t.Fatalf("created, still %v", changes)
	}
	st, _ = profile.ReadActivity(ctx, c, id)
	if len(st.Members) != 2 || st.Members[0].ID != 1 {
		t.Fatalf("members %v", st.Members)
	}
	for _, m := range st.Macros {
		if m.ID == record.MacroPowerOn && (len(m.Steps) != 8 || m.Steps[6].Command != 0xC5 || m.Steps[6].Duration != 2) {
			t.Fatalf("POWER_ON %+v", m.Steps)
		}
	}

	bad := `activity: Bad
devices: [{device: TV, input: Nope}]
`
	b, _ := profile.LoadActivity(strings.NewReader(bad))
	if _, err := profile.CreateActivity(ctx, c, b, nil); err == nil {
		t.Fatal("created with an unknown input")
	}
	if acts, _ := c.Activities(ctx); len(acts) != 2 {
		t.Fatalf("%d activities: a failed create left one", len(acts))
	}
}

// A device's macros live as copies in its activities: applying the
// device's profile writes them, export reads them back, an activity's
// keys run them as "Device: Macro", and an activity the device joins or
// leaves gains or loses them.
func TestDeviceMacros(t *testing.T) {
	ctx := context.Background()
	c := activityHub(t)
	const tv = `device: TV
ir: {protocol: NEC, system: 0x00CE}
commands:
  - {name: Menu, code: 0x10}
  - {name: Back, code: 0x11}
macros:
  - name: Menu Back
    steps:
      - Menu
      - {wait: 2}
      - {send: Back, hold: 3}
`
	d, err := profile.Load(strings.NewReader(tv))
	if err != nil {
		t.Fatal(err)
	}
	cmds, _ := c.Commands(ctx, 1)
	data, _ := record.Descriptor("P:NEC R:38400 D:0 S:206 F:16")
	if err := c.WriteCommand(ctx, cmds[0], data); err != nil {
		t.Fatal(err)
	}
	plan := func() []profile.Change {
		t.Helper()
		st, err := profile.Read(ctx, c, 1)
		if err != nil {
			t.Fatal(err)
		}
		changes, _, err := profile.Plan(d, st, false)
		if err != nil {
			t.Fatal(err)
		}
		return changes
	}
	changes := plan()
	var got []string
	for _, ch := range changes {
		got = append(got, ch.String())
	}
	want := []string{
		`add       1 "Back"`,
		"order       2 commands, as the profile lists them",
		"sync        device 1 to the remotes",
		`macro       add "Menu Back", 3 steps, TV's (in "Watch TV")`,
		`order       2 macros and favorites (in "Watch TV")`,
		`sync        activity 101 to the remotes (in "Watch TV")`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("plan:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if err := profile.Apply(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	if changes := plan(); len(changes) != 0 {
		t.Fatalf("applied, still %v", changes)
	}
	macros, _ := c.Macros(ctx, 0x65)
	var cp *record.Macro
	for _, m := range macros {
		if m.Label == "Menu Back" {
			cp = m
		}
	}
	if cp == nil || cp.Origin != 1 || len(cp.Steps) != 3 || cp.Steps[0].Command != 3 || cp.Steps[2].Command != 1 || cp.Steps[2].Duration != 3 || cp.Steps[1].Delay != 2 {
		t.Fatalf("the copy: %+v", cp)
	}

	// Export reads the macro back from its copy.
	st, _ := profile.Read(ctx, c, 1)
	back, err := profile.FromHub(st.Entity, st)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	_ = back.Encode(&buf)
	if !strings.Contains(buf.String(), "macros:\n  - name: Menu Back\n    steps:\n      - Menu\n      - {wait: 2}\n      - {send: Back, hold: 3}\n") {
		t.Fatalf("exported:\n%s", buf.String())
	}

	// The activity's keys run it; its profile leaves it to the device's,
	// even when pruning.
	ast, _ := profile.ReadActivity(ctx, c, 0x65)
	a, _ := profile.ActivityFromHub(ast)
	if len(a.Macros) != 1 || a.Macros[0].Name != "Movie" {
		t.Fatalf("the activity's macros: %+v", a.Macros)
	}
	a.Buttons["Red"] = profile.Key{Short: "TV: Menu Back"}
	achanges, err := profile.PlanActivity(a, ast, true)
	if err != nil || len(achanges) != 2 || achanges[0].Kind != profile.ActBind || achanges[0].Binding.Short != (record.Press{Device: 0x65, Command: cp.ID}) {
		t.Fatalf("bind: %v %v", achanges, err)
	}
	if err := profile.ApplyActivity(ctx, c, achanges, nil); err != nil {
		t.Fatal(err)
	}
	ast, _ = profile.ReadActivity(ctx, c, 0x65)
	if a, _ = profile.ActivityFromHub(ast); a.Buttons["Red"].Short != "TV: Menu Back" {
		t.Fatalf("exported Red: %q", a.Buttons["Red"].Short)
	}

	// Without the TV, the activity loses its copy.
	gone := *a
	gone.Devices = []profile.Member{{Device: "AVR", Input: "HDMI 2"}}
	gone.Buttons = profile.Buttons{"Vol+": {Short: "AVR: Volume Up"}}
	gone.Macros, gone.PowerOn, gone.PowerOff = nil, nil, nil
	achanges, err = profile.PlanActivity(&gone, ast, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(achanges, func(ch profile.ActivityChange) bool { return ch.String() == `macro       remove "Menu Back", TV's` }) {
		t.Errorf("leaving: %v", achanges)
	}

	// A new activity with the TV gets it.
	id, err := profile.CreateActivity(ctx, c, &profile.Activity{Name: "Watch More", Devices: []profile.Member{{Device: "TV"}},
		Buttons: profile.Buttons{"Red": {Short: "TV: Menu Back"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	macros, _ = c.Macros(ctx, id)
	var nc *record.Macro
	for _, m := range macros {
		if m.Label == "Menu Back" {
			nc = m
		}
	}
	if nc == nil || nc.Origin != 1 || len(nc.Steps) != 3 {
		t.Fatalf("the new activity's copy: %+v", nc)
	}
	km, _ := c.Keymap(ctx, id)
	if len(km) != 1 || km[0].Short != (record.Press{Device: id, Command: nc.ID}) {
		t.Fatalf("the new activity's Red: %+v", km)
	}
}

// A profile's icon and color rewrite the record; 0 keeps the hub's.
func TestLook(t *testing.T) {
	ctx := context.Background()
	c := activityHub(t)
	st, err := profile.ReadActivity(ctx, c, 0x65)
	if err != nil {
		t.Fatal(err)
	}
	a, err := profile.ActivityFromHub(st)
	if err != nil {
		t.Fatal(err)
	}
	icon, color := a.Icon, a.Color
	a.Icon, a.Color = 0, 0
	if changes, _ := profile.PlanActivity(a, st, false); len(changes) != 0 {
		t.Fatalf("no look, plans %v", changes)
	}
	a.Icon, a.Color = 10, 5
	changes, err := profile.PlanActivity(a, st, false)
	want := fmt.Sprintf("record      icon %v -> Projector, color %v -> green", icon, color)
	if err != nil || len(changes) != 2 || changes[0].String() != want || changes[1].Kind != profile.ActSync {
		t.Fatalf("plan %v %v, want %s", changes, err, want)
	}
	if err := profile.ApplyActivity(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	st, _ = profile.ReadActivity(ctx, c, 0x65)
	if st.Entity.Icon != 10 || st.Entity.ActivityColor() != 5 {
		t.Fatalf("activity icon %d color %d", st.Entity.Icon, st.Entity.ActivityColor())
	}
	if changes, _ := profile.PlanActivity(a, st, false); len(changes) != 0 {
		t.Fatalf("applied, still %v", changes)
	}
	a.Color = 13
	if err := a.Validate(); err == nil {
		t.Fatal("color 13 validated")
	}

	c = simulated(t)
	ds, err := profile.Read(ctx, c, 4)
	if err != nil {
		t.Fatal(err)
	}
	d, err := profile.FromHub(ds.Entity, ds)
	if err != nil {
		t.Fatal(err)
	}
	dicon, dcolor := d.Icon, d.Color
	d.Icon, d.Color = 9, 3
	dchanges, _, err := profile.Plan(d, ds, false)
	want = fmt.Sprintf(", icon %v -> Wifi router, color %v -> navy", dicon, dcolor)
	if err != nil || len(dchanges) != 2 || dchanges[0].Kind != profile.Record || !strings.HasSuffix(dchanges[0].String(), want) {
		t.Fatalf("device plan %v %v, want %s", dchanges, err, want)
	}
	if err := profile.Apply(ctx, c, dchanges, nil); err != nil {
		t.Fatal(err)
	}
	ds, _ = profile.Read(ctx, c, 4)
	tail, _ := ds.Entity.DeviceTail()
	if ds.Entity.Icon != 9 || tail.Color != 3 {
		t.Fatalf("device icon %d color %d", ds.Entity.Icon, tail.Color)
	}
	if dchanges, _, _ := profile.Plan(d, ds, false); len(dchanges) != 0 {
		t.Fatalf("device applied, still %v", dchanges)
	}
}

// Icons and colors read as names or numbers, and write as names.
func TestLookYAML(t *testing.T) {
	for _, tc := range []struct {
		in          string
		icon, color profile.Icon
		err         bool
	}{
		{in: "icon: Game Controller\ncolor: light-blue", icon: 7, color: 11},
		{in: "icon: 18\ncolor: 7", icon: 18, color: 7},
		{in: "icon: Toaster", err: true},
		{in: "color: 13", err: true},
		{in: "icon: 46", icon: 46},
	} {
		a, err := profile.LoadActivity(strings.NewReader("activity: A\ndevices: [{device: TV}]\n" + tc.in))
		if tc.err {
			if err == nil {
				t.Errorf("%q: no error", tc.in)
			}
			continue
		}
		if err != nil || a.Icon != tc.icon || profile.Icon(a.Color) != tc.color {
			t.Errorf("%q: icon %d color %d, %v", tc.in, a.Icon, a.Color, err)
		}
	}
	out, err := yaml.Marshal(&profile.Activity{Name: "A", Icon: 24, Color: 12})
	if err != nil || !strings.Contains(string(out), "icon: Front projector\ncolor: lavender\n") {
		t.Fatalf("%v:\n%s", err, out)
	}
	if out, _ := yaml.Marshal(&profile.Activity{Name: "A", Icon: 200}); !strings.Contains(string(out), "icon: 200\n") {
		t.Fatalf("unknown icon:\n%s", out)
	}
}

// Favorites are added, placed after the activity's macros, reordered,
// exported and, pruned, removed.
func TestFavorites(t *testing.T) {
	ctx := context.Background()
	c := activityHub(t)
	read := func() (*profile.ActivityState, *profile.Activity) {
		t.Helper()
		st, err := profile.ReadActivity(ctx, c, 0x65)
		if err != nil {
			t.Fatal(err)
		}
		a, err := profile.ActivityFromHub(st)
		if err != nil {
			t.Fatal(err)
		}
		return st, a
	}
	plan := func(a *profile.Activity, prune bool, want ...string) []profile.ActivityChange {
		t.Helper()
		st, _ := read()
		changes, err := profile.PlanActivity(a, st, prune)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, ch := range changes {
			got = append(got, ch.String())
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("plan:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		return changes
	}
	apply := func(changes []profile.ActivityChange) {
		t.Helper()
		if err := profile.ApplyActivity(ctx, c, changes, nil); err != nil {
			t.Fatal(err)
		}
	}

	_, a := read()
	if a.Favorites != nil {
		t.Fatalf("favorites %q", a.Favorites)
	}
	a.Favorites = profile.FavoriteList{"TV: Menu", "AVR: Volume Up"}
	apply(plan(a, false,
		`favorite    add "TV: Menu"`,
		`favorite    add "AVR: Volume Up"`,
		"order       3 macros and favorites",
		"sync        activity 101 to the remotes"))
	plan(a, false)
	st, back := read()
	if !slices.Equal(back.Favorites, a.Favorites) || len(back.Buttons) != len(a.Buttons) {
		t.Fatalf("exported favorites %q, buttons %v", back.Favorites, back.Buttons)
	}
	// They share the macros' ids, and follow them on the list.
	if len(st.Order) != 3 || st.Order[0].Command != 1 || st.Order[1].Command == 1 {
		t.Fatalf("order %v", st.Order)
	}

	a.Favorites = profile.FavoriteList{"AVR: Volume Up", "TV: Menu"}
	apply(plan(a, false, "order       3 macros and favorites", "sync        activity 101 to the remotes"))
	if _, back := read(); !slices.Equal(back.Favorites, a.Favorites) {
		t.Fatalf("reordered %q", back.Favorites)
	}

	a.Favorites = profile.FavoriteList{"TV: Menu"}
	plan(a, false, "order       3 macros and favorites", "sync        activity 101 to the remotes")
	apply(plan(a, true,
		`favorite    remove "AVR: Volume Up"`,
		"order       2 macros and favorites",
		"sync        activity 101 to the remotes"))
	if _, back := read(); !slices.Equal(back.Favorites, a.Favorites) {
		t.Fatalf("pruned %q", back.Favorites)
	}

	a.Favorites = profile.FavoriteList{"TV: Menu", "TV: Nothing"}
	if st, _ := read(); true {
		if _, err := profile.PlanActivity(a, st, false); err == nil {
			t.Fatal("an unknown command planned")
		}
	}
	a.Favorites = profile.FavoriteList{"Lamp: On"}
	if err := a.Validate(); err == nil {
		t.Fatal("a favorite of no member validated")
	}
}

// With prune, the keys the profile lacks are unbound; without, they stay.
func TestUnbind(t *testing.T) {
	ctx := context.Background()
	c := activityHub(t)
	st, err := profile.ReadActivity(ctx, c, 0x65)
	if err != nil {
		t.Fatal(err)
	}
	a, err := profile.ActivityFromHub(st)
	if err != nil {
		t.Fatal(err)
	}
	a.Favorites = profile.FavoriteList{"TV: Menu"}
	changes, _ := profile.PlanActivity(a, st, false)
	if err := profile.ApplyActivity(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	delete(a.Buttons, "Menu")
	st, _ = profile.ReadActivity(ctx, c, 0x65)
	if changes, _ := profile.PlanActivity(a, st, false); len(changes) != 0 {
		t.Fatalf("unpruned: %v", changes)
	}
	changes, err = profile.PlanActivity(a, st, true)
	if err != nil || len(changes) != 2 || changes[0].String() != "button      Menu unbound" || changes[1].Kind != profile.ActSync {
		t.Fatalf("pruned: %v %v", changes, err)
	}
	if err := profile.ApplyActivity(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	st, _ = profile.ReadActivity(ctx, c, 0x65)
	if back, _ := profile.ActivityFromHub(st); len(back.Buttons) != 0 || len(back.Favorites) != 1 {
		t.Fatalf("after: buttons %v, favorites %q", back.Buttons, back.Favorites)
	}
	if err := c.UnbindKey(ctx, 1, record.Button(0x05)); err == nil {
		t.Fatal("unbound a favorite slot as a key")
	}
}

// A device of raw IR commands (learned, or from timings) is created like
// any other; a command of other data (Bluetooth) is refused.
func TestCreateRaw(t *testing.T) {
	ctx := context.Background()
	c := simulated(t)
	raw, err := irgen.RC5(0, 12, false).Encode()
	if err != nil {
		t.Fatal(err)
	}
	d := &profile.Device{Name: "ZZ Raw", Commands: []profile.Command{{Name: "Power", Data: hex.EncodeToString(raw)}}}
	id, err := profile.Create(ctx, c, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := profile.Read(ctx, c, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Commands) != 1 || st.Commands[0].Type != record.ClassIR || !bytes.Equal(st.Data[st.Commands[0].ID], raw) {
		t.Fatalf("on the hub: %+v", st.Commands)
	}
	if changes, _, err := profile.Plan(d, st, true); err != nil || len(changes) != 0 {
		t.Fatalf("after the create: %v %v", changes, err)
	}
	bt := &profile.Device{Name: "ZZ BT", Commands: []profile.Command{{Name: "Home", Data: "0c0111"}}}
	if _, err := profile.Create(ctx, c, bt, nil); err == nil {
		t.Error("created a device of Bluetooth data")
	}
}

// A device's category reads and writes by name or number, is exported,
// changed by apply and set by create.
func TestCategory(t *testing.T) {
	var d profile.Device
	if err := yaml.Unmarshal([]byte("device: R\ncategory: receiver\ncommands: []\n"), &d); err != nil || d.Category != 7 {
		t.Fatalf("category %d, %v", d.Category, err)
	}
	if err := yaml.Unmarshal([]byte("device: R\ncategory: Toaster\ncommands: []\n"), &d); err == nil {
		t.Error("an unknown category's name read")
	}
	if out, _ := yaml.Marshal(&profile.Device{Name: "P", Category: 6}); !strings.Contains(string(out), "category: Projector\n") {
		t.Errorf("written:\n%s", out)
	}
	if err := yaml.Unmarshal([]byte("device: U\ncategory: media player\ncommands: []\n"), &d); err != nil || d.Category != 3 {
		t.Errorf("media player: %d, %v", d.Category, err)
	}
	if out, _ := yaml.Marshal(&profile.Device{Name: "P", Category: 40}); !strings.Contains(string(out), "category: 40\n") {
		t.Errorf("written:\n%s", out)
	}

	ctx := context.Background()
	c := simulated(t)
	ds, err := profile.Read(ctx, c, 4)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := profile.FromHub(ds.Entity, ds)
	if err != nil || dev.Category != profile.Category(ds.Entity.Type) {
		t.Fatalf("exported category %d, the hub's %d: %v", dev.Category, ds.Entity.Type, err)
	}
	old := dev.Category
	dev.Category = 7
	changes, _, err := profile.Plan(dev, ds, false)
	want := fmt.Sprintf(", category %v -> Receiver", old)
	if err != nil || len(changes) != 2 || !strings.HasSuffix(changes[0].String(), want) {
		t.Fatalf("plan %v %v, want %s", changes, err, want)
	}
	if err := profile.Apply(ctx, c, changes, nil); err != nil {
		t.Fatal(err)
	}
	ds, _ = profile.Read(ctx, c, 4)
	if ds.Entity.Type != 7 {
		t.Fatalf("type %d after apply", ds.Entity.Type)
	}
	if changes, _, _ := profile.Plan(dev, ds, false); len(changes) != 0 {
		t.Fatalf("applied, still %v", changes)
	}

	nd, err := profile.Load(strings.NewReader(aetherion))
	if err != nil {
		t.Fatal(err)
	}
	nd.Name, nd.Category = "ZZ Test", 6
	id, err := profile.Create(ctx, c, nd, nil)
	if err != nil {
		t.Fatal(err)
	}
	devs, _ := c.Devices(ctx)
	for _, e := range devs {
		if e.ID == id && e.Type != 6 {
			t.Errorf("created with type %d", e.Type)
		}
	}
}
