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
	"encoding/hex"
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
	"github.com/brunoga/sofabaton/internal/mqttc"
	"github.com/brunoga/sofabaton/transport"
)

//go:embed static
var static embed.FS

// Options configures a Server.
type Options struct {
	// Hub is the hub's address; invalid, the server uses the one saved
	// in Config, else waits for the user to pick one.
	Hub netip.Addr
	// Dial connects to a hub with the options given (the server's read
	// cache); nil uses hub.Dial.
	Dial func(ctx context.Context, addr netip.Addr, opts hub.Options) (*hub.Client, error)
	// Discover finds hubs; nil uses transport's discovery.
	Discover func(ctx context.Context) ([]transport.Announcement, error)
	// Config is the file the chosen hub is saved in; empty, it is not
	// saved.
	Config string
	// Idle is how long the connection to the hub stays open without
	// requests (default 2m); negative keeps it open.
	Idle time.Duration
	// Version is sbx's, shown in the app and written in backups.
	Version string
	// Demo marks a simulated hub, shown in the app.
	Demo bool
	// Log, if not nil, gets a line per failed request.
	Log *log.Logger
	// Backups is the directory Baton keeps its backups in (nightly, and
	// before a restore) and the history of its changes, to undo them;
	// empty, the one beside Config, and with no Config none is kept (the
	// history then lasts until the server stops).
	Backups string
	// NoNightly turns the nightly backup off.
	NoNightly bool
	// MQTT, if not nil, gives the MQTT broker the hub uses: Baton then
	// starts and stops activities through it, as the remote does.
	MQTT func(ctx context.Context) (mqttc.Broker, error)
	// Media, if not nil, says what the activities' media player plays,
	// for the app's Now view.
	Media *HomeAssistant
	// IR, if not nil, replaces the online IR code databases.
	IR *IRSources
}

// Server serves the app and its API.
type Server struct {
	opts Options
	conn *conn
	mux  *http.ServeMux
	// cache keeps the hub's answers across requests and connections: the
	// hub answers slowly, and the views read the same things again.
	cache *hub.ReadCache
	// history is Baton's changes, to undo them.
	history *history
	// stop closes when the server does.
	stop chan struct{}

	mu   sync.Mutex
	addr netip.Addr
	// name is the hub's name, saved with its address: a hub whose
	// address changed (a new DHCP lease) is found again by it.
	name string
	// info is the identity of the hub last connected to, for the status
	// while a long change holds the connection.
	info *hubInfo
	// ir keeps the IR code databases' lists.
	ir irIndex
	// mac is the hub's MAC, as its MQTT topics spell it.
	mac string
	// overlayMem keeps the overlays when there is no config file.
	overlayMem map[string]overlaySaved
	// mqttListOff: until then, the activity states are read from the hub,
	// the MQTT list having gone unanswered.
	mqttListOff time.Time
	// warming and warmed: a warm-up of the cache running, and when the
	// last ended (see warm).
	warming bool
	warmed  time.Time
}

// hubInfo is a hub's identity as the app shows it.
type hubInfo struct {
	Name     string `json:"name"`
	Model    string `json:"model"`
	Firmware int    `json:"firmware"`
	Writable bool   `json:"writable"`
}

// New returns a server.
func New(opts Options) *Server {
	if opts.Dial == nil {
		opts.Dial = hub.Dial
	}
	if opts.Discover == nil {
		opts.Discover = func(ctx context.Context) ([]transport.Announcement, error) {
			var d transport.Discoverer
			return d.Discover(ctx)
		}
	}
	if opts.Idle == 0 {
		opts.Idle = 2 * time.Minute
	}
	if opts.Backups == "" && opts.Config != "" && !opts.Demo {
		opts.Backups = filepath.Join(filepath.Dir(opts.Config), "backups")
	}
	s := &Server{opts: opts, conn: newConn(nil, opts.Idle), cache: &hub.ReadCache{}, history: newHistory(opts.Backups), stop: make(chan struct{})}
	saved := s.loadConfig()
	s.name = saved.Name
	addr := opts.Hub
	if !addr.IsValid() {
		addr, _ = netip.ParseAddr(saved.Hub)
	}
	if addr.IsValid() {
		s.useHub(addr)
	}
	s.routes()
	if opts.Backups != "" && !opts.NoNightly {
		go s.nightly()
	}
	if opts.Idle < 0 && !opts.Demo {
		// Baton keeps the hub to itself, so no other app changes it behind
		// its back: what it read stays true until its own writes, which
		// clear the cache. Keep it, and keep it warm, so a page opens
		// from memory instead of waiting on the hub (seconds a view).
		s.cache.TTL = 24 * time.Hour
		s.cache.ListTTL = 2 * time.Minute
		go s.keepWarm()
	}
	return s
}

// keepWarm refills the cache in the background: at start, after a change
// cleared it, and as the device and activity lists (which carry power
// state) expire.
func (s *Server) keepWarm() {
	t := time.NewTicker(warmEvery)
	defer t.Stop()
	for {
		s.warm()
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
	}
}

// Close closes the connection to the hub.
func (s *Server) Close() error {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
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
	s.conn.setDialer(s.dial)
}

// dial connects to the hub. A hub that does not answer at its address
// is looked for by discovery: found under its saved name (or, with no
// name saved, as the only hub), at a new address, it is used there and
// the address saved.
func (s *Server) dial(ctx context.Context) (*hub.Client, error) {
	addr := s.hubAddr()
	c, err := s.opts.Dial(ctx, addr, hub.Options{Cache: s.cache})
	if err == nil {
		s.remember(c)
		return c, nil
	}
	// A refusal is the hub, there, busy with another app.
	if s.opts.Demo || errors.Is(err, transport.ErrRefused) {
		return nil, err
	}
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	found, derr := s.opts.Discover(dctx)
	cancel()
	if derr != nil {
		return nil, err
	}
	s.mu.Lock()
	name := s.name
	s.mu.Unlock()
	var match []netip.Addr
	for _, a := range found {
		if a.Info != nil && (name == "" || strings.EqualFold(a.Info.Name, name)) && a.Addr != addr {
			match = append(match, a.Addr)
		}
	}
	if len(match) != 1 {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.conn.timeout)
	defer cancel()
	c, err2 := s.opts.Dial(cctx, match[0], hub.Options{Cache: s.cache})
	if err2 != nil {
		return nil, err
	}
	if s.opts.Log != nil {
		s.opts.Log.Printf("the hub moved from %v to %v", addr, match[0])
	}
	s.mu.Lock()
	s.addr = match[0]
	s.mu.Unlock()
	s.remember(c)
	return c, nil
}

// remember keeps the identity of the hub c is connected to, and saves
// its address and name.
func (s *Server) remember(c *hub.Client) {
	hi := c.Info()
	info := &hubInfo{Name: hi.Name, Model: c.Variant().String(), Firmware: int(hi.Firmware), Writable: c.Writable() == nil}
	s.mu.Lock()
	changed := s.name != hi.Name
	s.name, s.info = hi.Name, info
	s.mac = strings.ToUpper(hex.EncodeToString(hi.ID[:6]))
	addr := s.addr
	s.mu.Unlock()
	if changed || s.loadConfig().Hub != addr.String() {
		if err := s.saveConfig(addr); err != nil && s.opts.Log != nil {
			s.opts.Log.Printf("saving the hub: %v", err)
		}
	}
}

func (s *Server) hubAddr() netip.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

type config struct {
	Hub  string `json:"hub"`
	Name string `json:"name,omitempty"`
}

func (s *Server) loadConfig() config {
	var c config
	if s.opts.Config == "" {
		return c
	}
	data, err := os.ReadFile(s.opts.Config)
	if err != nil {
		return c
	}
	_ = json.Unmarshal(data, &c)
	return c
}

// saveConfig writes the hub's address and name, through a temporary
// file, so a power cut leaves the old file or the new, never half.
func (s *Server) saveConfig(addr netip.Addr) error {
	if s.opts.Config == "" {
		return nil
	}
	s.mu.Lock()
	name := s.name
	s.mu.Unlock()
	data, err := json.MarshalIndent(config{Hub: addr.String(), Name: name}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.opts.Config), 0o750); err != nil {
		return err
	}
	tmp := s.opts.Config + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.opts.Config)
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
	m.HandleFunc("POST /api/refresh", s.api(s.refresh))
	m.HandleFunc("GET /api/meta", s.api(s.meta))
	m.HandleFunc("GET /api/overview", s.api(s.overview))

	m.HandleFunc("GET /api/entities/{id}/remote", s.api(s.remote))
	m.HandleFunc("POST /api/entities/{id}/press", s.api(s.press))
	m.HandleFunc("POST /api/entities/{id}/sync", s.api(s.sync))

	m.HandleFunc("GET /api/devices/{id}/profile", s.api(s.deviceProfile))
	m.HandleFunc("GET /api/devices/{id}/names", s.api(s.names))
	m.HandleFunc("POST /api/devices/{id}/plan", s.api(s.devicePlan))
	m.HandleFunc("POST /api/devices/{id}/apply", s.api(s.deviceApply))
	m.HandleFunc("POST /api/devices", s.api(s.deviceCreate))
	m.HandleFunc("DELETE /api/devices/{id}", s.api(s.deviceDelete))
	m.HandleFunc("POST /api/devices/{id}/learn", s.api(s.learn))
	m.HandleFunc("POST /api/devices/{id}/pair", s.api(s.pair))
	m.HandleFunc("POST /api/devices/{id}/test", s.api(s.testCommand))
	m.HandleFunc("GET /api/activities/{id}/overlay", s.api(s.overlayStatus))
	m.HandleFunc("POST /api/activities/{id}/overlay", s.api(s.overlayOn))
	m.HandleFunc("DELETE /api/activities/{id}/overlay", s.api(s.overlayOff))

	m.HandleFunc("GET /api/activities/{id}/profile", s.api(s.activityProfile))
	m.HandleFunc("POST /api/activities/{id}/plan", s.api(s.activityPlan))
	m.HandleFunc("POST /api/activities/{id}/apply", s.api(s.activityApply))
	m.HandleFunc("POST /api/activities", s.api(s.activityCreate))
	m.HandleFunc("DELETE /api/activities/{id}", s.api(s.activityDelete))
	m.HandleFunc("POST /api/activities/{id}/state", s.api(s.activityState))
	m.HandleFunc("POST /api/activities/{id}/run", s.api(s.runSteps))
	m.HandleFunc("GET /api/now", s.api(s.nowOn))
	m.HandleFunc("GET /api/now/playing", s.api(s.nowPlaying))
	m.HandleFunc("GET /api/now/artwork", s.artwork)

	m.HandleFunc("POST /api/order", s.api(s.order))
	m.HandleFunc("GET /api/backup", s.backup)
	m.HandleFunc("POST /api/restore", s.api(s.restore))
	m.HandleFunc("GET /api/backups", s.api(s.backupList))
	m.HandleFunc("POST /api/backups", s.api(s.backupNow))
	m.HandleFunc("GET /api/backups/{name}", s.backupGet)
	m.HandleFunc("GET /api/history", s.api(s.historyList))
	m.HandleFunc("POST /api/history/{id}/undo", s.api(s.undo))
	m.HandleFunc("GET /api/templates", s.api(s.templateList))
	m.HandleFunc("GET /api/templates/{name...}", s.api(s.template))
	m.HandleFunc("POST /api/import-ir", s.api(s.importIR))
	m.HandleFunc("POST /api/parse", s.api(s.parse))
	m.HandleFunc("GET /api/ir/search", s.api(s.irSearch))
	m.HandleFunc("POST /api/ir/fetch", s.api(s.irFetch))
	s.mux = m
}

// badRequest is an error in the request, answered with 400.
type badRequest struct{ msg string }

func (e badRequest) Error() string { return e.msg }

func bad(format string, a ...any) error { return badRequest{fmt.Sprintf(format, a...)} }

// api adapts a handler returning a value to write as JSON, or an error.
func (s *Server) api(h func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		v, err := h(r)
		if d := time.Since(start); d > 2*time.Second && s.opts.Log != nil {
			s.opts.Log.Printf("%s %s took %v", r.Method, r.URL.Path, d.Round(100*time.Millisecond))
		}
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
	// A read is dropped if the page has moved on before its turn, but once
	// it talks to the hub it finishes: an exchange cut off halfway leaves
	// the hub's answer to arrive after, and its answer is kept anyway.
	background := r.Header.Get("X-Baton-Background") == "1"
	ctx := context.WithoutCancel(r.Context())
	return s.conn.doPriority(r.Context(), true, background, func(c *hub.Client) error { return fn(ctx, c) })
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
	res := struct {
		Hub       string   `json:"hub"`
		Connected bool     `json:"connected"`
		Busy      bool     `json:"busy,omitempty"`
		Info      *hubInfo `json:"info"`
		Error     string   `json:"error,omitempty"`
		Version   string   `json:"version"`
		Demo      bool     `json:"demo"`
	}{Version: s.opts.Version, Demo: s.opts.Demo}
	addr := s.hubAddr()
	if !addr.IsValid() {
		return res, nil
	}
	// While a change holds the connection, say so rather than wait for
	// it: a save can take minutes.
	if _, ok := s.conn.connected(); ok && !s.conn.mu.TryLock() {
		s.mu.Lock()
		res.Hub, res.Connected, res.Busy, res.Info = addr.String(), true, true, s.info
		s.mu.Unlock()
		return res, nil
	} else if ok {
		s.conn.mu.Unlock()
	}
	err := s.read(r, func(context.Context, *hub.Client) error { return nil })
	s.mu.Lock()
	res.Hub, res.Info = s.addr.String(), s.info
	s.mu.Unlock()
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
	s.mu.Lock()
	if addr != s.addr {
		s.name = "" // another hub: learn its name when it connects
		s.cache.Clear()
	}
	s.mu.Unlock()
	s.useHub(addr)
	if err := s.saveConfig(addr); err != nil {
		return nil, fmt.Errorf("saving the hub's address: %w", err)
	}
	return s.status(r)
}

// refresh forgets what the hub said, so the next views read it again:
// for changes made from another app.
func (s *Server) refresh(*http.Request) (any, error) {
	s.cache.Clear()
	return nil, nil
}

func (s *Server) release(*http.Request) (any, error) {
	s.conn.release()
	return nil, nil
}
