package hub_test

import (
	"context"
	"testing"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/hubsim"
	"github.com/brunoga/sofabaton/record"
	"github.com/brunoga/sofabaton/wire"
)

func count(h *hubsim.Hub, fam wire.Family) int {
	n := 0
	for _, f := range h.Requests() {
		if f.Family == fam {
			n++
		}
	}
	return n
}

// Reads are answered from the cache, a write clears it, and running a
// command does not.
func TestReadCache(t *testing.T) {
	ctx := context.Background()
	h := hubsim.FromModel(model(t))
	cache := &hub.ReadCache{}
	c, err := hub.Open(ctx, hubsim.Pipe(h), hub.Options{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	read := func() {
		t.Helper()
		if _, err := c.Commands(ctx, 1); err != nil {
			t.Fatal(err)
		}
	}
	read()
	read()
	if n := count(h, wire.FamReqCommands); n != 1 {
		t.Fatalf("two reads asked the hub %d times", n)
	}
	cmds, _ := c.Commands(ctx, 1)
	if err := c.Run(ctx, 1, []record.Step{hub.StepFor(cmds[0])}); err != nil {
		t.Fatal(err)
	}
	read()
	if n := count(h, wire.FamReqCommands); n != 1 {
		t.Fatalf("after running a command, %d reads", n)
	}
	if err := c.Sync(ctx, 1); err != nil {
		t.Fatal(err)
	}
	read()
	if n := count(h, wire.FamReqCommands); n != 2 {
		t.Fatalf("after a write, %d reads", n)
	}
	// The cache outlives the connection.
	c2, err := hub.Open(ctx, hubsim.Pipe(h), hub.Options{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	if _, err := c2.Commands(ctx, 1); err != nil || count(h, wire.FamReqCommands) != 2 {
		t.Fatalf("a new connection asked again: %v, %d", err, count(h, wire.FamReqCommands))
	}
	cache.Clear()
	if _, err := c2.Commands(ctx, 1); err != nil || count(h, wire.FamReqCommands) != 3 {
		t.Fatalf("after Clear: %v, %d", err, count(h, wire.FamReqCommands))
	}
}
