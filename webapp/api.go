package webapp

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/brunoga/sofabaton/dump"
	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/irfile"
	"github.com/brunoga/sofabaton/profile"
	"github.com/brunoga/sofabaton/record"
	"github.com/brunoga/sofabaton/templates"
)

// meta is what the app's editors offer: the remote's keys, the icons
// (with their drawings), colors and categories.
func (s *Server) meta(*http.Request) (any, error) {
	type icon struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
		Path string `json:"path"`
	}
	type color struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
		RGB  string `json:"rgb"`
	}
	type named struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	res := struct {
		Buttons    []named  `json:"buttons"`
		Icons      []icon   `json:"icons"`
		Colors     []color  `json:"colors"`
		Categories []named  `json:"categories"`
		Protocols  []string `json:"protocols"`
	}{
		Protocols: []string{"NEC", "NECx", "DenonK", "Denon", "Sony12", "Sony15", "Sony20", "JVC", "RC6", "Samsung20", "Panasonic"},
	}
	for b := record.FirstKey; b <= record.ButtonPowerOff; b++ {
		if b.IsHardKey() {
			res.Buttons = append(res.Buttons, named{int(b), b.String()})
		}
	}
	for i := 1; i < 256; i++ {
		ic := profile.Icon(i)
		if n := ic.String(); n != fmt.Sprint(i) {
			res.Icons = append(res.Icons, icon{i, n, ic.Path()})
		}
		c := profile.Color(i)
		if n := c.String(); n != fmt.Sprint(i) {
			r, g, b := c.RGB()
			res.Colors = append(res.Colors, color{i, n, fmt.Sprintf("#%02x%02x%02x", r, g, b)})
		}
		if n := profile.Category(i).String(); n != fmt.Sprint(i) {
			res.Categories = append(res.Categories, named{i, n})
		}
	}
	return res, nil
}

// entityView is a device or activity in a list.
type entityView struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Brand string `json:"brand,omitempty"`
	Kind  string `json:"kind,omitempty"`
	Icon  int    `json:"icon,omitempty"`
	On    bool   `json:"on"`
}

func view(e *record.Entity, activity bool) entityView {
	v := entityView{ID: int(e.ID), Name: e.Name, Brand: e.Brand, Icon: int(e.Icon), On: e.PowerState != 0}
	if !activity {
		v.Kind = kind(e.Class)
	}
	return v
}

// kind names a device's class for the app.
func kind(c record.Class) string {
	switch {
	case c == record.ClassBluetooth:
		return "Bluetooth"
	case c.IsWiFi():
		return "Wi-Fi"
	case c == record.ClassIR:
		return "IR"
	}
	return c.String()
}

func sortedBySort(ents []*record.Entity) []*record.Entity {
	slices.SortStableFunc(ents, func(a, b *record.Entity) int { return int(a.Sort) - int(b.Sort) })
	return ents
}

func (s *Server) overview(r *http.Request) (any, error) {
	res := struct {
		Devices    []entityView `json:"devices"`
		Activities []entityView `json:"activities"`
	}{Devices: []entityView{}, Activities: []entityView{}}
	err := s.read(r, func(ctx context.Context, c *hub.Client) error {
		devs, err := c.Devices(ctx)
		if err != nil {
			return err
		}
		acts, err := c.Activities(ctx)
		if err != nil {
			return err
		}
		for _, d := range sortedBySort(devs) {
			res.Devices = append(res.Devices, view(d, false))
		}
		for _, a := range sortedBySort(acts) {
			res.Activities = append(res.Activities, view(a, true))
		}
		return nil
	})
	if err == nil {
		s.warm()
	}
	return res, err
}

// entity finds a device or an activity on the hub.
func entity(ctx context.Context, c *hub.Client, id byte) (e *record.Entity, activity bool, err error) {
	devs, err := c.Devices(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, d := range devs {
		if d.ID == id {
			return d, false, nil
		}
	}
	acts, err := c.Activities(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, a := range acts {
		if a.ID == id {
			return a, true, nil
		}
	}
	return nil, false, fmt.Errorf("%w: no device or activity %d (it may have been deleted)", errNotFound, id)
}

// labels resolves the commands and macros keys run to names.
type labels struct {
	ctx      context.Context
	c        *hub.Client
	names    map[byte]string
	acts     map[byte]bool
	commands map[byte][]*record.Command
	macros   map[byte][]*record.Macro
}

func newLabels(ctx context.Context, c *hub.Client) (*labels, error) {
	return &labels{ctx: ctx, c: c, commands: map[byte][]*record.Command{}, macros: map[byte][]*record.Macro{}}, nil
}

// load reads the names of the hub's devices and activities, once: a key
// press needs them only to say what ran.
func (l *labels) load() {
	if l.names != nil {
		return
	}
	l.names, l.acts = map[byte]string{}, map[byte]bool{}
	if devs, err := l.c.Devices(l.ctx); err == nil {
		for _, e := range devs {
			l.names[e.ID] = e.Name
		}
	}
	if acts, err := l.c.Activities(l.ctx); err == nil {
		for _, e := range acts {
			l.names[e.ID], l.acts[e.ID] = e.Name, true
		}
	}
}

func (l *labels) name(id byte) string { l.load(); return l.names[id] }

func (l *labels) activity(id byte) bool { l.load(); return l.acts[id] }

func (l *labels) cmds(dev byte) []*record.Command {
	if cs, ok := l.commands[dev]; ok {
		return cs
	}
	cs, err := l.c.Commands(l.ctx, dev)
	if err != nil {
		cs = nil
	}
	l.commands[dev] = cs
	return cs
}

func (l *labels) macs(e byte) []*record.Macro {
	if ms, ok := l.macros[e]; ok {
		return ms
	}
	ms, err := l.c.Macros(l.ctx, e)
	if err != nil {
		ms = nil
	}
	l.macros[e] = ms
	return ms
}

func (l *labels) command(dev, id byte) *record.Command {
	for _, c := range l.cmds(dev) {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (l *labels) macro(e, id byte) *record.Macro {
	for _, m := range l.macs(e) {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// press names what a key press of entity runs.
func (l *labels) press(entity byte, p record.Press) string {
	if p.IsZero() {
		return ""
	}
	if c := l.command(p.Device, p.Command); c != nil {
		if p.Device != entity {
			return l.name(p.Device) + ": " + c.Label
		}
		return c.Label
	}
	for _, e := range []byte{p.Device, entity} {
		if m := l.macro(e, p.Command); m != nil {
			return macroName(m, l.activity(e))
		}
	}
	return fmt.Sprintf("%s: command %d", l.name(p.Device), p.Command)
}

func macroName(m *record.Macro, activity bool) string {
	switch m.ID {
	case record.MacroPowerOn:
		if activity {
			return "Start"
		}
		return "Power on"
	case record.MacroPowerOff:
		if activity {
			return "Stop"
		}
		return "Power off"
	}
	if m.Label == "" {
		return fmt.Sprintf("Macro %d", m.ID)
	}
	return m.Label
}

// remote is what the app's remote view of a device or activity shows:
// its keys, its commands (a device's) and its macros, and an activity's
// devices.
func (s *Server) remote(r *http.Request) (any, error) {
	eid, err := id(r)
	if err != nil {
		return nil, err
	}
	type keyView struct {
		Button string `json:"button"`
		Short  string `json:"short"`
		Long   string `json:"long,omitempty"`
	}
	type cmdView struct {
		ID    int    `json:"id"`
		Label string `json:"label"`
	}
	res := struct {
		entityView
		Activity bool         `json:"activity"`
		Keys     []keyView    `json:"keys"`
		Commands []cmdView    `json:"commands"`
		Macros   []cmdView    `json:"macros"`
		Inputs   []string     `json:"inputs"`
		Members  []entityView `json:"members"`
	}{Keys: []keyView{}, Commands: []cmdView{}, Macros: []cmdView{}, Inputs: []string{}, Members: []entityView{}}
	err = s.read(r, func(ctx context.Context, c *hub.Client) error {
		e, activity, err := entity(ctx, c, eid)
		if err != nil {
			return err
		}
		res.entityView, res.Activity = view(e, activity), activity
		l, err := newLabels(ctx, c)
		if err != nil {
			return err
		}
		keys, err := c.Keymap(ctx, eid)
		if err != nil && !errors.Is(err, hub.ErrNotFound) {
			return err
		}
		slices.SortFunc(keys, func(a, b record.Binding) int { return int(a.Button) - int(b.Button) })
		for _, k := range keys {
			if !k.Button.IsHardKey() || k.Short.IsZero() && k.Long.IsZero() {
				continue
			}
			res.Keys = append(res.Keys, keyView{Button: k.Button.String(), Short: l.press(eid, k.Short), Long: l.press(eid, k.Long)})
		}
		if !activity {
			for _, cmd := range l.cmds(eid) {
				res.Commands = append(res.Commands, cmdView{int(cmd.ID), cmd.Label})
			}
			if in, err := c.Inputs(ctx, eid); err == nil {
				for _, x := range in.Entries {
					res.Inputs = append(res.Inputs, x.Label)
				}
			}
		} else {
			members, err := c.Members(ctx, eid)
			if err != nil && !errors.Is(err, hub.ErrNotFound) {
				return err
			}
			for _, m := range members {
				res.Members = append(res.Members, view(m, false))
			}
		}
		for _, m := range l.macs(eid) {
			if m.Origin != 0 {
				continue // a copy of a device's macro
			}
			res.Macros = append(res.Macros, cmdView{int(m.ID), macroName(m, activity)})
		}
		slices.SortStableFunc(res.Macros, func(a, b cmdView) int {
			rank := func(id int) int {
				if id == int(record.MacroPowerOn) || id == int(record.MacroPowerOff) {
					return id - 0x100
				}
				return id
			}
			return rank(a.ID) - rank(b.ID)
		})
		return nil
	})
	return res, err
}

// press runs a key, a command or a macro of a device or activity now.
func (s *Server) press(r *http.Request) (any, error) {
	eid, err := id(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Button  string `json:"button"`
		Long    bool   `json:"long"`
		Command *int   `json:"command"`
		Macro   *int   `json:"macro"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	var ran string
	err = s.write(r, func(ctx context.Context, c *hub.Client) error {
		l, err := newLabels(ctx, c)
		if err != nil {
			return err
		}
		switch {
		case req.Command != nil:
			cmd := l.command(eid, byte(*req.Command))
			if cmd == nil {
				return fmt.Errorf("%w: device %d has no command %d", errNotFound, eid, *req.Command)
			}
			ran = cmd.Label
			return c.Run(ctx, eid, []record.Step{hub.StepFor(cmd)})
		case req.Macro != nil:
			m := l.macro(eid, byte(*req.Macro))
			if m == nil {
				return fmt.Errorf("%w: %d has no macro %d", errNotFound, eid, *req.Macro)
			}
			ran = macroName(m, l.activity(eid))
			return runMacro(ctx, c, eid, m)
		case req.Button != "":
			b, err := record.ParseButton(req.Button)
			if err != nil {
				return bad("%v", err)
			}
			keys, err := c.Keymap(ctx, eid)
			if err != nil {
				return err
			}
			for _, k := range keys {
				if k.Button != b {
					continue
				}
				p := k.Short
				if (req.Long || p.IsZero()) && !k.Long.IsZero() {
					p = k.Long // a key with only a hold runs it on a tap too
				}
				ran = l.press(eid, p)
				return runPress(ctx, c, l, eid, p)
			}
			return fmt.Errorf("%w: nothing is bound to %s", errNotFound, req.Button)
		}
		return bad("say which button, command or macro to run")
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{"ran": ran}, nil
}

// runMacro runs a stored macro's steps now.
func runMacro(ctx context.Context, c *hub.Client, entity byte, m *record.Macro) error {
	if len(m.Steps) == 0 {
		return bad("%q has no steps", m.Label)
	}
	return c.Run(ctx, entity, m.Steps)
}

// runPress runs what a key runs: a device's command, or a macro of the
// device or of the activity.
func runPress(ctx context.Context, c *hub.Client, l *labels, entity byte, p record.Press) error {
	if cmd := l.command(p.Device, p.Command); cmd != nil {
		return c.Run(ctx, p.Device, []record.Step{hub.StepFor(cmd)})
	}
	for _, e := range []byte{p.Device, entity} {
		if m := l.macro(e, p.Command); m != nil {
			return runMacro(ctx, c, e, m)
		}
	}
	return c.Run(ctx, p.Device, []record.Step{{Device: p.Device, Command: p.Command, Code: p.Code, Delay: 0xFF}})
}

func (s *Server) sync(r *http.Request) (any, error) {
	eid, err := id(r)
	if err != nil {
		return nil, err
	}
	return nil, s.write(r, func(ctx context.Context, c *hub.Client) error { return c.Sync(ctx, eid) })
}

// profileView is a profile as the app edits it, and as YAML for its
// advanced editor.
type profileView struct {
	Profile any    `json:"profile"`
	YAML    string `json:"yaml"`
}

func deviceView(d *profile.Device) (profileView, error) {
	var b bytes.Buffer
	if err := d.Encode(&b); err != nil {
		return profileView{}, err
	}
	return profileView{Profile: d, YAML: b.String()}, nil
}

func activityView(a *profile.Activity) (profileView, error) {
	var b bytes.Buffer
	if err := a.Encode(&b); err != nil {
		return profileView{}, err
	}
	return profileView{Profile: a, YAML: b.String()}, nil
}

// profileReq is a profile sent by the app: edited (Profile) or as YAML.
type profileReq struct {
	Profile json.RawMessage `json:"profile"`
	YAML    string          `json:"yaml"`
	Prune   bool            `json:"prune"`
}

func (p profileReq) device() (*profile.Device, error) {
	if strings.TrimSpace(p.YAML) != "" {
		d, err := profile.Load(strings.NewReader(p.YAML))
		if err != nil {
			return nil, bad("%v", err)
		}
		return d, nil
	}
	if len(p.Profile) == 0 || string(p.Profile) == "null" {
		return nil, bad("the request has no profile")
	}
	var d profile.Device
	if err := json.Unmarshal(p.Profile, &d); err != nil {
		return nil, bad("the profile is not valid: %v", err)
	}
	if err := d.Validate(); err != nil {
		return nil, bad("%v", err)
	}
	return &d, nil
}

func (p profileReq) activity() (*profile.Activity, error) {
	if strings.TrimSpace(p.YAML) != "" {
		a, err := profile.LoadActivity(strings.NewReader(p.YAML))
		if err != nil {
			return nil, bad("%v", err)
		}
		return a, nil
	}
	if len(p.Profile) == 0 || string(p.Profile) == "null" {
		return nil, bad("the request has no profile")
	}
	var a profile.Activity
	if err := json.Unmarshal(p.Profile, &a); err != nil {
		return nil, bad("the profile is not valid: %v", err)
	}
	if err := a.Validate(); err != nil {
		return nil, bad("%v", err)
	}
	return &a, nil
}

func device(ctx context.Context, c *hub.Client, id byte) (*record.Entity, error) {
	e, activity, err := entity(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if activity {
		return nil, bad("%d is an activity, not a device", id)
	}
	return e, nil
}

func activity(ctx context.Context, c *hub.Client, id byte) (*record.Entity, error) {
	e, act, err := entity(ctx, c, id)
	if err != nil {
		return nil, err
	}
	if !act {
		return nil, bad("%d is a device, not an activity", id)
	}
	return e, nil
}

func (s *Server) deviceProfile(r *http.Request) (any, error) {
	did, err := id(r)
	if err != nil {
		return nil, err
	}
	var res profileView
	err = s.read(r, func(ctx context.Context, c *hub.Client) error {
		e, err := device(ctx, c, did)
		if err != nil {
			return err
		}
		st, err := profile.Read(ctx, c, did)
		if err != nil {
			return err
		}
		d, err := profile.FromHub(e, st)
		if err != nil {
			return err
		}
		res, err = deviceView(d)
		return err
	})
	return res, err
}

// planView is the changes applying a profile makes, as sentences.
type planView struct {
	Changes []string `json:"changes"`
	Kept    []string `json:"kept"`
	Done    []string `json:"done,omitempty"`
}

func (s *Server) planDevice(r *http.Request, apply bool) (any, error) {
	did, err := id(r)
	if err != nil {
		return nil, err
	}
	var req profileReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	d, err := req.device()
	if err != nil {
		return nil, err
	}
	res := planView{Changes: []string{}, Kept: []string{}}
	run := s.read
	if apply {
		run = s.write
	}
	var before change
	err = run(r, func(ctx context.Context, c *hub.Client) error {
		e, err := device(ctx, c, did)
		if err != nil {
			return err
		}
		st, err := profile.Read(ctx, c, did)
		if err != nil {
			return err
		}
		changes, kept, err := profile.Plan(d, st, req.Prune)
		if err != nil {
			return bad("%v", err)
		}
		for _, ch := range changes {
			res.Changes = append(res.Changes, ch.String())
		}
		for _, k := range kept {
			res.Kept = append(res.Kept, k.Label)
		}
		if !apply || len(changes) == 0 {
			return nil
		}
		y, err := deviceYAML(e, st)
		if err != nil {
			return err
		}
		before = change{What: fmt.Sprintf("Edited device %q", d.Name), Kind: "device", Op: "edit", Entity: int(did), Name: d.Name, Before: y}
		return profile.Apply(ctx, c, changes, func(ch profile.Change) { res.Done = append(res.Done, ch.String()) })
	})
	if apply && len(res.Done) > 0 {
		s.record(before)
	}
	if err != nil && apply && len(res.Done) > 0 {
		err = fmt.Errorf("%w (done before it failed: %s)", err, strings.Join(res.Done, "; "))
	}
	return res, err
}

func (s *Server) devicePlan(r *http.Request) (any, error)  { return s.planDevice(r, false) }
func (s *Server) deviceApply(r *http.Request) (any, error) { return s.planDevice(r, true) }

// pairWait is how long a Bluetooth device is given to pair.
const pairWait = 2 * time.Minute

func (s *Server) deviceCreate(r *http.Request) (any, error) {
	var req profileReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	d, err := req.device()
	if err != nil {
		return nil, err
	}
	var res struct {
		ID     int      `json:"id"`
		Done   []string `json:"done"`
		Paired bool     `json:"paired"`
	}
	err = s.write(r, func(ctx context.Context, c *hub.Client) error {
		devs, err := c.Devices(ctx)
		if err != nil {
			return err
		}
		for _, e := range devs {
			if strings.EqualFold(e.Name, d.Name) {
				return bad("a device named %q already exists: pick another name", d.Name)
			}
		}
		d.ID = 0
		id, err := profile.Create(ctx, c, d, func(s string) { res.Done = append(res.Done, s) })
		res.ID = int(id)
		if id != 0 {
			s.record(change{What: fmt.Sprintf("Created device %q", d.Name), Kind: "device", Op: "create", Entity: int(id), Name: d.Name})
		}
		if err != nil {
			if id != 0 {
				return fmt.Errorf("%w (device %d was left on the hub unfinished: delete it and try again)", err, id)
			}
			return err
		}
		if d.Bluetooth != nil {
			pctx, cancel := context.WithTimeout(ctx, pairWait)
			defer cancel()
			if err := c.Pair(pctx, id); err != nil {
				return fmt.Errorf("%q did not pair, and the hub keeps a new Bluetooth device only once it has paired: try again: %w", d.Name, err)
			}
			res.Paired = true
		}
		return nil
	})
	return res, err
}

func (s *Server) deviceDelete(r *http.Request) (any, error) {
	did, err := id(r)
	if err != nil {
		return nil, err
	}
	return nil, s.write(r, func(ctx context.Context, c *hub.Client) error {
		y, name, err := snapshotDevice(ctx, c, did)
		if err != nil {
			return err
		}
		if err := c.DeleteDevice(ctx, did); err != nil {
			return err
		}
		s.record(change{What: fmt.Sprintf("Deleted device %q", name), Kind: "device", Op: "delete", Entity: int(did), Name: name, Before: y})
		return nil
	})
}

// learnWait is how long the hub waits for a code to learn.
const learnWait = time.Minute

func (s *Server) learn(r *http.Request) (any, error) {
	did, err := id(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Name string `json:"name"`
		Key  string `json:"key"`
		RF   int    `json:"rf"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return nil, bad("give the new command a name")
	}
	if req.RF != 0 {
		if _, err := hub.RFClass(req.RF); err != nil {
			return nil, bad("%v", err)
		}
	}
	if req.Key != "" {
		if _, err := record.ParseButton(req.Key); err != nil {
			return nil, bad("%v", err)
		}
	}
	var res struct {
		Done     []string `json:"done"`
		Failures int      `json:"failures"`
	}
	err = s.write(r, func(ctx context.Context, c *hub.Client) error {
		e, err := device(ctx, c, did)
		if err != nil {
			return err
		}
		if e.Class.IsWiFi() {
			return bad("%q is a network device: its commands are not IR or RF", e.Name)
		}
		st, err := profile.Read(ctx, c, did)
		if err != nil {
			return err
		}
		p, err := profile.FromHub(e, st)
		if err != nil {
			return err
		}
		for _, x := range p.Commands {
			if strings.EqualFold(x.Name, req.Name) {
				return bad("%q already has a command %q", e.Name, x.Name)
			}
		}
		lctx, cancel := context.WithTimeout(ctx, learnWait)
		defer cancel()
		failed := func() { res.Failures++ }
		var data []byte
		if req.RF != 0 {
			data, err = c.LearnRF(lctx, req.RF, failed)
		} else {
			data, err = c.Learn(lctx, failed)
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return &userError{msg: "The hub did not see a code within a minute. Point the other remote at the hub, press the key once (briefly), and try again.", err: err}
			}
			return err
		}
		p.Commands = append(p.Commands, profile.Command{Name: req.Name, Data: hex.EncodeToString(data), RF: req.RF})
		if req.Key != "" {
			if p.Buttons == nil {
				p.Buttons = profile.Buttons{}
			}
			p.Buttons[req.Key] = profile.Key{Short: req.Name}
		}
		y, err := deviceYAML(e, st)
		if err != nil {
			return err
		}
		changes, _, err := profile.Plan(p, st, false)
		if err != nil {
			return err
		}
		err = profile.Apply(ctx, c, changes, func(ch profile.Change) { res.Done = append(res.Done, ch.String()) })
		if len(res.Done) > 0 {
			s.record(change{What: fmt.Sprintf("Learned %q on %q", req.Name, e.Name), Kind: "device", Op: "edit", Entity: int(did), Name: e.Name, Before: y})
		}
		return err
	})
	return res, err
}

func (s *Server) pair(r *http.Request) (any, error) {
	did, err := id(r)
	if err != nil {
		return nil, err
	}
	return nil, s.write(r, func(ctx context.Context, c *hub.Client) error {
		e, err := device(ctx, c, did)
		if err != nil {
			return err
		}
		if e.Class != record.ClassBluetooth {
			return bad("%q is not a Bluetooth device", e.Name)
		}
		pctx, cancel := context.WithTimeout(ctx, pairWait)
		defer cancel()
		if err := c.Pair(pctx, did); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return &userError{msg: fmt.Sprintf("%q did not pair within two minutes. On the device, open its Bluetooth settings and pick \"Sofabaton\". If it keeps failing, restart the hub.", e.Name), err: err}
			}
			return err
		}
		return nil
	})
}

// testCommand sends a command of a profile being edited, before it is
// applied: an IR code typed in, to try it on the device.
func (s *Server) testCommand(r *http.Request) (any, error) {
	did, err := id(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		profileReq
		Command string `json:"command"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	d, err := req.device()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(d.Commands, func(c profile.Command) bool { return c.Name == req.Command })
	if i < 0 {
		return nil, bad("the profile has no command %q", req.Command)
	}
	sig, err := d.Commands[i].Signal(d)
	if err != nil {
		return nil, bad("%v", err)
	}
	return nil, s.write(r, func(ctx context.Context, c *hub.Client) error {
		st, err := profile.Read(ctx, c, did)
		if err != nil {
			return err
		}
		// A command the hub has with the same signal is sent as itself;
		// a new one cannot be sent before it is written.
		for _, cmd := range st.Commands {
			if data, ok := st.Data[cmd.ID]; ok && bytes.Equal(data, sig) {
				return c.Run(ctx, did, []record.Step{hub.StepFor(cmd)})
			}
		}
		return bad("%q is not on the hub yet: save the device first, then try it", req.Command)
	})
}

func (s *Server) activityProfile(r *http.Request) (any, error) {
	aid, err := id(r)
	if err != nil {
		return nil, err
	}
	var res struct {
		profileView
		// Devices are the commands and inputs of the activity's
		// devices, by name, for the editor's pickers: read with the
		// activity, so the editor needs nothing more.
		Devices map[string]deviceNames `json:"devices"`
	}
	err = s.read(r, func(ctx context.Context, c *hub.Client) error {
		if _, err := activity(ctx, c, aid); err != nil {
			return err
		}
		st, err := profile.ReadActivity(ctx, c, aid)
		if err != nil {
			return err
		}
		a, err := profile.ActivityFromHub(st)
		if err != nil {
			return err
		}
		if res.profileView, err = activityView(a); err != nil {
			return err
		}
		res.Devices = map[string]deviceNames{}
		for id, name := range st.Names {
			if cmds, ok := st.Commands[id]; ok {
				res.Devices[name] = namesOf(cmds, st.Inputs[id])
			}
		}
		return nil
	})
	return res, err
}

// deviceNames are a device's commands and inputs, for pickers.
type deviceNames struct {
	Commands []string `json:"commands"`
	Inputs   []string `json:"inputs"`
}

func namesOf(cmds []*record.Command, in *record.Inputs) deviceNames {
	n := deviceNames{Commands: []string{}, Inputs: []string{}}
	for _, c := range cmds {
		n.Commands = append(n.Commands, c.Label)
	}
	if in != nil {
		for _, e := range in.Entries {
			n.Inputs = append(n.Inputs, e.Label)
		}
	}
	return n
}

// names is a device's commands and inputs: two reads, where its remote
// takes more.
func (s *Server) names(r *http.Request) (any, error) {
	did, err := id(r)
	if err != nil {
		return nil, err
	}
	var res deviceNames
	err = s.read(r, func(ctx context.Context, c *hub.Client) error {
		cmds, err := c.Commands(ctx, did)
		if err != nil && !errors.Is(err, hub.ErrNotFound) {
			return err
		}
		in, err := c.Inputs(ctx, did)
		if err != nil && !errors.Is(err, hub.ErrNotFound) {
			return err
		}
		res = namesOf(cmds, in)
		return nil
	})
	return res, err
}

func (s *Server) planActivity(r *http.Request, apply bool) (any, error) {
	aid, err := id(r)
	if err != nil {
		return nil, err
	}
	var req profileReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	a, err := req.activity()
	if err != nil {
		return nil, err
	}
	res := planView{Changes: []string{}, Kept: []string{}}
	run := s.read
	if apply {
		run = s.write
	}
	var before change
	err = run(r, func(ctx context.Context, c *hub.Client) error {
		if _, err := activity(ctx, c, aid); err != nil {
			return err
		}
		st, err := profile.ReadActivityFor(ctx, c, aid, a)
		if err != nil {
			return err
		}
		changes, err := profile.PlanActivity(a, st, req.Prune)
		if err != nil {
			return bad("%v", err)
		}
		for _, ch := range changes {
			res.Changes = append(res.Changes, ch.String())
		}
		if !apply || len(changes) == 0 {
			return nil
		}
		y, err := activityYAML(ctx, c, aid)
		if err != nil {
			return err
		}
		before = change{What: fmt.Sprintf("Edited activity %q", a.Name), Kind: "activity", Op: "edit", Entity: int(aid), Name: a.Name, Before: y}
		return profile.ApplyActivity(ctx, c, changes, func(ch profile.ActivityChange) { res.Done = append(res.Done, ch.String()) })
	})
	if apply && len(res.Done) > 0 {
		s.record(before)
	}
	if err != nil && apply && len(res.Done) > 0 {
		err = fmt.Errorf("%w (done before it failed: %s)", err, strings.Join(res.Done, "; "))
	}
	return res, err
}

// runSteps runs steps of an activity being edited, before it is saved:
// a step of its start sequence, to try it. A wait is run as itself.
func (s *Server) runSteps(r *http.Request) (any, error) {
	aid, err := id(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		profileReq
		Steps []profile.Step `json:"steps"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	a, err := req.activity()
	if err != nil {
		return nil, err
	}
	if len(req.Steps) == 0 {
		return nil, bad("say which steps to run")
	}
	return nil, s.write(r, func(ctx context.Context, c *hub.Client) error {
		st, err := profile.ReadActivityFor(ctx, c, aid, a)
		if err != nil {
			return err
		}
		steps, err := profile.ResolveSteps(a, st, req.Steps)
		if err != nil {
			return bad("%v", err)
		}
		return c.Run(ctx, aid, steps)
	})
}

func (s *Server) activityPlan(r *http.Request) (any, error)  { return s.planActivity(r, false) }
func (s *Server) activityApply(r *http.Request) (any, error) { return s.planActivity(r, true) }

func (s *Server) activityCreate(r *http.Request) (any, error) {
	var req profileReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	a, err := req.activity()
	if err != nil {
		return nil, err
	}
	var res struct {
		ID   int      `json:"id"`
		Done []string `json:"done"`
	}
	err = s.write(r, func(ctx context.Context, c *hub.Client) error {
		acts, err := c.Activities(ctx)
		if err != nil {
			return err
		}
		for _, e := range acts {
			if strings.EqualFold(e.Name, a.Name) {
				return bad("an activity named %q already exists: pick another name", a.Name)
			}
		}
		a.ID = 0
		id, err := profile.CreateActivity(ctx, c, a, func(s string) { res.Done = append(res.Done, s) })
		res.ID = int(id)
		if id != 0 {
			s.record(change{What: fmt.Sprintf("Created activity %q", a.Name), Kind: "activity", Op: "create", Entity: int(id), Name: a.Name})
		}
		if err != nil && id != 0 {
			return fmt.Errorf("%w (activity %d was left on the hub unfinished: delete it and try again)", err, id)
		}
		return err
	})
	return res, err
}

func (s *Server) activityDelete(r *http.Request) (any, error) {
	aid, err := id(r)
	if err != nil {
		return nil, err
	}
	return nil, s.write(r, func(ctx context.Context, c *hub.Client) error {
		e, err := activity(ctx, c, aid)
		if err != nil {
			return err
		}
		y, err := activityYAML(ctx, c, aid)
		if err != nil {
			return err
		}
		if err := c.DeleteActivity(ctx, aid); err != nil {
			return err
		}
		s.record(change{What: fmt.Sprintf("Deleted activity %q", e.Name), Kind: "activity", Op: "delete", Entity: int(aid), Name: e.Name, Before: y})
		return nil
	})
}

// order sets the order of the devices or activities on the remote.
func (s *Server) order(r *http.Request) (any, error) {
	var req struct {
		Activities bool  `json:"activities"`
		IDs        []int `json:"ids"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return nil, s.write(r, func(ctx context.Context, c *hub.Client) error {
		before, err := orderOf(ctx, c, req.Activities)
		if err != nil {
			return err
		}
		if err := s.setOrder(ctx, c, req.Activities, req.IDs); err != nil {
			return err
		}
		if after, err := orderOf(ctx, c, req.Activities); err == nil && !slices.Equal(before, after) {
			what := "devices"
			if req.Activities {
				what = "activities"
			}
			s.record(change{What: "Reordered the " + what, Kind: "order", Op: "order", Order: before, Activities: req.Activities})
		}
		return nil
	})
}

// setOrder puts the devices or activities in the order of ids, those
// not listed after, as they were.
func (s *Server) setOrder(ctx context.Context, c *hub.Client, activities bool, ids []int) error {
	list, sortEnts := c.Devices, c.SortDevices
	if activities {
		list, sortEnts = c.Activities, c.SortActivities
	}
	ents, err := list(ctx)
	if err != nil {
		return err
	}
	ents = sortedBySort(ents)
	var want []*record.Entity
	for _, i := range ids {
		k := slices.IndexFunc(ents, func(e *record.Entity) bool { return int(e.ID) == i })
		if k < 0 {
			return bad("no device or activity %d", i)
		}
		if slices.Contains(want, ents[k]) {
			return bad("%q is listed twice", ents[k].Name)
		}
		want = append(want, ents[k])
	}
	for _, e := range ents {
		if !slices.Contains(want, e) {
			want = append(want, e)
		}
	}
	if slices.Equal(want, ents) {
		return nil
	}
	if err := sortEnts(ctx, want); err != nil {
		return err
	}
	return c.SyncOrder(ctx)
}

// backup sends a dump of the hub as a file to download.
func (s *Server) backup(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	var name string
	err := s.read(r, func(ctx context.Context, c *hub.Client) error {
		buf.Reset()
		d, err := dump.ReadProgress(ctx, c, "sbx serve "+s.opts.Version, io.Discard, nil)
		if err != nil {
			return err
		}
		name = c.Info().Name
		return d.Write(&buf)
	})
	if err != nil {
		s.api(func(*http.Request) (any, error) { return nil, err })(w, r)
		return
	}
	file := fmt.Sprintf("sofabaton-%s-%s.json", safeName(name), time.Now().Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", file))
	_, _ = w.Write(buf.Bytes())
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return '-'
	}, s)
	if s = strings.Trim(s, "-"); s == "" {
		return "hub"
	}
	return s
}

// restore makes the hub hold what a backup holds: the plan, or, with
// apply, the changes. Bluetooth devices the hub lacks are skipped: they
// pair one at a time, from their page.
func (s *Server) restore(r *http.Request) (any, error) {
	q := r.URL.Query()
	apply, prune := q.Get("apply") == "1", q.Get("prune") == "1"
	d, err := dump.Load(http.MaxBytesReader(nil, r.Body, 64<<20))
	if err != nil {
		return nil, bad("that is not a backup sbx can read: %v", err)
	}
	src, err := d.Open(r.Context())
	if err != nil {
		return nil, bad("reading the backup: %v", err)
	}
	defer func() { _ = src.Close() }()
	res := struct {
		Name  string   `json:"name"`
		Lines []string `json:"lines"`
	}{Name: d.Info.Name, Lines: []string{}}
	say := func(s string) { res.Lines = append(res.Lines, s) }
	run := s.read
	if apply {
		run = s.write
	}
	err = run(r, func(ctx context.Context, c *hub.Client) error {
		if src.Variant() != c.Variant() {
			return bad("the backup is of an %v, the hub an %v", src.Variant(), c.Variant())
		}
		res.Lines = res.Lines[:0]
		var saved string
		if apply && s.opts.Backups != "" {
			// What the hub held before, to undo the restore.
			data, name, err := s.dumpHub(ctx, c)
			if err != nil {
				return fmt.Errorf("backing the hub up first: %w", err)
			}
			if saved, err = s.saveBackup("before-restore", data, name); err != nil {
				return fmt.Errorf("backing the hub up first: %w", err)
			}
		}
		err := profile.Restore(ctx, src, c, profile.ApplyOptions{Prune: prune, DryRun: !apply, Report: say})
		if saved != "" {
			s.record(change{What: fmt.Sprintf("Restored a backup of %q", d.Info.Name), Kind: "hub", Op: "restore", Name: saved})
		}
		return err
	})
	return res, err
}

func (s *Server) templateList(*http.Request) (any, error) {
	return templates.Names(), nil
}

func (s *Server) template(r *http.Request) (any, error) {
	name := r.PathValue("name")
	data, err := templates.Read(name)
	if err != nil {
		return nil, fmt.Errorf("%w: no template %q", errNotFound, name)
	}
	d, err := profile.LoadTemplate(data)
	if err != nil {
		return nil, err
	}
	d.From = name
	return deviceView(d)
}

// importIR makes a device's profile from a file of IR codes (Flipper,
// irdb, SmartIR, LIRC, Girr, Pronto…), uploaded as the request's body.
func (s *Server) importIR(r *http.Request) (any, error) {
	file := r.URL.Query().Get("file")
	name := r.URL.Query().Get("name")
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, 8<<20))
	if err != nil {
		return nil, bad("reading the file: %v", err)
	}
	sigs, err := irfile.Read(file, bytes.NewReader(data))
	if err != nil {
		return nil, bad("%v", err)
	}
	if name == "" {
		name = strings.ReplaceAll(strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)), "_", " ")
	}
	if name == "" {
		name = "New device"
	}
	d, skipped := irfile.Device(name, sigs)
	if len(d.Commands) == 0 {
		return nil, bad("none of the file's %d codes can be sent by the hub", len(sigs))
	}
	v, err := deviceView(d)
	if err != nil {
		return nil, err
	}
	res := struct {
		profileView
		Skipped []string `json:"skipped"`
	}{profileView: v, Skipped: []string{}}
	for _, k := range skipped {
		res.Skipped = append(res.Skipped, k.Name+": "+k.Why)
	}
	return res, nil
}

// parse turns a profile's YAML into the profile the app edits, and
// back, checking it: for the app's YAML editor.
func (s *Server) parse(r *http.Request) (any, error) {
	var req struct {
		profileReq
		Activity bool `json:"activity"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Activity {
		a, err := req.activity()
		if err != nil {
			return nil, err
		}
		return activityView(a)
	}
	d, err := req.device()
	if err != nil {
		return nil, err
	}
	return deviceView(d)
}
