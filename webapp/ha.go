package webapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// NowPlaying is what a media player plays, as Home Assistant says.
type NowPlaying struct {
	Player string `json:"player"`
	// State is "playing", "paused", "idle", "off"…
	State  string `json:"state"`
	Title  string `json:"title,omitempty"`
	Artist string `json:"artist,omitempty"`
	Series string `json:"series,omitempty"`
	App    string `json:"app,omitempty"`
	// Artwork says whether the player has a picture, at /api/now/artwork.
	Artwork bool `json:"artwork"`
	// Position and Duration are in seconds.
	Position float64 `json:"position,omitempty"`
	Duration float64 `json:"duration,omitempty"`
}

// HomeAssistant reads a media player's state from Home Assistant's API,
// through the Supervisor (an app with homeassistant_api).
type HomeAssistant struct {
	// Token is the app's SUPERVISOR_TOKEN.
	Token string
	// Player is the media player's entity id (media_player.theater).
	Player string
	// Base is the API's root; empty, the Supervisor's proxy.
	Base string
}

func (h *HomeAssistant) base() string {
	if h.Base != "" {
		return strings.TrimSuffix(h.Base, "/")
	}
	return "http://supervisor/core"
}

func (h *HomeAssistant) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", h.base()+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		_ = res.Body.Close()
		return nil, fmt.Errorf("home assistant answered %s for %s", res.Status, path)
	}
	return res, nil
}

// state is the player's state and attributes.
func (h *HomeAssistant) state(ctx context.Context) (string, map[string]any, error) {
	res, err := h.get(ctx, "/api/states/"+h.Player)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = res.Body.Close() }()
	var v struct {
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		return "", nil, err
	}
	return v.State, v.Attributes, nil
}

// NowPlaying reads what the player plays.
func (h *HomeAssistant) NowPlaying(ctx context.Context) (*NowPlaying, error) {
	st, a, err := h.state(ctx)
	if err != nil {
		return nil, err
	}
	str := func(k string) string { s, _ := a[k].(string); return s }
	num := func(k string) float64 { f, _ := a[k].(float64); return f }
	n := &NowPlaying{
		Player: str("friendly_name"), State: st,
		Title: str("media_title"), Artist: str("media_artist"), Series: str("media_series_title"), App: str("app_name"),
		Artwork: str("entity_picture") != "", Position: num("media_position"), Duration: num("media_duration"),
	}
	if n.Player == "" {
		n.Player = h.Player
	}
	return n, nil
}

// Artwork fetches the player's picture.
func (h *HomeAssistant) Artwork(ctx context.Context) (string, []byte, error) {
	_, a, err := h.state(ctx)
	if err != nil {
		return "", nil, err
	}
	pic, _ := a["entity_picture"].(string)
	if pic == "" || !strings.HasPrefix(pic, "/") {
		return "", nil, errors.New("no picture")
	}
	res, err := h.get(ctx, pic)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	return res.Header.Get("Content-Type"), data, err
}

// nowPlaying is what the media player plays, when the server has one.
func (s *Server) nowPlaying(r *http.Request) (any, error) {
	if s.opts.Media == nil {
		return map[string]any{"configured": false}, nil
	}
	n, err := s.opts.Media.NowPlaying(r.Context())
	if err != nil {
		return nil, err
	}
	return struct {
		Configured bool `json:"configured"`
		*NowPlaying
	}{true, n}, nil
}

func (s *Server) artwork(w http.ResponseWriter, r *http.Request) {
	if s.opts.Media == nil {
		http.NotFound(w, r)
		return
	}
	ct, data, err := s.opts.Media.Artwork(r.Context())
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if ct == "" {
		ct = "image/jpeg"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}
