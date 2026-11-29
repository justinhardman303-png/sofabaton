package webapp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The Now view's media player, read from Home Assistant's API, and its
// picture passed on.
func TestNowPlaying(t *testing.T) {
	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/states/media_player.theater":
			_, _ = w.Write([]byte(`{"state":"playing","attributes":{"friendly_name":"Theater AppleTV","media_title":"Dune","app_name":"TV","entity_picture":"/api/media_player_proxy/media_player.theater?token=x","media_duration":9000,"media_position":60}}`))
		case "/api/media_player_proxy/media_player.theater":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("PNG"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()
	ts := demo(t)
	var none map[string]any
	call(t, ts, "GET", "now/playing", nil, &none)
	if none["configured"] != false {
		t.Fatalf("no player: %v", none)
	}
	s := New(Options{Media: &HomeAssistant{Token: "tok", Player: "media_player.theater", Base: haSrv.URL}})
	defer s.Close()
	ts2 := httptest.NewServer(s)
	defer ts2.Close()
	var n struct {
		Configured bool
		NowPlaying
	}
	call(t, ts2, "GET", "now/playing", nil, &n)
	if !n.Configured || n.Title != "Dune" || n.State != "playing" || !n.Artwork || n.Player != "Theater AppleTV" {
		t.Fatalf("now playing %+v", n)
	}
	res, err := http.Get(ts2.URL + "/api/now/artwork")
	if err != nil || res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("artwork %v %v", res, err)
	}
}
