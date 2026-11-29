package webapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brunoga/sofabaton/dump"
	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/profile"
	"github.com/brunoga/sofabaton/record"
)

// historyLen is how many changes the history keeps.
const historyLen = 40

// A change is one of Baton's changes to the hub, with what it takes to
// undo it: the profile of the device or activity before it, or the order
// before it.
type change struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
	// What says what the change did, as the app shows it.
	What string `json:"what"`
	// Kind is "device", "activity" or "order".
	Kind string `json:"kind"`
	// Op is "edit", "create", "delete" or "order".
	Op     string `json:"op"`
	Entity int    `json:"entity,omitempty"`
	Name   string `json:"name,omitempty"`
	// Before is the profile's YAML before the change (edit, delete).
	Before string `json:"before,omitempty"`
	// Order is the ids in their order before the change; Activities says
	// whose.
	Order      []int `json:"order,omitempty"`
	Activities bool  `json:"activities,omitempty"`
	// Undone is when the change was undone.
	Undone *time.Time `json:"undone,omitempty"`
}

// history is the list of Baton's changes, newest last, kept in a file
// when the server has a place for backups.
type history struct {
	mu   sync.Mutex
	file string
	list []change
	seq  int
}

func newHistory(dir string) *history {
	h := &history{}
	if dir == "" {
		return h
	}
	h.file = filepath.Join(dir, "changes.json")
	if data, err := os.ReadFile(h.file); err == nil {
		_ = json.Unmarshal(data, &h.list)
	}
	return h
}

func (h *history) add(c change) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	c.Time = time.Now()
	c.ID = fmt.Sprintf("%d-%d", c.Time.UnixMilli(), h.seq)
	h.list = append(h.list, c)
	if len(h.list) > historyLen {
		h.list = slices.Clone(h.list[len(h.list)-historyLen:])
	}
	return h.saveLocked()
}

func (h *history) get(id string) (change, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.list {
		if c.ID == id {
			return c, true
		}
	}
	return change{}, false
}

func (h *history) markUndone(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.list {
		if h.list[i].ID == id {
			t := time.Now()
			h.list[i].Undone = &t
		}
	}
	return h.saveLocked()
}

// all is the changes, newest first.
func (h *history) all() []change {
	h.mu.Lock()
	defer h.mu.Unlock()
	res := slices.Clone(h.list)
	slices.Reverse(res)
	return res
}

func (h *history) saveLocked() error {
	if h.file == "" {
		return nil
	}
	data, err := json.MarshalIndent(h.list, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(h.file, data)
}

// writeFileAtomic writes through a temporary file, so a power cut leaves
// the old file or the new, never half.
func writeFileAtomic(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// record adds a change to the history; failing to, it logs: the change
// itself was made.
func (s *Server) record(c change) {
	if err := s.history.add(c); err != nil && s.opts.Log != nil {
		s.opts.Log.Printf("saving the history: %v", err)
	}
}

// deviceYAML is a device's profile as the hub holds it, as YAML.
func deviceYAML(e *record.Entity, st *profile.State) (string, error) {
	d, err := profile.FromHub(e, st)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := d.Encode(&b); err != nil {
		return "", err
	}
	return b.String(), nil
}

// activityYAML reads an activity's profile, as YAML.
func activityYAML(ctx context.Context, c *hub.Client, id byte) (string, error) {
	st, err := profile.ReadActivity(ctx, c, id)
	if err != nil {
		return "", err
	}
	a, err := profile.ActivityFromHub(st)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := a.Encode(&b); err != nil {
		return "", err
	}
	return b.String(), nil
}

// snapshotDevice reads a device's profile, for the history.
func snapshotDevice(ctx context.Context, c *hub.Client, id byte) (string, string, error) {
	e, err := device(ctx, c, id)
	if err != nil {
		return "", "", err
	}
	st, err := profile.Read(ctx, c, id)
	if err != nil {
		return "", "", err
	}
	y, err := deviceYAML(e, st)
	return y, e.Name, err
}

// orderOf is the ids of the devices or activities in their order.
func orderOf(ctx context.Context, c *hub.Client, activities bool) ([]int, error) {
	list := c.Devices
	if activities {
		list = c.Activities
	}
	ents, err := list(ctx)
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, e := range sortedBySort(ents) {
		ids = append(ids, int(e.ID))
	}
	return ids, nil
}

func (s *Server) historyList(*http.Request) (any, error) {
	type view struct {
		change
		Undoable bool `json:"undoable"`
	}
	res := []view{}
	for _, c := range s.history.all() {
		c.Before = "" // the list does not need them
		res = append(res, view{change: c, Undoable: c.Undone == nil})
	}
	return res, nil
}

// undo plans undoing a change of the history, or, with ?apply=1, undoes
// it. Undoing is a change too, in the history, so it can be undone.
func (s *Server) undo(r *http.Request) (any, error) {
	ch, ok := s.history.get(r.PathValue("id"))
	if !ok {
		return nil, fmt.Errorf("%w: that change is no longer in the history", errNotFound)
	}
	if ch.Undone != nil {
		return nil, bad("that change was undone already")
	}
	apply := r.URL.Query().Get("apply") == "1"
	res := planView{Changes: []string{}, Kept: []string{}}
	run := s.read
	if apply {
		run = s.write
	}
	var redo change
	err := run(r, func(ctx context.Context, c *hub.Client) error {
		switch {
		case ch.Op == "order":
			now, err := orderOf(ctx, c, ch.Activities)
			if err != nil {
				return err
			}
			what := "devices"
			if ch.Activities {
				what = "activities"
			}
			if slices.Equal(now, ch.Order) {
				return nil
			}
			res.Changes = append(res.Changes, "put the "+what+" back in their order before")
			if !apply {
				return nil
			}
			if err := s.setOrder(ctx, c, ch.Activities, ch.Order); err != nil {
				return err
			}
			redo = change{What: "Undid: " + ch.What, Kind: "order", Op: "order", Order: now, Activities: ch.Activities}
			res.Done = res.Changes
			return nil

		case ch.Kind == "device" && ch.Op == "edit":
			d, err := profile.Load(strings.NewReader(ch.Before))
			if err != nil {
				return err
			}
			e, err := device(ctx, c, byte(ch.Entity))
			if err != nil {
				return err
			}
			st, err := profile.Read(ctx, c, e.ID)
			if err != nil {
				return err
			}
			now, err := deviceYAML(e, st)
			if err != nil {
				return err
			}
			changes, _, err := profile.Plan(d, st, true)
			if err != nil {
				return bad("%v", err)
			}
			for _, x := range changes {
				res.Changes = append(res.Changes, x.String())
			}
			if !apply || len(changes) == 0 {
				return nil
			}
			redo = change{What: "Undid: " + ch.What, Kind: "device", Op: "edit", Entity: ch.Entity, Name: d.Name, Before: now}
			return profile.Apply(ctx, c, changes, func(x profile.Change) { res.Done = append(res.Done, x.String()) })

		case ch.Kind == "activity" && ch.Op == "edit":
			a, err := profile.LoadActivity(strings.NewReader(ch.Before))
			if err != nil {
				return err
			}
			if _, err := activity(ctx, c, byte(ch.Entity)); err != nil {
				return err
			}
			now, err := activityYAML(ctx, c, byte(ch.Entity))
			if err != nil {
				return err
			}
			st, err := profile.ReadActivityFor(ctx, c, byte(ch.Entity), a)
			if err != nil {
				return err
			}
			changes, err := profile.PlanActivity(a, st, true)
			if err != nil {
				return bad("%v", err)
			}
			for _, x := range changes {
				res.Changes = append(res.Changes, x.String())
			}
			if !apply || len(changes) == 0 {
				return nil
			}
			redo = change{What: "Undid: " + ch.What, Kind: "activity", Op: "edit", Entity: ch.Entity, Name: a.Name, Before: now}
			return profile.ApplyActivity(ctx, c, changes, func(x profile.ActivityChange) { res.Done = append(res.Done, x.String()) })

		case ch.Op == "create":
			e, isAct, err := entity(ctx, c, byte(ch.Entity))
			if err != nil {
				return err
			}
			if isAct != (ch.Kind == "activity") || !strings.EqualFold(e.Name, ch.Name) {
				return bad("%d is no longer %q: it was deleted, and something else took its place", ch.Entity, ch.Name)
			}
			res.Changes = append(res.Changes, fmt.Sprintf("delete %s %q", ch.Kind, e.Name))
			if !apply {
				return nil
			}
			var before string
			if isAct {
				before, err = activityYAML(ctx, c, e.ID)
				if err == nil {
					err = c.DeleteActivity(ctx, e.ID)
				}
			} else {
				before, _, err = snapshotDevice(ctx, c, e.ID)
				if err == nil {
					err = c.DeleteDevice(ctx, e.ID)
				}
			}
			if err != nil {
				return err
			}
			redo = change{What: "Undid: " + ch.What, Kind: ch.Kind, Op: "delete", Entity: ch.Entity, Name: e.Name, Before: before}
			res.Done = res.Changes
			return nil

		case ch.Op == "delete":
			if ch.Kind == "activity" {
				a, err := profile.LoadActivity(strings.NewReader(ch.Before))
				if err != nil {
					return err
				}
				acts, err := c.Activities(ctx)
				if err != nil {
					return err
				}
				if slices.ContainsFunc(acts, func(e *record.Entity) bool { return strings.EqualFold(e.Name, a.Name) }) {
					return bad("an activity named %q exists already", a.Name)
				}
				res.Changes = append(res.Changes, fmt.Sprintf("create activity %q again", a.Name))
				if !apply {
					return nil
				}
				a.ID = 0
				id, err := profile.CreateActivity(ctx, c, a, func(x string) { res.Done = append(res.Done, x) })
				if err != nil {
					return err
				}
				redo = change{What: "Undid: " + ch.What, Kind: "activity", Op: "create", Entity: int(id), Name: a.Name}
				return nil
			}
			d, err := profile.Load(strings.NewReader(ch.Before))
			if err != nil {
				return err
			}
			if d.Bluetooth != nil {
				return bad("%q is a Bluetooth device: add it again from New device, to pair it", d.Name)
			}
			devs, err := c.Devices(ctx)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(devs, func(e *record.Entity) bool { return strings.EqualFold(e.Name, d.Name) }) {
				return bad("a device named %q exists already", d.Name)
			}
			res.Changes = append(res.Changes, fmt.Sprintf("create device %q again (activities that had it need it added back)", d.Name))
			if !apply {
				return nil
			}
			d.ID = 0
			id, err := profile.Create(ctx, c, d, func(x string) { res.Done = append(res.Done, x) })
			if err != nil {
				return err
			}
			redo = change{What: "Undid: " + ch.What, Kind: "device", Op: "create", Entity: int(id), Name: d.Name}
			return nil

		case ch.Op == "restore":
			f, err := os.Open(filepath.Join(s.opts.Backups, ch.Name))
			if err != nil {
				return bad("the backup taken before the restore is gone: %v", err)
			}
			d, err := dump.Load(f)
			_ = f.Close()
			if err != nil {
				return err
			}
			src, err := d.Open(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = src.Close() }()
			say := func(x string) {
				res.Changes = append(res.Changes, x)
				if apply {
					res.Done = append(res.Done, x)
				}
			}
			return profile.Restore(ctx, src, c, profile.ApplyOptions{Prune: true, DryRun: !apply, Report: say})
		}
		return bad("Baton cannot undo that change")
	})
	if apply && err == nil {
		if redo.Op != "" {
			s.record(redo)
		}
		if err := s.history.markUndone(ch.ID); err != nil && s.opts.Log != nil {
			s.opts.Log.Printf("saving the history: %v", err)
		}
	}
	if err != nil && apply && len(res.Done) > 0 {
		err = fmt.Errorf("%w (done before it failed: %s)", err, strings.Join(res.Done, "; "))
	}
	return res, err
}

var errNoBackups = errors.New("backups are not kept: the server has no place for them")
