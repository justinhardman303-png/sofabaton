package webapp

import (
	"strconv"
	"strings"
	"testing"
)

// Lending an activity's menu keys to a device and giving them back.
func TestOverlay(t *testing.T) {
	ts := demo(t)
	keys := func(id string) map[string]string {
		var r struct {
			Keys []struct{ Button, Short, Long string }
		}
		call(t, ts, "GET", "entities/"+id+"/remote", nil, &r)
		m := map[string]string{}
		for _, k := range r.Keys {
			m[k.Button] = k.Short + "|" + k.Long
		}
		return m
	}
	var members struct{ Members []entityView }
	call(t, ts, "GET", "entities/101/remote", nil, &members)
	before := keys("101")
	var dev string
	var devKeys map[string]string
	for _, m := range members.Members {
		k := keys(itoa(m.ID))
		if _, ok := k["Up"]; ok {
			dev, devKeys = itoa(m.ID), k
			break
		}
	}
	if dev == "" {
		t.Skip("no demo device with arrows")
	}
	var res map[string]any
	if c := call(t, ts, "POST", "activities/101/overlay", map[string]any{"device": atoi(dev), "buttons": []string{"Up", "Down"}}, &res); c != 200 {
		t.Fatalf("on: %d %v", c, res)
	}
	during := keys("101")
	if got, want := short(during["Up"]), short(devKeys["Up"]); !strings.HasSuffix(got, ": "+want) && got != want {
		t.Fatalf("Up during overlay runs %q, want the device's %q", got, want)
	}
	if long(during["Up"]) != long(before["Up"]) {
		t.Fatalf("long press changed: %q -> %q", before["Up"], during["Up"])
	}
	var st map[string]any
	call(t, ts, "GET", "activities/101/overlay", nil, &st)
	if st["on"] != true {
		t.Fatalf("status %v", st)
	}
	// On again does not overwrite what was saved.
	if c := call(t, ts, "POST", "activities/101/overlay", map[string]any{"device": atoi(dev)}, nil); c != 200 {
		t.Fatalf("on again: %d", c)
	}
	if c := call(t, ts, "DELETE", "activities/101/overlay", nil, nil); c != 200 {
		t.Fatalf("off: %d", c)
	}
	after := keys("101")
	for _, b := range []string{"Up", "Down"} {
		if after[b] != before[b] {
			t.Fatalf("%s after %q, before %q", b, after[b], before[b])
		}
	}
	if c := call(t, ts, "DELETE", "activities/101/overlay", nil, nil); c != 200 {
		t.Fatalf("off again: %d", c)
	}
}

func atoi(s string) int     { n, _ := strconv.Atoi(s); return n }
func short(s string) string { a, _, _ := strings.Cut(s, "|"); return a }
func long(s string) string  { _, b, _ := strings.Cut(s, "|"); return b }
