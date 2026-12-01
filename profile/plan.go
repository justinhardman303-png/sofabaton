package profile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/record"
	"github.com/brunoga/sofabaton/wire"
)

// ChangeKind is what a Change does.
type ChangeKind int

const (
	// Add writes a new command.
	Add ChangeKind = iota + 1
	// Update rewrites a command in place: a new name, a new signal or
	// both. Its id, code and the bindings to it stay.
	Update
	// Remove deletes a command the profile does not have.
	Remove
	// Reorder writes the order of the device's page on the remote.
	Reorder
	// Bind writes a key's binding.
	Bind
	// Unbind clears a key the profile does not bind (with prune).
	Unbind
	// PowerMacro writes a power macro.
	PowerMacro
	// Inputs writes the device's inputs page.
	Inputs
	// Record rewrites the device's record: its name and brand, its power
	// and input modes. Activities refer to the device by id, so a rename
	// keeps them.
	Record
	// Sync updates the remotes' copy of the device.
	Sync
	// InActivity changes an activity with the device: the copies of the
	// device's macros (Act), in the activity named Activity.
	InActivity
)

func (k ChangeKind) String() string {
	switch k {
	case Add:
		return "add"
	case Update:
		return "update"
	case Remove:
		return "remove"
	case Reorder:
		return "order"
	case Bind:
		return "button"
	case Unbind:
		return "unbind"
	case PowerMacro:
		return "macro"
	case Inputs:
		return "inputs"
	case Record:
		return "record"
	case Sync:
		return "sync"
	case InActivity:
		return "activity"
	}
	return fmt.Sprintf("ChangeKind(%d)", int(k))
}

// Change is one step of a plan.
type Change struct {
	Kind ChangeKind
	// Command is the hub's command for Update and Remove; for Add, the
	// command to write (its id the next free one).
	Command *record.Command
	// Name and Data are the command's new name and signal (Add, Update).
	Name string
	Data []byte
	// Renamed and Recoded tell what an Update changes.
	Renamed, Recoded bool
	// Device and Order are the device and its new order (Reorder).
	Device byte
	Order  []record.Place
	// Binding is the key's new binding (Bind), or the one cleared
	// (Unbind); Key names its commands.
	Binding record.Binding
	Key     Key
	// Macro is the new power macro (PowerMacro), running Name.
	Macro *record.Macro
	// Page is the new inputs page (Inputs), selected by Names.
	Page  *record.Inputs
	Names []string
	// Entity is the device's new record (Record); Renamed tells whether
	// its name or brand changes, from Name.
	Entity *record.Entity
	// Look describes a Record's change of icon and color.
	Look string
	// Activity and Act are an activity's name and its change
	// (InActivity).
	Activity string
	Act      ActivityChange
}

func (c Change) String() string {
	switch c.Kind {
	case Add:
		return fmt.Sprintf("add     %3d %q", c.Command.ID, c.Name)
	case Update:
		var what []string
		if c.Renamed {
			what = append(what, fmt.Sprintf("rename %q -> %q", c.Command.Label, c.Name))
		}
		if c.Recoded {
			what = append(what, "new signal")
		}
		return fmt.Sprintf("update  %3d %s", c.Command.ID, strings.Join(what, ", "))
	case Remove:
		return fmt.Sprintf("remove  %3d %q", c.Command.ID, c.Command.Label)
	case Reorder:
		return fmt.Sprintf("order       %d commands, as the profile lists them", len(c.Order))
	case Bind:
		if c.Key.Short == "" {
			return fmt.Sprintf("button      %v -> hold only %q", c.Binding.Button, c.Key.Long)
		}
		s := fmt.Sprintf("button      %v -> %q", c.Binding.Button, c.Key.Short)
		if c.Key.Long != "" {
			s += fmt.Sprintf(", long %q", c.Key.Long)
		}
		return s
	case Unbind:
		return fmt.Sprintf("button      %v unbound", c.Binding.Button)
	case PowerMacro:
		if len(c.Macro.Steps) == 1 {
			return fmt.Sprintf("macro       %s -> %q", c.Macro.Label, c.Name)
		}
		return fmt.Sprintf("macro       %s -> %s", c.Macro.Label, c.Name)
	case Inputs:
		if len(c.Names) == 0 {
			return "inputs      none: the device does not switch inputs"
		}
		return fmt.Sprintf("inputs      %q", c.Names)
	case Record:
		t, _ := c.Entity.DeviceTail()
		s := fmt.Sprintf("record      power mode %d style %d, input mode %d", t.PowerMode, t.PowerStyle, t.InputMode)
		if c.Renamed {
			s = fmt.Sprintf("record      rename device %q -> %q (brand %q), power mode %d style %d, input mode %d", c.Name, c.Entity.Name, c.Entity.Brand, t.PowerMode, t.PowerStyle, t.InputMode)
		}
		return s + c.Look
	case Sync:
		return fmt.Sprintf("sync        device %d to the remotes", c.Device)
	case InActivity:
		return fmt.Sprintf("%v (in %q)", c.Act, c.Activity)
	}
	return c.Kind.String()
}

// State is what a hub holds for one device: its commands, their signal
// data by command id, their order on the remote (nil when the device has
// none), the device's key bindings, its macros, its record and its
// inputs page (nil when it has none).
type State struct {
	Variant  wire.Variant
	Device   byte
	Commands []*record.Command
	Data     map[byte][]byte
	Order    []record.Place
	Keymap   []record.Binding
	Macros   []*record.Macro
	Entity   *record.Entity
	Inputs   *record.Inputs
	// Activities are the activities with the device, which hold the
	// copies of its macros.
	Activities []*DeviceActivity
}

// DeviceActivity is an activity with the device: its record, macros and
// the order of its list on the remote.
type DeviceActivity struct {
	Entity *record.Entity
	Macros []*record.Macro
	Order  []record.Place
}

// Read reads a device's state from a hub: its command list, each
// command's data, its order, its keymap, its macros, its record, its
// inputs and the activities with it.
//
// A device the hub says has no commands (hub.ErrNotFound) has none if it
// has no keys either, as a device just created; one with keys, which run
// commands, is the hub answering wrongly, as our X2 once did, and an
// error, to read again.
func Read(ctx context.Context, c *hub.Client, device byte) (*State, error) {
	cmds, err := c.Commands(ctx, device)
	none := errors.Is(err, hub.ErrNotFound)
	if err != nil && !none {
		return nil, err
	}
	st := &State{Variant: c.Variant(), Device: device, Commands: cmds, Data: map[byte][]byte{}}
	devs, err := c.Devices(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range devs {
		if d.ID == device {
			st.Entity = d
		}
	}
	if st.Entity == nil {
		return nil, fmt.Errorf("profile: %w: device %d", hub.ErrNotFound, device)
	}
	if st.Inputs, err = c.Inputs(ctx, device); err != nil && !errors.Is(err, hub.ErrNotFound) {
		return nil, err
	}
	if st.Order, err = c.Order(ctx, device); err != nil && !errors.Is(err, hub.ErrNotFound) {
		return nil, err
	}
	if st.Keymap, err = c.Keymap(ctx, device); err != nil && !errors.Is(err, hub.ErrNotFound) {
		return nil, err
	}
	if none && len(st.Keymap) > 0 {
		return nil, fmt.Errorf("profile: the hub says device %d has no commands, but its keys run some: read it again", device)
	}
	if st.Macros, err = c.Macros(ctx, device); err != nil && !errors.Is(err, hub.ErrNotFound) {
		return nil, err
	}
	for _, cmd := range cmds {
		_, data, err := c.CommandData(ctx, device, cmd.ID)
		if err != nil {
			return nil, err
		}
		st.Data[cmd.ID] = data
	}
	if st.Activities, err = readDeviceActivities(ctx, c, device); err != nil {
		return nil, err
	}
	return st, nil
}

// readDeviceActivities reads the activities a device is a member of.
func readDeviceActivities(ctx context.Context, c *hub.Client, device byte) ([]*DeviceActivity, error) {
	acts, err := c.Activities(ctx)
	if errors.Is(err, hub.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []*DeviceActivity
	for _, a := range acts {
		members, err := c.Members(ctx, a.ID)
		if err != nil && !errors.Is(err, hub.ErrNotFound) {
			return nil, err
		}
		if !slices.ContainsFunc(members, func(m *record.Entity) bool { return m.ID == device }) {
			continue
		}
		da := &DeviceActivity{Entity: a}
		if da.Macros, err = c.Macros(ctx, a.ID); err != nil && !errors.Is(err, hub.ErrNotFound) {
			return nil, err
		}
		if da.Order, err = c.Order(ctx, a.ID); err != nil && !errors.Is(err, hub.ErrNotFound) {
			return nil, err
		}
		out = append(out, da)
	}
	return out, nil
}

// Plan compares a profile with a device's state on the hub and returns the
// changes that make the hub match the profile: command updates, adds and
// (with prune) removes, then the order, the key bindings, the power
// macros, the inputs page, the device's record (power and input modes)
// and, after any of them, a sync to the remotes. Commands
// are matched by exact name, then by name regardless of case, then by
// signal (a rename: several commands can share one, so names go first); the hub's commands the profile does not match are
// removed only with prune, and returned as kept otherwise, listed after
// the profile's. Keys the profile does not bind are cleared with prune,
// before any command is removed, and left as they are otherwise.
func Plan(d *Device, st *State, prune bool) (changes []Change, kept []*record.Command, err error) {
	cmds, data := st.Commands, st.Data
	if err := d.Validate(); err != nil {
		return nil, nil, err
	}
	signals := make([][]byte, len(d.Commands))
	for i, c := range d.Commands {
		if signals[i], err = c.Signal(d); err != nil {
			return nil, nil, err
		}
	}
	match := make([]*record.Command, len(d.Commands))
	claimed := map[byte]bool{}
	claim := func(i int, ok func(*record.Command) bool) {
		if match[i] != nil {
			return
		}
		for _, h := range cmds {
			if !claimed[h.ID] && ok(h) {
				match[i], claimed[h.ID] = h, true
				return
			}
		}
	}
	for i, c := range d.Commands {
		claim(i, func(h *record.Command) bool { return h.Label == c.Name })
	}
	for i, c := range d.Commands {
		claim(i, func(h *record.Command) bool { return strings.EqualFold(h.Label, c.Name) })
	}
	for i := range d.Commands {
		claim(i, func(h *record.Command) bool { return bytes.Equal(data[h.ID], signals[i]) })
	}

	if d.MQTT {
		// An MQTT command's data names it; a kept one keeps the hub's.
		for i, h := range match {
			if h != nil {
				signals[i] = data[h.ID]
			}
		}
	}
	var adds []Change
	used := append([]*record.Command(nil), cmds...)
	for i, c := range d.Commands {
		h := match[i]
		if h != nil {
			renamed, recoded := h.Label != c.Name, !bytes.Equal(data[h.ID], signals[i])
			if renamed || recoded {
				changes = append(changes, Change{Kind: Update, Command: h, Name: c.Name, Data: signals[i], Renamed: renamed, Recoded: recoded})
			}
			continue
		}
		if _, _, ok := d.addressed(); c.Data != "" && c.RF == 0 && !record.IsIR(signals[i]) && d.Bluetooth == nil && !ok {
			return nil, nil, fmt.Errorf("profile: %q: only IR commands can be added (a code, a descriptor, or raw IR data); other data is for keeping existing ones", c.Name)
		}
		id, err := hub.NextCommandID(used)
		if err != nil {
			return nil, nil, err
		}
		nc, err := record.NewCommand(st.Variant)
		if err != nil {
			return nil, nil, err
		}
		nc.Device, nc.ID, nc.Type, nc.Label = st.Device, id, record.ClassIR, c.Name
		switch {
		case c.HTTP != nil && c.HTTP.Newer():
			if st.Variant != wire.X2 {
				return nil, nil, fmt.Errorf("profile: %q: https, and requests to names, are the X2's only", c.Name)
			}
			nc.Type = record.ClassWeb
		case c.HTTP != nil:
			nc.Type = record.ClassIP
		case d.Bluetooth != nil && record.IsHIDUsage(signals[i]):
			nc.Type = record.ClassBluetooth
		case c.Hue != nil:
			nc.Type = record.ClassHue
		case d.Roku != nil:
			nc.Type = record.ClassRoku
		case d.Sonos != nil:
			nc.Type = record.ClassSonos
		case c.RF != 0:
			nc.Type, _ = hub.RFClass(c.RF) // validated
		case d.MQTT:
			nc.Type = record.ClassMQTT
			signals[i] = MQTTData(st.Device, id)
		}
		used = append(used, nc)
		adds = append(adds, Change{Kind: Add, Command: nc, Name: c.Name, Data: signals[i]})
	}
	changes = append(changes, adds...)
	if prune {
		bound := map[record.Button]bool{}
		for name := range d.Buttons {
			btn, _ := record.ParseButton(name) // validated
			bound[btn] = true
		}
		for _, r := range st.Keymap {
			if !bound[r.Button] && r.Button.IsHardKey() {
				changes = append(changes, Change{Kind: Unbind, Binding: r})
			}
		}
	}
	removed := map[byte]bool{}
	for _, id := range displayOrder(cmds, st.Order) {
		if claimed[id] {
			continue
		}
		var h *record.Command
		for _, c := range cmds {
			if c.ID == id {
				h = c
			}
		}
		if prune {
			changes = append(changes, Change{Kind: Remove, Command: h})
			removed[id] = true
		} else {
			kept = append(kept, h)
		}
	}

	// The profile's commands, at their ids to be, in its order.
	ids := make([]*record.Command, len(d.Commands))
	copy(ids, match)
	for _, a := range adds {
		ids[d.find(a.Name)] = a.Command
	}
	var after []*record.Command // what the hub will hold
	for _, c := range used {
		if !removed[c.ID] {
			after = append(after, c)
		}
	}
	want := make([]byte, 0, len(after))
	for _, c := range ids {
		want = append(want, c.ID)
	}
	for _, c := range kept {
		want = append(want, c.ID)
	}
	if !slices.Equal(want, displayOrder(after, st.Order)) {
		order := make([]record.Place, len(want))
		for i, id := range want {
			order[i] = record.Place{Command: id, Position: byte(i + 1)}
		}
		changes = append(changes, Change{Kind: Reorder, Device: st.Device, Order: order})
	}

	rows := map[record.Button]record.Binding{}
	for _, r := range st.Keymap {
		rows[r.Button] = r
	}
	press := func(name string) record.Press {
		if name == "" {
			return record.Press{}
		}
		c := ids[d.find(name)]
		return record.Press{Device: st.Device, Code: c.Code, Command: c.ID}
	}
	same := func(a, b record.Press) bool { return a.Device == b.Device && a.Command == b.Command }
	var binds []Change
	for name, k := range d.Buttons {
		btn, _ := record.ParseButton(name) // validated
		b := record.Binding{Entity: st.Device, Button: btn, Short: press(k.Short), Long: press(k.Long)}
		if r, ok := rows[btn]; ok && same(r.Short, b.Short) && same(r.Long, b.Long) {
			continue
		}
		binds = append(binds, Change{Kind: Bind, Binding: b, Key: k})
	}
	slices.SortFunc(binds, func(a, b Change) int { return int(a.Binding.Button) - int(b.Binding.Button) })
	changes = append(changes, binds...)

	if p := d.Power; p != nil {
		for _, seq := range []struct {
			id    byte
			label string
			steps PowerSteps
		}{{record.MacroPowerOn, "POWER_ON", p.On}, {record.MacroPowerOff, "POWER_OFF", p.Off}} {
			var steps []record.Step
			for _, s := range seq.steps {
				if s.Command == "" {
					steps = append(steps, waitStep(s.Seconds))
					continue
				}
				pr := press(s.Command)
				steps = append(steps, record.Step{Device: pr.Device, Command: pr.Command, Code: pr.Code, Duration: s.Hold, Delay: 0xFF})
			}
			var m *record.Macro
			for _, x := range st.Macros {
				if x.ID == seq.id {
					m = x
				}
			}
			if m != nil && samePower(m.Steps, steps) {
				continue
			}
			if m == nil {
				if m, err = record.NewMacro(st.Variant, st.Device, seq.id, seq.label); err != nil {
					return nil, nil, err
				}
			} else {
				cp := *m // keeps the hub's label slot, which it insists on
				m = &cp
			}
			m.Steps = steps
			changes = append(changes, Change{Kind: PowerMacro, Macro: m, Name: seq.steps.String()})
		}
	}

	// inputsSame is an inputs page the profile leaves as the hub has it:
	// the device's record keeps its input mode then, as the app set it.
	inputsSame, catalogInputs := false, false
	if d.Inputs != nil {
		var entries []record.InputEntry
		var names []string
		var own, cmds int
		for i, n := range d.Inputs {
			if e, ok := ownInput(st, n); ok {
				e.Ordinal = byte(i + 1)
				entries = append(entries, e)
				names = append(names, strings.TrimSpace(e.Label))
				own++
				continue
			}
			cmds++
			j := d.find(n)
			if j < 0 {
				return nil, nil, fmt.Errorf("profile: inputs: %q is not a command of the profile, nor an input the hub has", n)
			}
			pr := press(n)
			name := d.Commands[j].Name
			entries = append(entries, record.InputEntry{Command: pr.Command, Code: pr.Code, Ordinal: byte(i + 1), Label: name})
			names = append(names, name)
		}
		// A device without inputs gets an empty page, as the app writes.
		mode := record.InputsDirect
		if len(d.Inputs) == 0 {
			mode = record.InputsNone
		}
		in := st.Inputs
		// The app stores a catalog device's inputs in a mode of their own
		// (2, on our user's soundbar: entries with no command and no code,
		// which the hub sends from its catalog by ordinal). They keep it;
		// commands are not mixed in among them, as what the hub makes of
		// that is not known.
		if own > 0 && in != nil && in.Mode != record.InputsDirect && in.Mode != record.InputsNone {
			if cmds > 0 {
				return nil, nil, fmt.Errorf("profile: inputs: %s's inputs are the Sofabaton app's own, from its catalog: they can be reordered or removed, but commands cannot be added among them", d.Name)
			}
			mode, catalogInputs = in.Mode, true
		}
		inputsSame = in != nil && in.Mode == mode && sameInputs(in.Entries, entries)
		if !inputsSame {
			var page *record.Inputs
			if in != nil {
				cp := *in // keeps the control keys and favorites
				page = &cp
				page.Mode = mode
			} else if page, err = record.NewInputs(st.Variant, st.Device, mode); err != nil {
				return nil, nil, err
			}
			page.Entries = entries
			changes = append(changes, Change{Kind: Inputs, Page: page, Names: names})
		}
	}
	if e := st.Entity; e != nil {
		t, err := e.DeviceTail()
		if err != nil {
			return nil, nil, err
		}
		want := t
		// A network device keeps the fields its create left (compact),
		// and a Bluetooth device the app's (power mode 0, style 1).
		if d.Power != nil && !t.Compact && e.Class != record.ClassBluetooth {
			want.PowerMode, want.PowerStyle = powerMode, powerStyle
		}
		switch {
		case inputsSame && len(d.Inputs) > 0, catalogInputs:
		case len(d.Inputs) > 0:
			want.InputMode = record.InputsDirect
		case d.Inputs != nil:
			want.InputMode = record.InputsNoSwitch
		}
		// A compact tail holds no color: the remote draws a network device
		// grey, and its create leaves the profile's color out too.
		if d.Color != 0 && !t.Compact {
			want.Color = byte(d.Color)
		}
		renamed := e.Name != d.Name || (d.Brand != "" && e.Brand != d.Brand)
		reiconed := d.Icon != 0 && byte(d.Icon) != e.Icon
		recategorized := d.Category != 0 && byte(d.Category) != e.Type
		if want != t || renamed || reiconed || recategorized {
			ne := *e
			ne.Tail = append([]byte(nil), e.Tail...)
			if err := ne.SetDeviceTail(want); err != nil {
				return nil, nil, err
			}
			ne.Name = d.Name
			if d.Brand != "" {
				ne.Brand = d.Brand
			}
			if d.Icon != 0 {
				ne.Icon = byte(d.Icon)
			}
			look := lookChange(Icon(e.Icon), Icon(ne.Icon), Color(t.Color), Color(want.Color))
			if recategorized {
				ne.Type = byte(d.Category)
				look += fmt.Sprintf(", category %v -> %v", Category(e.Type), d.Category)
			}
			changes = append(changes, Change{Kind: Record, Entity: &ne, Renamed: renamed, Name: e.Name, Look: look})
		}
	}
	// The remotes keep their own copy of the device and do not see edits
	// until it is synced (our X2's remote kept the old names and order).
	if len(changes) > 0 {
		changes = append(changes, Change{Kind: Sync, Device: st.Device})
	}
	copies, err := d.planCopies(st, press, prune)
	if err != nil {
		return nil, nil, err
	}
	return append(changes, copies...), kept, nil
}

// The tail's power fields once the app has set a device's power up.
const (
	powerMode  = 1
	powerStyle = 3
)

// ownInput finds the input of the hub's inputs page named name that has
// a code of its own, no command of the device behind it: the app writes
// those for a device from its catalog (a soundbar's "HDMI eARC").
func ownInput(st *State, name string) (record.InputEntry, bool) {
	if st.Inputs == nil {
		return record.InputEntry{}, false
	}
	for _, e := range st.Inputs.Entries {
		if inputKey(e.Label) != inputKey(name) {
			continue
		}
		if slices.ContainsFunc(st.Commands, func(c *record.Command) bool { return c.ID == e.Command }) {
			continue
		}
		return e, true
	}
	return record.InputEntry{}, false
}

// sameInputs compares input lists by command and position: the app labels
// inputs with its catalog's names ("Hdmi1"), and those can stay.
func sameInputs(a, b []record.InputEntry) bool {
	return slices.EqualFunc(a, b, func(x, y record.InputEntry) bool {
		return x.Command == y.Command && x.Ordinal == y.Ordinal
	})
}

// Apply carries out a plan on the hub, calling done after each change.
// ctx can cancel it between changes.
func Apply(ctx context.Context, c *hub.Client, changes []Change, done func(Change)) error {
	acts := map[byte]activityApplier{}
	for _, ch := range changes {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		switch ch.Kind {
		case InActivity:
			ap, ok := acts[ch.Act.Activity]
			if !ok {
				ap = activityApplier{ids: map[string]byte{}}
				acts[ch.Act.Activity] = ap
			}
			err = ap.apply(ctx, c, ch.Act)
		case Add:
			err = c.WriteCommand(ctx, ch.Command, ch.Data)
		case Update:
			cmd := *ch.Command
			cmd.Label = ch.Name
			err = c.WriteCommand(ctx, &cmd, ch.Data)
		case Remove:
			err = c.DeleteCommand(ctx, ch.Command.Device, ch.Command.ID)
		case Reorder:
			err = c.WriteOrder(ctx, ch.Device, ch.Order)
		case Bind:
			err = c.WriteButton(ctx, ch.Binding)
		case Unbind:
			err = c.UnbindKey(ctx, ch.Binding.Entity, ch.Binding.Button)
		case PowerMacro:
			err = c.WriteMacro(ctx, ch.Macro)
		case Inputs:
			err = c.WriteInputs(ctx, ch.Page)
		case Record:
			err = c.UpdateDevice(ctx, ch.Entity)
		case Sync:
			err = c.Sync(ctx, ch.Device)
		default:
			err = fmt.Errorf("profile: unknown change %v", ch.Kind)
		}
		if err != nil {
			return fmt.Errorf("profile: %v: %w", ch, err)
		}
		if done != nil {
			done(ch)
		}
	}
	return nil
}

// samePower tells whether a power macro on the hub does what the
// profile's steps do: the same commands and waits in the same order. The
// duration byte of a command step counts only when the profile gives it
// (the hub keeps its own on the steps the app wrote).
func samePower(hub, want []record.Step) bool {
	return slices.EqualFunc(hub, want, func(x, y record.Step) bool {
		if x.IsDelay() || y.IsDelay() {
			return x.IsDelay() && y.IsDelay() && x.Delay == y.Delay
		}
		return x.Device == y.Device && x.Command == y.Command && (y.Duration == 0 || x.Duration == y.Duration)
	})
}
