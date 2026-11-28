package webapp

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
)

// With a hub as slow as a real one, views seen once open at once, and a
// key press does not read the lists again.
func TestCachedViewsAreFast(t *testing.T) {
	opts, err := Demo(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	demoLatency = 20 * time.Millisecond
	t.Cleanup(func() { demoLatency = 0 })
	s := New(opts)
	ts := httptest.NewServer(s)
	defer ts.Close()
	defer s.Close()
	timed := func(method, path string, body any) time.Duration {
		start := time.Now()
		if c := call(t, ts, method, path, body, nil); c != 200 {
			t.Fatalf("%s %s: %d", method, path, c)
		}
		return time.Since(start)
	}
	for _, p := range []string{"entities/101/remote", "devices/1/profile"} {
		first, again := timed("GET", p, nil), timed("GET", p, nil)
		t.Logf("%s: %v, then %v", p, first.Round(time.Millisecond), again.Round(time.Millisecond))
		if again > first/5 {
			t.Errorf("%s: %v the second time, %v the first", p, again, first)
		}
	}
	press := timed("POST", "entities/101/press", map[string]any{"button": "Vol+"})
	t.Logf("press: %v", press.Round(time.Millisecond))
}

// After the overview, the whole hub is read into the cache in the
// background: a device's editor and an activity's then open at once.
func TestWarmUp(t *testing.T) {
	opts, err := Demo(context.Background(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	demoLatency = 5 * time.Millisecond
	t.Cleanup(func() { demoLatency = 0 })
	s := New(opts)
	ts := httptest.NewServer(s)
	defer ts.Close()
	defer s.Close()
	call(t, ts, "GET", "overview", nil, nil)
	deadline := time.Now().Add(30 * time.Second)
	for {
		s.mu.Lock()
		done := !s.warming && !s.warmed.IsZero()
		s.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the warm-up did not end")
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, p := range []string{"devices/2/profile", "activities/101/profile", "entities/3/remote"} {
		start := time.Now()
		if c := call(t, ts, "GET", p, nil, nil); c != 200 {
			t.Fatalf("%s: %d", p, c)
		}
		if d := time.Since(start); d > 100*time.Millisecond {
			t.Errorf("%s took %v after the warm-up", p, d)
		}
	}
}
