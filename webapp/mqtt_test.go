package webapp

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/brunoga/sofabaton/internal/mqttc"
)

// With a broker, Start and Stop go to the hub over MQTT, as the
// remote's, and what is on is the hub's answer; without, Start runs the
// activity's sequence.
func TestActivityOverMQTT(t *testing.T) {
	f, err := mqttc.NewFake()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Handle = func(m mqttc.Message) []mqttc.Message {
		if strings.HasSuffix(m.Topic, "/list_request") {
			mac := strings.Split(m.Topic, "/")[1]
			return []mqttc.Message{{Topic: "activity/" + mac + "/list", Payload: []byte(`{"data":[{"activity_id":101,"state":"on","activity_name":"Watch a Movie"}],"activity_count":1}`)}}
		}
		return nil
	}
	opts, err := Demo(context.Background(), Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	opts.MQTT = func(context.Context) (mqttc.Broker, error) { return mqttc.Broker{Addr: f.Addr()}, nil }
	s := New(opts)
	ts := httptest.NewServer(s)
	defer func() { ts.Close(); _ = s.Close() }()

	var res map[string]string
	if c := call(t, ts, "POST", "activities/101/state", map[string]any{"on": true}, &res); c != 200 || res["via"] != "mqtt" {
		t.Fatalf("start %d %v", c, res)
	}
	var sent mqttc.Message
	for try := 0; try < 50 && sent.Topic == ""; try++ {
		for _, m := range f.Published() {
			if strings.HasSuffix(m.Topic, "/activity_control_down") {
				sent = m
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	var p struct {
		Data struct {
			ID    int    `json:"activity_id"`
			State string `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal(sent.Payload, &p); err != nil || p.Data.ID != 101 || p.Data.State != "on" || !strings.HasPrefix(sent.Topic, "activity/") {
		t.Fatalf("sent %s %s", sent.Topic, sent.Payload)
	}
	var now struct {
		Activities []int
		Via        string
	}
	call(t, ts, "GET", "now", nil, &now)
	if now.Via != "mqtt" || len(now.Activities) != 1 || now.Activities[0] != 101 {
		t.Fatalf("now %+v", now)
	}

	plain := demo(t)
	if c := call(t, plain, "POST", "activities/101/state", map[string]any{"on": true}, &res); c != 200 || res["via"] != "steps" {
		t.Fatalf("start without a broker %d %v", c, res)
	}
	call(t, plain, "GET", "now", nil, &now)
	if now.Via != "hub" {
		t.Fatalf("now without a broker %+v", now)
	}
}
