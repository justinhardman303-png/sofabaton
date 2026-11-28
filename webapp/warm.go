package webapp

import (
	"context"
	"errors"
	"time"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/record"
)

// warmEvery is how often the hub is read into the cache again: what is
// cached already costs nothing, so a warm-up after a change reads only
// what the change cleared.
const warmEvery = time.Minute

// warm reads the whole hub into the cache, in the background, so every
// view and editor opens from it: the device and activity lists; each
// activity's devices, keys, macros and order; each device's commands,
// inputs, keys, macros and order; and last each command's signal, which
// a device's editor needs. Each read waits for what a person asks for
// (see conn.doPriority). It stops at the first failure to reach the hub.
func (s *Server) warm() {
	s.mu.Lock()
	if s.warming || time.Since(s.warmed) < warmEvery {
		s.mu.Unlock()
		return
	}
	s.warming = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.warming, s.warmed = false, time.Now()
			s.mu.Unlock()
		}()
		s.warmUp(context.Background())
	}()
}

func (s *Server) warmUp(ctx context.Context) {
	// read runs one read at background priority; it reports whether to
	// go on: a read the hub refuses (nothing there) is no reason to stop,
	// a hub that cannot be reached is.
	read := func(fn func(*hub.Client) error) bool {
		err := s.conn.doPriority(ctx, true, true, fn)
		var ue *userError
		unreachable := errors.As(err, &ue) || errors.Is(err, ErrNoHub) || errors.Is(err, context.Canceled)
		return err == nil || !unreachable
	}
	var devs, acts []*record.Entity
	if !read(func(c *hub.Client) error {
		var err error
		if devs, err = c.Devices(ctx); err != nil {
			return err
		}
		acts, err = c.Activities(ctx)
		return err
	}) {
		return
	}
	for _, a := range acts {
		for _, fn := range []func(*hub.Client) error{
			func(c *hub.Client) error { _, err := c.Members(ctx, a.ID); return err },
			func(c *hub.Client) error { _, err := c.Keymap(ctx, a.ID); return err },
			func(c *hub.Client) error { _, err := c.Macros(ctx, a.ID); return err },
			func(c *hub.Client) error { _, err := c.Order(ctx, a.ID); return err },
		} {
			if !read(fn) {
				return
			}
		}
	}
	commands := map[byte][]*record.Command{}
	for _, d := range devs {
		for _, fn := range []func(*hub.Client) error{
			func(c *hub.Client) error {
				cmds, err := c.Commands(ctx, d.ID)
				commands[d.ID] = cmds
				return err
			},
			func(c *hub.Client) error { _, err := c.Inputs(ctx, d.ID); return err },
			func(c *hub.Client) error { _, err := c.Keymap(ctx, d.ID); return err },
			func(c *hub.Client) error { _, err := c.Macros(ctx, d.ID); return err },
			func(c *hub.Client) error { _, err := c.Order(ctx, d.ID); return err },
		} {
			if !read(fn) {
				return
			}
		}
	}
	for _, d := range devs {
		for _, cmd := range commands[d.ID] {
			if !read(func(c *hub.Client) error { _, _, err := c.CommandData(ctx, d.ID, cmd.ID); return err }) {
				return
			}
		}
	}
}
