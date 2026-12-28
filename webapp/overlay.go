package webapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/record"
)

// An overlay lends some of an activity's keys to one of its devices for a
// while (the projector's arrows to adjust its picture during a film), then
// gives them back. Only the short presses change: a key's long press, such
// as the hold that turns the overlay off again, keeps working.
//
// What the keys did before is saved in a file beside the config, so an
// overlay left on when Baton restarts can still be taken off.

// defaultOverlayButtons are the keys lent when a request names none: the
// ones that move around a menu.
var defaultOverlayButtons = []string{"Up", "Down", "Left", "Right", "OK", "Back", "Menu"}

// overlaySaved is an overlay's file record: the device the keys went to,
// and each key's binding before (a key with none is absent).
type overlaySaved struct {
	Device   byte             `json:"device"`
	Buttons  []record.Button  `json:"buttons"`
	Original []overlayBinding `json:"original"`
}

type overlayBinding struct {
	Button record.Button `json:"button"`
	Row    []byte        `json:"row"`
}

func (s *Server) overlayFile() string {
	if s.opts.Config == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.opts.Config), "overlays.json")
}

// overlays reads the saved overlays, keyed by activity id.
func (s *Server) overlays() (map[string]overlaySaved, error) {
	m := map[string]overlaySaved{}
	f := s.overlayFile()
	if f == "" {
		s.mu.Lock()
		for k, v := range s.overlayMem {
			m[k] = v
		}
		s.mu.Unlock()
		return m, nil
	}
	data, err := os.ReadFile(f) //nolint:gosec // G304: beside the server's own config, not from a request
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	return m, json.Unmarshal(data, &m)
}

func (s *Server) saveOverlays(m map[string]overlaySaved) error {
	f := s.overlayFile()
	if f == "" {
		s.mu.Lock()
		s.overlayMem = m
		s.mu.Unlock()
		return nil
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o750); err != nil {
		return err
	}
	tmp := f + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, f)
}

// overlayStatus answers GET /api/activities/{id}/overlay.
func (s *Server) overlayStatus(r *http.Request) (any, error) {
	aid, err := id(r)
	if err != nil {
		return nil, err
	}
	m, err := s.overlays()
	if err != nil {
		return nil, err
	}
	o, on := m[strconv.Itoa(int(aid))]
	res := map[string]any{"on": on}
	if on {
		res["device"] = o.Device
	}
	return res, nil
}

// overlayOn answers POST /api/activities/{id}/overlay: the keys named
// (by default the menu keys) run the device's own commands for them.
// Body: {"device": 7} or {"device": "NexiGo"}, and optionally
// {"buttons": ["Up", ...]} and {"press": "Menu"}, a device key to press
// once the keys are lent (to open its menu).
func (s *Server) overlayOn(r *http.Request) (any, error) {
	aid, err := id(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Device  json.RawMessage `json:"device"`
		Buttons []string        `json:"buttons"`
		Press   string          `json:"press"`
		Sync    bool            `json:"sync"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	names := req.Buttons
	if len(names) == 0 {
		names = defaultOverlayButtons
	}
	var buttons []record.Button
	for _, n := range names {
		b, err := record.ParseButton(n)
		if err != nil {
			return nil, bad("%v", err)
		}
		buttons = append(buttons, b)
	}
	var press record.Button
	if req.Press != "" {
		if press, err = record.ParseButton(req.Press); err != nil {
			return nil, bad("%v", err)
		}
	}
	key := strconv.Itoa(int(aid))
	var lent []string
	err = s.write(r, func(ctx context.Context, c *hub.Client) error {
		dev, err := overlayDevice(ctx, c, req.Device)
		if err != nil {
			return err
		}
		all, err := s.overlays()
		if err != nil {
			return err
		}
		// On already: only the press. Lending again would save the lent
		// keys as the originals.
		if o, on := all[key]; on {
			if o.Device != dev {
				return bad("the keys of activity %d are lent to device %d already", aid, o.Device)
			}
			return pressDeviceKey(ctx, c, dev, press)
		}
		act, err := c.Keymap(ctx, aid)
		if err != nil {
			return err
		}
		devKeys, err := c.Keymap(ctx, dev)
		if err != nil {
			return err
		}
		saved := overlaySaved{Device: dev, Buttons: buttons}
		var writes []record.Binding
		for _, b := range buttons {
			i := indexBinding(devKeys, b)
			if i < 0 {
				continue // the device has nothing on this key: leave it be
			}
			p := devKeys[i].Short
			if p.IsZero() {
				p = devKeys[i].Long
			}
			nb := record.Binding{Entity: aid, Button: b, Short: p}
			if j := indexBinding(act, b); j >= 0 {
				row, err := act[j].AppendBinary(nil)
				if err != nil {
					return err
				}
				saved.Original = append(saved.Original, overlayBinding{Button: b, Row: row})
				nb.Long = act[j].Long
			}
			writes = append(writes, nb)
			lent = append(lent, b.String())
		}
		if len(writes) == 0 {
			return bad("device %d has none of those keys", dev)
		}
		// Open the device's menu first: the writes below clear the read
		// cache, and a press after them would read the hub again.
		if err := pressDeviceKey(ctx, c, dev, press); err != nil {
			return err
		}
		// Saved before the writes: a write that fails half way can still
		// be undone.
		all[key] = saved
		if err := s.saveOverlays(all); err != nil {
			return err
		}
		for _, b := range writes {
			if err := c.WriteButton(ctx, b); err != nil {
				return err
			}
		}
		// The hub runs the keys: the remote only needs a sync for its
		// screen, and syncing makes it busy for a while each time.
		if req.Sync {
			return c.Sync(ctx, aid)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"on": true, "lent": lent}, nil
}

// overlayOff answers DELETE /api/activities/{id}/overlay: the keys run
// what they did before. Optionally {"press": "Back"} presses a key of the
// device first (to close its menu). Off already, it does nothing.
func (s *Server) overlayOff(r *http.Request) (any, error) {
	aid, err := id(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		Press string `json:"press"`
		Sync  bool   `json:"sync"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &req); err != nil {
			return nil, err
		}
	}
	var press record.Button
	if req.Press != "" {
		if press, err = record.ParseButton(req.Press); err != nil {
			return nil, bad("%v", err)
		}
	}
	key := strconv.Itoa(int(aid))
	err = s.write(r, func(ctx context.Context, c *hub.Client) error {
		all, err := s.overlays()
		if err != nil {
			return err
		}
		o, on := all[key]
		if !on {
			return nil
		}
		if err := pressDeviceKey(ctx, c, o.Device, press); err != nil {
			return err
		}
		for _, b := range o.Buttons {
			k := slicesIndex(o.Original, b)
			if k < 0 {
				// Lent keys with nothing before are unbound again; keys
				// the device had nothing on were never touched, and an
				// unbind of an unbound key does no harm.
				if err := c.UnbindKey(ctx, aid, b); err != nil {
					return err
				}
				continue
			}
			row, err := record.ParseBinding(o.Original[k].Row)
			if err != nil {
				return err
			}
			if err := c.WriteButton(ctx, row); err != nil {
				return err
			}
		}
		if req.Sync {
			if err := c.Sync(ctx, aid); err != nil {
				return err
			}
		}
		delete(all, key)
		return s.saveOverlays(all)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"on": false}, nil
}

func indexBinding(keys []record.Binding, b record.Button) int {
	for i, k := range keys {
		if k.Button == b {
			return i
		}
	}
	return -1
}

func slicesIndex(rows []overlayBinding, b record.Button) int {
	for i, o := range rows {
		if o.Button == b {
			return i
		}
	}
	return -1
}

// overlayDevice finds the device a request names, by id or by name.
func overlayDevice(ctx context.Context, c *hub.Client, raw json.RawMessage) (byte, error) {
	if len(raw) == 0 {
		return 0, bad("say which device gets the keys")
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		if n < 1 || n > 255 {
			return 0, bad("%d is not a device id", n)
		}
		return byte(n), nil
	}
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return 0, bad("device is an id or a name")
	}
	devs, err := c.Devices(ctx)
	if err != nil {
		return 0, err
	}
	for _, d := range devs {
		if strings.EqualFold(strings.TrimSpace(d.Name), strings.TrimSpace(name)) {
			return d.ID, nil
		}
	}
	return 0, bad("there is no device named %q", name)
}

// pressDeviceKey runs what a device's key does; no key does nothing.
func pressDeviceKey(ctx context.Context, c *hub.Client, dev byte, b record.Button) error {
	if b == 0 {
		return nil
	}
	keys, err := c.Keymap(ctx, dev)
	if err != nil {
		return err
	}
	i := indexBinding(keys, b)
	if i < 0 {
		return bad("device %d has nothing on %v", dev, b)
	}
	p := keys[i].Short
	if p.IsZero() {
		p = keys[i].Long
	}
	// The press's own command, as the hub keeps it: no need to read every
	// device's labels to find it.
	return c.Run(ctx, p.Device, []record.Step{{Device: p.Device, Command: p.Command, Code: p.Code, Delay: 0xFF}})
}
