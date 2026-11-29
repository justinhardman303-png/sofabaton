package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/internal/mqttc"
	"github.com/brunoga/sofabaton/webapp"
)

// serve runs the web app: a server for phones, tablets and computers on
// the hub's network.
func serve(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", ":8080", "the address to serve the app on")
	hubFlag := fs.String("hub", os.Getenv(hubEnv), "hub IP address (default $"+hubEnv+", else the one saved in the app)")
	idle := fs.Duration("idle", 2*time.Minute, "close the hub's connection after this long unused, so the official app can reach it (0 keeps it open)")
	demo := fs.Bool("demo", false, "serve a simulated hub with sample devices, to try the app without a hub; changes stay in memory")
	config := fs.String("config", "", "file to save the chosen hub in (default in the user's config directory)")
	verbose := fs.Bool("v", false, "log failed requests")
	allow := fs.String("allow", "", "serve only clients from these networks (comma-separated, e.g. 172.30.32.0/23); default: everyone")
	mqttURL := fs.String("mqtt", "", "the MQTT broker the hub uses, as mqtt://user:password@host:port: activities then start and stop as from the remote (on Home Assistant, the one its MQTT broker app offers)")
	haOptions := fs.String("ha-options", "", "read hub, lan_access and idle_seconds from this JSON file (the Home Assistant app's options)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var player string
	if *haOptions != "" {
		if err := readHAOptions(*haOptions, hubFlag, idle, allow, &player); err != nil {
			return err
		}
	}
	opts := webapp.Options{Version: version, Idle: *idle, Config: *config}
	if *idle == 0 {
		opts.Idle = -1
	}
	if *verbose {
		opts.Log = log.New(stderr, "sbx serve: ", log.LstdFlags)
	}
	if opts.Config == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			opts.Config = filepath.Join(dir, "sbx", "serve.json")
		}
	}
	switch {
	case *mqttURL != "":
		b, err := mqttc.ParseURL(*mqttURL)
		if err != nil {
			return fmt.Errorf("-mqtt: %w", err)
		}
		opts.MQTT = func(context.Context) (mqttc.Broker, error) { return b, nil }
	case *haOptions != "" && os.Getenv("SUPERVISOR_TOKEN") != "":
		opts.MQTT = webapp.SupervisorMQTT(os.Getenv("SUPERVISOR_TOKEN"))
	}
	if player != "" && os.Getenv("SUPERVISOR_TOKEN") != "" {
		opts.Media = &webapp.HomeAssistant{Token: os.Getenv("SUPERVISOR_TOKEN"), Player: player}
	}
	if *hubFlag != "" {
		addr, err := netip.ParseAddr(*hubFlag)
		if err != nil {
			return fmt.Errorf("-hub: %w", err)
		}
		opts.Hub = addr
	}
	if *demo {
		var err error
		if opts, err = webapp.Demo(ctx, opts); err != nil {
			return err
		}
	} else {
		opts.Dial = func(ctx context.Context, addr netip.Addr, o hub.Options) (*hub.Client, error) {
			return dialHub(ctx, addr, o)
		}
		opts.Discover = discoverHubs
	}
	srv := webapp.New(opts)
	defer func() { _ = srv.Close() }()

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", *listen)
	if err != nil {
		return err
	}
	var handler http.Handler = srv
	if *allow != "" {
		var nets []netip.Prefix
		for _, a := range strings.Split(*allow, ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(a))
			if err != nil {
				return fmt.Errorf("-allow: %w", err)
			}
			nets = append(nets, p)
		}
		handler = allowOnly(nets, srv)
	}
	hs := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	fmt.Fprintf(stdout, "sbx %s: the app is at\n", version)
	for _, u := range appURLs(port) {
		fmt.Fprintf(stdout, "  %s\n", u)
	}
	fmt.Fprintln(stdout, "open it in Safari on an iPhone or iPad and use Share > Add to Home Screen; ctrl-C stops it")
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// haNetworks are the networks Home Assistant's ingress proxy and
// Supervisor reach an app from.
const haNetworks = "172.30.32.0/23,127.0.0.1/32"

// readHAOptions applies the Home Assistant app's options: the hub, the
// idle time, and, without lan_access, serving only Home Assistant.
func readHAOptions(file string, hubAddr *string, idle *time.Duration, allow, player *string) error {
	data, err := os.ReadFile(file) //nolint:gosec // G304: the file -ha-options names
	if err != nil {
		return err
	}
	var o struct {
		Hub         string `json:"hub"`
		LANAccess   bool   `json:"lan_access"`
		IdleSeconds *int   `json:"idle_seconds"`
		MediaPlayer string `json:"media_player"`
	}
	if err := json.Unmarshal(data, &o); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if h := strings.TrimSpace(o.Hub); h != "" {
		*hubAddr = h
	}
	if o.IdleSeconds != nil && *o.IdleSeconds >= 0 {
		*idle = time.Duration(*o.IdleSeconds) * time.Second
	}
	if !o.LANAccess && *allow == "" {
		*allow = haNetworks
	}
	*player = strings.TrimSpace(o.MediaPlayer)
	return nil
}

// allowOnly serves only clients whose address is in nets.
func allowOnly(nets []netip.Prefix, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
			for _, n := range nets {
				if n.Contains(ap.Addr().Unmap()) {
					h.ServeHTTP(w, r)
					return
				}
			}
		}
		http.Error(w, "not allowed from this address", http.StatusForbidden)
	})
}

// appURLs are the addresses the app can be opened at from other devices.
func appURLs(port int) []string {
	var urls []string
	for a := range localAddrs() {
		if a.Is4() && !a.IsLoopback() && !a.IsLinkLocalUnicast() {
			urls = append(urls, fmt.Sprintf("http://%v:%d", a, port))
		}
	}
	sort.Strings(urls)
	return append(urls, fmt.Sprintf("http://localhost:%d (on this computer)", port))
}
