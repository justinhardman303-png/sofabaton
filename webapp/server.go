// Package webapp is sbx's web app: an HTTP server, run on a computer on
// the hub's network, that serves a phone-friendly app (installable on an
// iPhone's or iPad's Home Screen) and the JSON API it uses to control
// and configure the hub.
//
// The API is built on packages hub and profile, the same code sbx's
// commands use: editing a device or an activity edits its profile, which
// is planned against the hub and applied, changing only what differs.
package webapp

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/transport"
)

//go:embed static
var static embed.FS

// Options configures a Server.
type Options struct {
	// Hub is the hub's address; invalid, the server uses the one saved
	// in Config, else waits for the user to pick one.
	Hub netip.Addr
	// Dial connects to a hub; nil uses hub.Dial.
	Dial func(ctx context.Context, addr netip.Addr) (*hub.Client, error)
	// Discover finds hubs; nil uses transport's discovery.
	Discover func(ctx context.Context) ([]transport.Announcement, error)
	// Config is the file the chosen hub is saved in; empty, it is not
	// saved.
	Config string
	// Idle is how long the connection to the hub stays open without
	// requests (default 30s); negative keeps it open.
	Idle time.Duration
	// Version is sbx's, shown in the app and written in backups.
	Version string
	// Demo marks a simulated hub, shown in the app.
	Demo bool
	// Log, if not nil, gets a line per failed request.
	Log *log.Logger
}

// Server serves the app and its API.
type Server struct {
	opts Options
	conn *conn
	mux  *http.ServeMux

	mu   sync.Mutex
	addr netip.Addr
}

// New returns a server.
func New(opts Options) *Server {
	if opts.Dial == nil {
		opts.Dial = func(ctx context.Context, addr netip.Addr) (*hub.Client, error) {
			return hub.Dial(ctx, addr, hub.Options{})
		}
	}
	if opts.Discover == nil {
		opts.Discover = func(ctx context.Context) ([]transport.Announcement, error) {
			var d transport.Discoverer
			return d.Discover(ctx)
		}
	}
	if opts.Idle == 0 {
		opts.Idle = 30 * time.Second
	}
	s := &Server{opts: opts, conn: newConn(nil, opts.Idle)}
	addr := opts.Hub
	if !addr.IsValid() {
		addr = s.loadConfig()
	}
	if addr.IsValid() {
		s.useHub(addr)
	}
	s.routes()
	return s
}

// Close closes the connection to the hub.
func (s *Server) Close() error {
	s.conn.close()
	return nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) useHub(addr netip.Addr) {
	s.mu.Lock()
	s.addr = addr
	s.mu.Unlock()
	s.conn.setDialer(func(ctx context.Context) (*hub.Client, error) {
		return s.opts.Dial(ctx, addr)
	})
}

func (s *Server) hubAddr() netip.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

type config struct {
	Hub string `json:"hub"`
}

func (s *Server) loadConfig() netip.Addr {
	if s.opts.Config == "" {
		return netip.Addr{}
	}
	data, err := os.ReadFile(s.opts.Config)
	if err != nil {
		return netip.Addr{}
	}
	var c config
	if json.Unmarshal(data, &c) != nil {
		return netip.Addr{}
	}
	a, _ := netip.ParseAddr(c.Hub)
	return a
}

func (s *Server) saveConfig(addr netip.Addr) error {
	if s.opts.Config == "" {
		return nil
	}
	data, err := json.MarshalIndent(config{Hub: addr.String()}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.opts.Config), 0o750); err != nil {
		return err
	}
	return os.WriteFile(s.opts.Config, append(data, '\n'), 0o644)
}

func (s *Server) routes() {
	m := http.NewServeMux()
	files, _ := fs.Sub(static, "static")
	fileServer := http.FileServer(http.FS(files))
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		// The app is one page: its views are routed in the page.
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})

	m.HandleFunc("GET /api/status", s.api(s.status))
	m.HandleFunc("GET /api/discover", s.api(s.discover))
	m.HandleFunc("POST /api/hub", s.api(s.setHub))
	m.HandleFunc("POST /api/release", s.api(s.release))
	m.HandleFunc("GET /api/meta", s.api(s.meta))
	m.HandleFunc("GET /api/overview", s.api(s.overview))

	m.HandleFunc("GET /api/entities/{id}/remote", s.api(s.remote))
	m.HandleFunc("POST /api/entities/{id}/press", s.api(s.press))
	m.HandleFunc("POST /api/entities/{id}/sync", s.api(s.sync))

	m.HandleFunc("GET /api/devices/{id}/profile", s.api(s.deviceProfile))
	m.HandleFunc("POST /api/devices/{id}/plan", s.api(s.devicePlan))
	m.HandleFunc("POST /api/devices/{id}/apply", s.api(s.deviceApply))
	m.HandleFunc("POST /api/devices", s.api(s.deviceCreate))
	m.HandleFunc("DELETE /api/devices/{id}", s.api(s.deviceDelete))
	m.HandleFunc("POST /api/devices/{id}/learn", s.api(s.learn))
	m.HandleFunc("POST /api/devices/{id}/pair", s.api(s.pair))
	m.HandleFunc("POST /api/devices/{id}/test", s.api(s.testCommand))

	m.HandleFunc("GET /api/activities/{id}/profile", s.api(s.activityProfile))
	m.HandleFunc("POST /api/activities/{id}/plan", s.api(s.activityPlan))
	m.HandleFunc("POST /api/activities/{id}/apply", s.api(s.activityApply))
	m.HandleFunc("POST /api/activities", s.api(s.activityCreate))
	m.HandleFunc("DELETE /api/activities/{id}", s.api(s.activityDelete))

	m.HandleFunc("POST /api/order", s.api(s.order))
	m.HandleFunc("GET /api/backup", s.backup)
	m.HandleFunc("POST /api/restore", s.api(s.restore))
	m.HandleFunc("GET /api/templates", s.api(s.templateList))
	m.HandleFunc("GET /api/templates/{name...}", s.api(s.template))
	m.HandleFunc("POST /api/import-ir", s.api(s.importIR))
	m.HandleFunc("POST /api/parse", s.api(s.parse))
	s.mux = m
}

// badRequest is an error in the request, answered with 400.
type badRequest struct{ msg string }

func (e badRequest) Error() string { return e.msg }

func bad(format string, a ...any) error { return badRequest{fmt.Sprintf(format, a...)} }

// api adapts a handler returning a value to write as JSON, or an error.
func (s *Server) api(h func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := h(r)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			code := http.StatusInternalServerError
			var br badRequest
			switch {
			case errors.As(err, &br):
				code = http.StatusBadRequest
			case errors.Is(err, ErrNoHub):
				code = http.StatusServiceUnavailable
			case errors.Is(err, errNotFound):
				code = http.StatusNotFound
			}
			if s.opts.Log != nil {
				s.opts.Log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			}
			msg := err.Error()
			var ue *userError
			if errors.As(err, &ue) {
				msg = ue.msg
			}
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "detail": err.Error()})
			return
		}
		if v == nil {
			v = map[string]bool{"ok": true}
		}
		_ = json.NewEncoder(w).Encode(v)
	}
}

var errNotFound = errors.New("not found")

// id is the request's {id}, a device or activity id.
func id(r *http.Request) (byte, error) {
	n, err := strconv.ParseUint(r.PathValue("id"), 10, 8)
	if err != nil {
		return 0, bad("%q is not an id", r.PathValue("id"))
	}
	return byte(n), nil
}

// decode reads the request's JSON body into v.
func decode(r *http.Request, v any) error {
	body := http.MaxBytesReader(nil, r.Body, 32<<20)
	if err := json.NewDecoder(body).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return bad("the request is not valid JSON: %v", err)
	}
	return nil
}

// read runs a read on the hub; it is tried again on a new connection if
// the connection broke.
func (s *Server) read(r *http.Request, fn func(ctx context.Context, c *hub.Client) error) error {
	ctx := r.Context()
	return s.conn.do(ctx, true, func(c *hub.Client) error { return fn(ctx, c) })
}

// write runs a change on the hub, refusing hubs we do not write to.
func (s *Server) write(r *http.Request, fn func(ctx context.Context, c *hub.Client) error) error {
	// A change goes on when the page that asked for it is closed: what
	// is half done is worse than what is done.
	ctx := context.WithoutCancel(r.Context())
	return s.conn.do(ctx, false, func(c *hub.Client) error {
		if err := c.Writable(); err != nil {
			return err
		}
		return fn(ctx, c)
	})
}

func (s *Server) status(r *http.Request) (any, error) {
	type info struct {
		Name     string `json:"name"`
		Model    string `json:"model"`
		Firmware int    `json:"firmware"`
		Writable bool   `json:"writable"`
	}
	res := struct {
		Hub       string `json:"hub"`
		Connected bool   `json:"connected"`
		Info      *info  `json:"info"`
		Error     string `json:"error,omitempty"`
		Version   string `json:"version"`
		Demo      bool   `json:"demo"`
	}{Version: s.opts.Version, Demo: s.opts.Demo}
	addr := s.hubAddr()
	if !addr.IsValid() {
		return res, nil
	}
	res.Hub = addr.String()
	err := s.read(r, func(ctx context.Context, c *hub.Client) error {
		hi := c.Info()
		res.Info = &info{Name: hi.Name, Model: c.Variant().String(), Firmware: int(hi.Firmware), Writable: c.Writable() == nil}
		return nil
	})
	if err != nil {
		var ue *userError
		if errors.As(err, &ue) {
			res.Error = ue.msg
		} else {
			res.Error = err.Error()
		}
		return res, nil
	}
	res.Connected = true
	return res, nil
}

func (s *Server) discover(r *http.Request) (any, error) {
	// Discovery finds no hub this server is connected to: let it go.
	s.conn.release()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	found, err := s.opts.Discover(ctx)
	if err != nil {
		return nil, err
	}
	type hubView struct {
		Addr  string `json:"addr"`
		Name  string `json:"name"`
		Model string `json:"model"`
	}
	res := []hubView{}
	for _, a := range found {
		res = append(res, hubView{Addr: a.Addr.String(), Name: a.Info.Name, Model: a.Info.Variant.String()})
	}
	return res, nil
}

func (s *Server) setHub(r *http.Request) (any, error) {
	var req struct {
		Addr string `json:"addr"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(req.Addr))
	if err != nil || !addr.Is4() {
		return nil, bad("%q is not an IPv4 address, such as 192.168.1.50", req.Addr)
	}
	s.useHub(addr)
	if err := s.saveConfig(addr); err != nil {
		return nil, fmt.Errorf("saving the hub's address: %w", err)
	}
	return s.status(r)
}

func (s *Server) release(*http.Request) (any, error) {
	s.conn.release()
	return nil, nil
}
