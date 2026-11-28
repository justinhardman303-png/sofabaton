package webapp

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/hubsim"
	"github.com/brunoga/sofabaton/record"
	"github.com/brunoga/sofabaton/transport"
)

func simModel() *hubsim.Model {
	return &hubsim.Model{Info: &record.HubInfo{Marker: 0x64, Model: 0x03, Firmware: 9, Name: "Living Room"}}
}

// A hub whose address changed is found again by its saved name, and the
// new address saved.
func TestHubMoved(t *testing.T) {
	m := simModel()
	oldAddr, newAddr := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("192.0.2.20")
	cfg := filepath.Join(t.TempDir(), "serve.json")
	if err := os.WriteFile(cfg, []byte(`{"hub": "192.0.2.10", "name": "Living Room"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(Options{
		Config: cfg,
		Dial: func(ctx context.Context, a netip.Addr, o hub.Options) (*hub.Client, error) {
			if a != newAddr {
				return nil, context.DeadlineExceeded
			}
			return hub.Open(ctx, hubsim.Pipe(hubsim.FromModel(m)), o)
		},
		Discover: func(context.Context) ([]transport.Announcement, error) {
			other := &record.HubInfo{Name: "Bedroom"}
			return []transport.Announcement{{Addr: netip.MustParseAddr("192.0.2.30"), Info: other}, {Addr: newAddr, Info: m.Info}}, nil
		},
	})
	ts := httptest.NewServer(s)
	defer ts.Close()
	defer s.Close()
	var st struct {
		Hub       string
		Connected bool
	}
	call(t, ts, "GET", "status", nil, &st)
	if !st.Connected || st.Hub != newAddr.String() {
		t.Fatalf("status %+v", st)
	}
	data, _ := os.ReadFile(cfg)
	if !strings.Contains(string(data), "192.0.2.20") || !strings.Contains(string(data), "Living Room") {
		t.Fatalf("saved %s", data)
	}
	if s.hubAddr() != newAddr || oldAddr == newAddr {
		t.Fatal("address not updated")
	}
}

// A hub that refuses (busy with the Sofabaton app) is not looked for
// elsewhere, and the error says what to do.
func TestHubBusy(t *testing.T) {
	looked := false
	s := New(Options{
		Hub:      netip.MustParseAddr("192.0.2.10"),
		Dial:     func(context.Context, netip.Addr, hub.Options) (*hub.Client, error) { return nil, transport.ErrRefused },
		Discover: func(context.Context) ([]transport.Announcement, error) { looked = true; return nil, nil },
	})
	ts := httptest.NewServer(s)
	defer ts.Close()
	defer s.Close()
	var st struct {
		Connected bool
		Error     string
	}
	call(t, ts, "GET", "status", nil, &st)
	if st.Connected || looked || !strings.Contains(st.Error, "close the Sofabaton app") {
		t.Fatalf("status %+v, looked %v", st, looked)
	}
}

// The status answers at once while a long change holds the connection.
func TestStatusWhileBusy(t *testing.T) {
	m := simModel()
	s := New(Options{
		Hub: netip.MustParseAddr("192.0.2.10"),
		Dial: func(ctx context.Context, _ netip.Addr, o hub.Options) (*hub.Client, error) {
			return hub.Open(ctx, hubsim.Pipe(hubsim.FromModel(m)), o)
		},
	})
	ts := httptest.NewServer(s)
	defer ts.Close()
	defer s.Close()
	call(t, ts, "GET", "status", nil, nil) // connect
	hold, release := make(chan struct{}), make(chan struct{})
	go func() {
		_ = s.conn.do(context.Background(), false, func(*hub.Client) error { close(hold); <-release; return errors.New("done") })
	}()
	<-hold
	start := time.Now()
	var st struct {
		Busy bool
		Info *hubInfo
	}
	call(t, ts, "GET", "status", nil, &st)
	close(release)
	if !st.Busy || st.Info == nil || st.Info.Name != "Living Room" || time.Since(start) > time.Second {
		t.Fatalf("status %+v after %v", st, time.Since(start))
	}
}

// What a person asks for goes before background requests, and a request
// whose page has gone never reaches the hub.
func TestPriority(t *testing.T) {
	k := newConn(func(ctx context.Context) (*hub.Client, error) {
		return hub.Open(ctx, hubsim.Pipe(hubsim.FromModel(simModel())), hub.Options{})
	}, 0)
	defer k.close()
	ctx := context.Background()
	hold, release := make(chan struct{}), make(chan struct{})
	go func() {
		_ = k.do(ctx, false, func(*hub.Client) error { close(hold); <-release; return nil })
	}()
	<-hold
	order := make(chan string, 2)
	go func() {
		_ = k.doPriority(ctx, true, true, func(*hub.Client) error { order <- "background"; return nil })
	}()
	time.Sleep(100 * time.Millisecond) // the background request is waiting first
	go func() {
		_ = k.do(ctx, true, func(*hub.Client) error { order <- "foreground"; return nil })
	}()
	time.Sleep(100 * time.Millisecond)
	close(release)
	if first := <-order; first != "foreground" {
		t.Fatalf("%s went first", first)
	}
	<-order

	gone, cancel := context.WithCancel(ctx)
	cancel()
	ran := false
	if err := k.do(gone, true, func(*hub.Client) error { ran = true; return nil }); !errors.Is(err, context.Canceled) || ran {
		t.Fatalf("a request whose page had gone: %v, ran %v", err, ran)
	}
}
