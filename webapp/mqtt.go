package webapp

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/brunoga/sofabaton/hub"
	"github.com/brunoga/sofabaton/internal/mqttc"
)

// The hub's MQTT requests (docs/protocol/mqtt.md): Baton starts and stops
// activities through them, as the remote does, so the hub counts the
// activity as the current one. They need the broker the hub uses
// (Options.MQTT).

// mqttWait bounds an exchange with the broker.
const mqttWait = 8 * time.Second

// errNoMQTT is a server without a broker.
var errNoMQTT = errors.New("no MQTT broker is set up for Baton")

// broker is the broker to use, or errNoMQTT.
func (s *Server) broker(ctx context.Context) (mqttc.Broker, error) {
	if s.opts.MQTT == nil {
		return mqttc.Broker{}, errNoMQTT
	}
	return s.opts.MQTT(ctx)
}

// hubMAC is the hub's MAC as its MQTT topics spell it (upper case),
// connecting to the hub to learn it if need be.
func (s *Server) hubMAC(r *http.Request) (string, error) {
	s.mu.Lock()
	mac := s.mac
	s.mu.Unlock()
	if mac != "" {
		return mac, nil
	}
	err := s.read(r, func(_ context.Context, c *hub.Client) error {
		id := c.Info().ID
		mac = strings.ToUpper(hex.EncodeToString(id[:6]))
		return nil
	})
	return mac, err
}

// activityControl starts (on) or ends an activity over MQTT.
func (s *Server) activityControl(r *http.Request, id byte, on bool) error {
	b, err := s.broker(r.Context())
	if err != nil {
		return err
	}
	mac, err := s.hubMAC(r)
	if err != nil {
		return err
	}
	state := "off"
	if on {
		state = "on"
	}
	payload, _ := json.Marshal(map[string]any{"data": map[string]any{"activity_id": int(id), "state": state}})
	ctx, cancel := context.WithTimeout(r.Context(), mqttWait)
	defer cancel()
	return mqttc.Send(ctx, b, mqttc.ClientID("baton"), "activity/"+mac+"/activity_control_down", payload)
}

// activityStates asks the hub, over MQTT, which activities are on.
func (s *Server) activityStates(r *http.Request) (map[int]bool, error) {
	b, err := s.broker(r.Context())
	if err != nil {
		return nil, err
	}
	mac, err := s.hubMAC(r)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), mqttWait)
	defer cancel()
	m, err := mqttc.Request(ctx, b, mqttc.ClientID("baton"), "activity/"+mac+"/list_request", []byte(`{"data":"activity_list"}`), "activity/"+mac+"/list")
	if err != nil {
		return nil, err
	}
	var res struct {
		Data []struct {
			ID    int    `json:"activity_id"`
			State string `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal(m.Payload, &res); err != nil {
		return nil, fmt.Errorf("the hub's activity list: %w", err)
	}
	on := map[int]bool{}
	for _, a := range res.Data {
		on[a.ID] = a.State == "on"
	}
	return on, nil
}

// activityState starts or stops an activity: over MQTT, as the remote
// does, when Baton has the broker; else by running its start or stop
// sequence.
func (s *Server) activityState(r *http.Request) (any, error) {
	aid, err := id(r)
	if err != nil {
		return nil, err
	}
	var req struct {
		On bool `json:"on"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	err = s.activityControl(r, aid, req.On)
	if err == nil {
		s.cache.Clear() // the power states changed
		return map[string]string{"via": "mqtt"}, nil
	}
	if !errors.Is(err, errNoMQTT) && s.opts.Log != nil {
		s.opts.Log.Printf("starting activity %d over MQTT: %v; running its sequence instead", aid, err)
	}
	mid := 199
	if req.On {
		mid = 198
	}
	err = s.write(r, func(ctx context.Context, c *hub.Client) error {
		l, err := newLabels(ctx, c)
		if err != nil {
			return err
		}
		m := l.macro(aid, byte(mid))
		if m == nil {
			return fmt.Errorf("%w: activity %d has no start or stop sequence", errNotFound, aid)
		}
		return runMacro(ctx, c, aid, m)
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{"via": "steps"}, nil
}

// nowOn is what is on: the activity running, by the hub's MQTT answer
// when Baton has the broker, else by the hub's records.
func (s *Server) nowOn(r *http.Request) (any, error) {
	res := struct {
		Activities []int  `json:"activities"`
		Via        string `json:"via"`
		MQTT       bool   `json:"mqtt"`
	}{Activities: []int{}}
	_, berr := s.broker(r.Context())
	res.MQTT = berr == nil
	// The hub does not answer the MQTT list while it serves Baton's own
	// connection, so each ask waited out mqttWait (8 s) on every page.
	// After a miss, ask the hub directly for a while.
	s.mu.Lock()
	skip := time.Now().Before(s.mqttListOff)
	s.mu.Unlock()
	if !skip {
		states, err := s.activityStates(r)
		if err == nil {
			res.Via = "mqtt"
			for id, on := range states {
				if on {
					res.Activities = append(res.Activities, id)
				}
			}
			return res, nil
		}
		s.mu.Lock()
		s.mqttListOff = time.Now().Add(10 * time.Minute)
		s.mu.Unlock()
	}
	res.Via = "hub"
	s.cache.ExpireLists(10 * time.Second)
	err := s.read(r, func(ctx context.Context, c *hub.Client) error {
		acts, err := c.Activities(ctx)
		if err != nil {
			return err
		}
		for _, a := range acts {
			if a.PowerState != 0 {
				res.Activities = append(res.Activities, int(a.ID))
			}
		}
		return nil
	})
	return res, err
}

// SupervisorMQTT returns the broker Home Assistant's Supervisor offers
// apps (its MQTT broker app's), asked once and kept: for Options.MQTT.
func SupervisorMQTT(token string) func(ctx context.Context) (mqttc.Broker, error) {
	var mu sync.Mutex
	var kept *mqttc.Broker
	return func(ctx context.Context) (mqttc.Broker, error) {
		mu.Lock()
		defer mu.Unlock()
		if kept != nil {
			return *kept, nil
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://supervisor/services/mqtt", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return mqttc.Broker{}, fmt.Errorf("%w (asking Home Assistant for it: %v)", errNoMQTT, err)
		}
		defer func() { _ = res.Body.Close() }()
		var v struct {
			Data struct {
				Host     string `json:"host"`
				Port     int    `json:"port"`
				Username string `json:"username"`
				Password string `json:"password"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&v); err != nil || res.StatusCode != 200 || v.Data.Host == "" {
			return mqttc.Broker{}, fmt.Errorf("%w (Home Assistant has none: install its MQTT broker app)", errNoMQTT)
		}
		b := mqttc.Broker{Addr: net.JoinHostPort(v.Data.Host, fmt.Sprint(v.Data.Port)), User: v.Data.Username, Password: v.Data.Password}
		// On the host's network, the broker's name may not resolve: the
		// broker app listens on the host's port too.
		if _, err := net.DefaultResolver.LookupHost(ctx, v.Data.Host); err != nil {
			b.Addr = net.JoinHostPort("127.0.0.1", fmt.Sprint(v.Data.Port))
		}
		kept = &b
		return b, nil
	}
}
