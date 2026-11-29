package webapp

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/brunoga/sofabaton/irsource"
)

const testIRFile = `Filetype: IR signals file
Version: 1
#
name: Power
type: parsed
protocol: NECext
address: 00 CE 00 00
command: 12 ED 00 00
#
name: HDMI_2
type: parsed
protocol: NECext
address: 00 CE 00 00
command: 0A F5 00 00
`

// A projector's codes found by its maker, read into commands that each
// carry their IR protocol, so they can be added to any device.
func TestIRSearch(t *testing.T) {
	opts, err := Demo(context.Background(), Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	opts.IR = &IRSources{
		Index: func(_ context.Context, s irsource.Source) ([]irsource.Entry, error) {
			if s != irsource.Flipper {
				return nil, nil
			}
			return []irsource.Entry{{Source: s, Brand: "NexiGo", Kind: "Projectors", Model: "PJ40", Path: "Projectors/NexiGo/PJ40.ir"}}, nil
		},
		Fetch: func(context.Context, irsource.Entry) ([]byte, error) { return []byte(testIRFile), nil },
	}
	s := New(opts)
	ts := httptest.NewServer(s)
	defer func() { ts.Close(); _ = s.Close() }()
	var res struct {
		Results []struct {
			irsource.Entry
			Name string
		}
	}
	if c := call(t, ts, "GET", "ir/search?q=nexigo", nil, &res); c != 200 || len(res.Results) != 1 {
		t.Fatalf("search %d %+v", c, res)
	}
	var f struct {
		Profile struct {
			Commands []struct {
				Name string
				IR   *struct{ Protocol string }
			}
		}
	}
	if c := call(t, ts, "POST", "ir/fetch", res.Results[0].Entry, &f); c != 200 || len(f.Profile.Commands) != 2 {
		t.Fatalf("fetch %d %+v", c, f)
	}
	for _, c := range f.Profile.Commands {
		if c.IR == nil || c.IR.Protocol == "" {
			t.Fatalf("command %q has no protocol of its own", c.Name)
		}
	}
	if c := call(t, ts, "GET", "ir/search?q=", nil, nil); c != 400 {
		t.Fatalf("an empty search: %d", c)
	}
}
