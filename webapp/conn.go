package webapp

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/brunoga/sofabaton/hub"
)

// Dialer opens a client of the hub; the server's tests and demo mode use
// a simulated hub.
type Dialer func(ctx context.Context) (*hub.Client, error)

// conn holds the one connection to the hub. A hub serves one client at a
// time and does not answer discovery while one is connected, so the
// connection is opened when a request needs it and closed after Idle
// without requests: the official app (and sbx) can then reach the hub.
// Requests take turns: the hub answers one exchange at a time anyway.
type conn struct {
	mu   sync.Mutex
	dial Dialer
	c    *hub.Client
	last time.Time
	idle time.Duration
	// timeout bounds a dial.
	timeout time.Duration
	stop    chan struct{}
	stopped sync.Once
	// waiting counts the requests waiting for the connection that a
	// person asked for; background ones (prefetching) give way to them.
	waiting atomic.Int32
}

func newConn(dial Dialer, idle time.Duration) *conn {
	k := &conn{dial: dial, idle: idle, timeout: 20 * time.Second, stop: make(chan struct{})}
	if idle > 0 {
		go k.reaper()
	}
	return k
}

// setDialer replaces the dialer, closing the connection made with the old
// one.
func (k *conn) setDialer(d Dialer) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closeLocked()
	k.dial = d
}

func (k *conn) reaper() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-k.stop:
			return
		case <-t.C:
		}
		if !k.mu.TryLock() {
			continue // in use
		}
		if k.c != nil && time.Since(k.last) > k.idle {
			k.closeLocked()
		}
		k.mu.Unlock()
	}
}

// close ends the connection and the reaper.
func (k *conn) close() {
	k.stopped.Do(func() { close(k.stop) })
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closeLocked()
}

// release ends the connection now, so another client can reach the hub.
func (k *conn) release() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closeLocked()
}

func (k *conn) closeLocked() {
	if k.c != nil {
		_ = k.c.Close()
		k.c = nil
	}
}

// connected reports whether a connection is open, and the client, without
// opening one. It does not wait for a request in progress.
func (k *conn) connected() (*hub.Client, bool) {
	if !k.mu.TryLock() {
		return nil, true
	}
	defer k.mu.Unlock()
	if k.c != nil && !dead(k.c) {
		return k.c, true
	}
	return nil, false
}

// ErrNoHub reports a server that has no hub to talk to yet.
var ErrNoHub = errors.New("no hub chosen yet: pick one in Settings")

// do runs fn with the client, connecting first if needed. A read (retry
// true) that fails because the connection broke is run once more on a
// new connection; a write is not, as part of it may have been done.
func (k *conn) do(ctx context.Context, retry bool, fn func(*hub.Client) error) error {
	return k.doPriority(ctx, retry, false, fn)
}

// doPriority is do; a background request (prefetching) waits while a
// foreground one is waiting, so what a person taps goes first. A request
// whose caller has gone (the page moved on) is dropped before it reaches
// the hub.
func (k *conn) doPriority(ctx context.Context, retry, background bool, fn func(*hub.Client) error) error {
	if background {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			if k.waiting.Load() == 0 && k.mu.TryLock() {
				if k.waiting.Load() == 0 {
					break
				}
				k.mu.Unlock()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	} else {
		k.waiting.Add(1)
		k.mu.Lock()
		k.waiting.Add(-1)
	}
	defer k.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	for try := 0; ; try++ {
		if k.c != nil && dead(k.c) {
			k.closeLocked()
		}
		if k.c == nil {
			if k.dial == nil {
				return ErrNoHub
			}
			dctx, cancel := context.WithTimeout(ctx, k.timeout)
			c, err := k.dial(dctx)
			cancel()
			if err != nil {
				return connectError(err)
			}
			k.c = c
		}
		err := fn(k.c)
		k.last = time.Now()
		if err == nil {
			return nil
		}
		if broken(k.c, err) && ctx.Err() == nil {
			k.closeLocked()
			if retry && try == 0 {
				continue
			}
		}
		return err
	}
}

// dead reports whether a client's session has ended.
func dead(c *hub.Client) bool {
	select {
	case <-c.Session().Done():
		return true
	default:
		return false
	}
}

// broken reports whether err leaves the connection unusable: the session
// ended, or the hub stopped answering (a hub that leaves a request
// unanswered is better asked again on a new connection).
func broken(c *hub.Client, err error) bool {
	if dead(c) {
		return true
	}
	var ne net.Error
	return errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// connectError explains a failed dial in the terms a user can act on.
func connectError(err error) error {
	return &userError{
		msg: "Could not connect to the hub. Make sure it is powered on and on the same network, and close the Sofabaton app on every phone and tablet (the hub serves one app at a time).",
		err: err,
	}
}

// userError is an error with a message meant for the app's user, and the
// cause for the details.
type userError struct {
	msg string
	err error
}

func (e *userError) Error() string { return e.msg + " (" + e.err.Error() + ")" }
func (e *userError) Unwrap() error { return e.err }
