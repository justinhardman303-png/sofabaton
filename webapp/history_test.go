package webapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type histView struct {
	ID       string
	What     string
	Undoable bool
}

// Every change goes in the history, and each can be undone: an edit, a
// delete, a create and an order; undoing one is a change in its turn.
func TestUndo(t *testing.T) {
	ts := demo(t)
	hist := func() []histView {
		var h []histView
		call(t, ts, "GET", "history", nil, &h)
		return h
	}
	undo := func(id string) planView {
		var p planView
		if c := call(t, ts, "POST", "history/"+id+"/undo", nil, &p); c != 200 || len(p.Changes) == 0 {
			t.Fatalf("undo plan %d %+v", c, p)
		}
		var done planView
		if c := call(t, ts, "POST", "history/"+id+"/undo?apply=1", nil, &done); c != 200 {
			t.Fatalf("undo %d %+v", c, done)
		}
		return done
	}

	// An edit: a command renamed, then put back.
	var v struct{ Profile map[string]any }
	call(t, ts, "GET", "devices/2/profile", nil, &v)
	cmds := v.Profile["Commands"].([]any)
	old := cmds[0].(map[string]any)["Name"].(string)
	cmds[0].(map[string]any)["Name"] = "Renamed"
	for _, k := range v.Profile["Buttons"].(map[string]any) {
		if k.(map[string]any)["Short"] == old {
			k.(map[string]any)["Short"] = "Renamed"
		}
	}
	var plan planView
	if c := call(t, ts, "POST", "devices/2/apply", map[string]any{"profile": v.Profile}, &plan); c != 200 {
		t.Fatalf("apply %d", c)
	}
	h := hist()
	if len(h) != 1 || !h[0].Undoable || !strings.Contains(h[0].What, "Edited device") {
		t.Fatalf("history %+v", h)
	}
	undo(h[0].ID)
	call(t, ts, "GET", "devices/2/profile", nil, &v)
	if n := v.Profile["Commands"].([]any)[0].(map[string]any)["Name"]; n != old {
		t.Fatalf("after undo, the first command is %q, want %q", n, old)
	}
	h = hist()
	if len(h) != 2 || h[1].Undoable || !strings.HasPrefix(h[0].What, "Undid:") {
		t.Fatalf("history after undo %+v", h)
	}

	// A create, undone, is deleted; that delete, undone, creates it again.
	a := "activity: Music\ndevices:\n  - {device: Receiver}\npower_on:\n  - power on: Receiver\npower_off:\n  - power off: Receiver\n"
	var res struct{ ID int }
	if c := call(t, ts, "POST", "activities", map[string]any{"yaml": a}, &res); c != 200 {
		t.Fatalf("create %d", c)
	}
	undo(hist()[0].ID)
	var ov struct{ Activities []entityView }
	call(t, ts, "GET", "overview", nil, &ov)
	if len(ov.Activities) != 1 {
		t.Fatalf("after undoing the create, %+v", ov.Activities)
	}
	undo(hist()[0].ID)
	call(t, ts, "GET", "overview", nil, &ov)
	if len(ov.Activities) != 2 {
		t.Fatalf("after undoing the delete, %+v", ov.Activities)
	}

	// An order.
	var before struct{ Devices []entityView }
	call(t, ts, "GET", "overview", nil, &before)
	last := before.Devices[len(before.Devices)-1].ID
	call(t, ts, "POST", "order", map[string]any{"ids": []int{last}}, nil)
	undo(hist()[0].ID)
	var after struct{ Devices []entityView }
	call(t, ts, "GET", "overview", nil, &after)
	if after.Devices[0].ID != before.Devices[0].ID {
		t.Fatalf("order after undo %+v", after.Devices)
	}

	// A change undone is not undone twice.
	if c := call(t, ts, "POST", "history/"+h[1].ID+"/undo", nil, nil); c != 400 {
		t.Fatalf("a second undo: %d", c)
	}
}

// The history and backups are kept in Options.Backups; past the number
// kept, the oldest backups go; the nightly backup is due once a night.
func TestBackupsKept(t *testing.T) {
	dir := t.TempDir()
	s := New(Options{Backups: dir, NoNightly: true})
	defer s.Close()
	now := time.Now()
	if !s.nightlyDue(now) {
		t.Fatal("no backup, and the nightly is not due")
	}
	// Older nightly backups than the number kept, a day apart.
	for i := range nightlyKeep + 2 {
		p := filepath.Join(dir, "nightly-old-"+itoa(i)+".json")
		if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		at := now.AddDate(0, 0, -2-i)
		_ = os.Chtimes(p, at, at)
	}
	if _, err := s.saveBackup("nightly", []byte("{}"), "X2 Hub"); err != nil {
		t.Fatal(err)
	}
	files := s.backupFiles()
	if len(files) != nightlyKeep || !strings.Contains(files[0].Name, "X2-Hub") {
		t.Fatalf("%d nightly backups kept, want %d: %+v", len(files), nightlyKeep, files)
	}
	if s.nightlyDue(now) {
		t.Fatal("a backup taken now, and the nightly is still due")
	}
	s.record(change{What: "Reordered the devices", Kind: "order", Op: "order"})
	if h := newHistory(dir).all(); len(h) != 1 {
		t.Fatalf("history read back %+v", h)
	}
}
