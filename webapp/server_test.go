package webapp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// demo serves the demo hub.
func demo(t *testing.T) *httptest.Server {
	t.Helper()
	opts, err := Demo(context.Background(), Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	s := New(opts)
	ts := httptest.NewServer(s)
	t.Cleanup(func() { ts.Close(); _ = s.Close() })
	return ts
}

func call(t *testing.T, ts *httptest.Server, method, path string, body, out any) int {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, ts.URL+"/api/"+path, r)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s %s: %v\n%s", method, path, err, data)
		}
	}
	return res.StatusCode
}

func TestStatusAndOverview(t *testing.T) {
	ts := demo(t)
	var st struct {
		Connected bool
		Demo      bool
		Info      struct{ Name, Model string }
	}
	call(t, ts, "GET", "status", nil, &st)
	if !st.Connected || !st.Demo || st.Info.Model != "X2" {
		t.Fatalf("status %+v", st)
	}
	var ov struct{ Devices, Activities []entityView }
	call(t, ts, "GET", "overview", nil, &ov)
	if len(ov.Devices) != 3 || len(ov.Activities) != 1 {
		t.Fatalf("overview %+v", ov)
	}
}

func TestRemoteAndPress(t *testing.T) {
	ts := demo(t)
	var r struct {
		Keys    []struct{ Button, Short string }
		Macros  []struct{ ID int }
		Members []entityView
	}
	call(t, ts, "GET", "entities/101/remote", nil, &r)
	if len(r.Keys) == 0 || len(r.Members) != 3 || len(r.Macros) < 2 {
		t.Fatalf("remote %+v", r)
	}
	var ran map[string]string
	if c := call(t, ts, "POST", "entities/101/press", map[string]any{"button": "Vol+"}, &ran); c != 200 || ran["ran"] != "Receiver: Volume Up" {
		t.Fatalf("press %d %v", c, ran)
	}
	if c := call(t, ts, "POST", "entities/101/press", map[string]any{"macro": 0xC6}, &ran); c != 200 || ran["ran"] != "Start" {
		t.Fatalf("start %d %v", c, ran)
	}
	if c := call(t, ts, "POST", "entities/101/press", map[string]any{"button": "Red"}, nil); c != 404 {
		t.Fatalf("unbound key answered %d", c)
	}
}

// Editing a device: renaming a command (with the key using it) and
// removing one, through the JSON profile the app edits.
func TestDeviceEdit(t *testing.T) {
	ts := demo(t)
	var v struct {
		Profile map[string]any
	}
	call(t, ts, "GET", "devices/2/profile", nil, &v)
	cmds := v.Profile["Commands"].([]any)
	first := cmds[0].(map[string]any)
	old := first["Name"].(string)
	first["Name"] = "Renamed"
	for _, k := range v.Profile["Buttons"].(map[string]any) {
		if k.(map[string]any)["Short"] == old {
			k.(map[string]any)["Short"] = "Renamed"
		}
	}
	v.Profile["Commands"] = cmds[:len(cmds)-1]
	var plan planView
	if c := call(t, ts, "POST", "devices/2/apply", map[string]any{"profile": v.Profile, "prune": true}, &plan); c != 200 {
		t.Fatalf("apply %d %+v", c, plan)
	}
	if len(plan.Done) != 3 || !strings.Contains(plan.Done[0], "Renamed") || !strings.Contains(plan.Done[1], "remove") {
		t.Fatalf("done %q", plan.Done)
	}
	call(t, ts, "POST", "devices/2/plan", map[string]any{"profile": v.Profile, "prune": true}, &plan)
	if len(plan.Changes) != 0 {
		t.Fatalf("after applying, the plan is %q", plan.Changes)
	}
	// A key left naming the old command is refused, with why.
	var e map[string]string
	first["Name"] = "Again"
	if c := call(t, ts, "POST", "devices/2/plan", map[string]any{"profile": v.Profile}, &e); c != 400 || !strings.Contains(e["error"], "Renamed") {
		t.Fatalf("bad profile: %d %v", c, e)
	}
}

func TestActivityCreateAndEdit(t *testing.T) {
	ts := demo(t)
	a := `activity: Music
devices:
  - {device: Receiver, input: Input CBL/SAT}
buttons:
  Vol+: 'Receiver: Volume Up'
power_on:
  - power on: Receiver
  - wait: 2
  - input: Receiver
power_off:
  - power off: Receiver
`
	var res struct{ ID int }
	if c := call(t, ts, "POST", "activities", map[string]any{"yaml": a}, &res); c != 200 || res.ID == 0 {
		t.Fatalf("create %d %+v", c, res)
	}
	if c := call(t, ts, "POST", "activities", map[string]any{"yaml": a}, nil); c != 400 {
		t.Fatalf("a second activity of the same name: %d", c)
	}
	var v struct{ Profile map[string]any }
	call(t, ts, "GET", "activities/"+itoa(res.ID)+"/profile", nil, &v)
	on := v.Profile["PowerOn"].([]any)
	on[1].(map[string]any)["Seconds"] = 5
	var plan planView
	call(t, ts, "POST", "activities/"+itoa(res.ID)+"/apply", map[string]any{"profile": v.Profile, "prune": true}, &plan)
	if len(plan.Done) == 0 || !strings.Contains(plan.Done[0], "POWER_ON") {
		t.Fatalf("done %q", plan.Done)
	}
	if c := call(t, ts, "POST", "order", map[string]any{"activities": true, "ids": []int{res.ID}}, nil); c != 200 {
		t.Fatalf("order %d", c)
	}
	var ov struct{ Activities []entityView }
	call(t, ts, "GET", "overview", nil, &ov)
	if ov.Activities[0].ID != res.ID {
		t.Fatalf("order %+v", ov.Activities)
	}
	if c := call(t, ts, "DELETE", "activities/"+itoa(res.ID), nil, nil); c != 200 {
		t.Fatalf("delete %d", c)
	}
}

func TestLearn(t *testing.T) {
	ts := demo(t)
	var res struct{ Done []string }
	if c := call(t, ts, "POST", "devices/3/learn", map[string]any{"name": "Netflix", "key": "Red"}, &res); c != 200 {
		t.Fatalf("learn %d %+v", c, res)
	}
	var r struct {
		Keys []struct{ Button, Short string }
	}
	call(t, ts, "GET", "entities/3/remote", nil, &r)
	found := false
	for _, k := range r.Keys {
		found = found || k.Button == "Red" && k.Short == "Netflix"
	}
	if !found {
		t.Fatalf("keys %+v", r.Keys)
	}
}

func TestBackupRestore(t *testing.T) {
	ts := demo(t)
	res, err := http.Get(ts.URL + "/api/backup")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Disposition"), "sofabaton-Demo-Hub") {
		t.Fatalf("backup %d %v", res.StatusCode, res.Header)
	}
	res, err = http.Post(ts.URL+"/api/restore", "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var plan struct{ Lines []string }
	_ = json.NewDecoder(res.Body).Decode(&plan)
	res.Body.Close()
	if len(plan.Lines) != 4 || !strings.Contains(plan.Lines[0], "matches") {
		t.Fatalf("restore plan %q", plan.Lines)
	}
}

func TestNoHub(t *testing.T) {
	s := New(Options{})
	ts := httptest.NewServer(s)
	defer ts.Close()
	defer s.Close()
	if c := call(t, ts, "GET", "overview", nil, nil); c != http.StatusServiceUnavailable {
		t.Fatalf("overview without a hub: %d", c)
	}
	if c := call(t, ts, "POST", "hub", map[string]string{"addr": "nope"}, nil); c != 400 {
		t.Fatalf("bad address: %d", c)
	}
	res, err := http.Get(ts.URL + "/")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("app page: %v %v", err, res)
	}
	res.Body.Close()
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

// A step of an activity being edited runs before it is saved.
func TestRunSteps(t *testing.T) {
	ts := demo(t)
	var v struct{ Profile map[string]any }
	call(t, ts, "GET", "activities/101/profile", nil, &v)
	steps := []map[string]any{{"Kind": 2, "Device": "Receiver"}, {"Kind": 4, "Device": "Receiver"}, {"Kind": 1, "Seconds": 1}}
	if c := call(t, ts, "POST", "activities/101/run", map[string]any{"profile": v.Profile, "steps": steps}, nil); c != 200 {
		t.Fatalf("run %d", c)
	}
	var e map[string]string
	bad := []map[string]any{{"Kind": 0, "Device": "Receiver", "Command": "No such"}}
	if c := call(t, ts, "POST", "activities/101/run", map[string]any{"profile": v.Profile, "steps": bad}, &e); c != 400 {
		t.Fatalf("a command the device lacks: %d %v", c, e)
	}
}

// A key with only a hold saves, reads back the same, and a tap on it
// runs the hold.
func TestHoldOnlyKey(t *testing.T) {
	ts := demo(t)
	var v struct{ Profile map[string]any }
	call(t, ts, "GET", "activities/101/profile", nil, &v)
	v.Profile["Buttons"].(map[string]any)["Red"] = map[string]any{"Short": "", "Long": "Receiver: Mute"}
	var plan planView
	if c := call(t, ts, "POST", "activities/101/apply", map[string]any{"profile": v.Profile, "prune": true}, &plan); c != 200 || len(plan.Done) == 0 {
		t.Fatalf("apply %d %+v", c, plan)
	}
	call(t, ts, "GET", "activities/101/profile", nil, &v)
	red := v.Profile["Buttons"].(map[string]any)["Red"].(map[string]any)
	if red["Short"] != "" || red["Long"] != "Receiver: Mute" {
		t.Fatalf("read back %v", red)
	}
	call(t, ts, "POST", "activities/101/plan", map[string]any{"profile": v.Profile, "prune": true}, &plan)
	if len(plan.Changes) != 0 {
		t.Fatalf("plans again %q", plan.Changes)
	}
	var ran map[string]string
	if c := call(t, ts, "POST", "entities/101/press", map[string]any{"button": "Red"}, &ran); c != 200 || ran["ran"] != "Receiver: Mute" {
		t.Fatalf("tap %d %v", c, ran)
	}
}
