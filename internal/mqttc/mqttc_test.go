package mqttc

import (
	"context"
	"testing"
	"time"
)

func TestRequest(t *testing.T) {
	f, err := NewFake()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.Handle = func(m Message) []Message {
		if m.Topic == "q" {
			return []Message{{Topic: "a", Payload: append([]byte("re:"), m.Payload...)}}
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b := Broker{Addr: f.Addr(), User: "u", Password: "p"}
	m, err := Request(ctx, b, ClientID("test"), "q", []byte("hi"), "a")
	if err != nil {
		t.Fatal(err)
	}
	if string(m.Payload) != "re:hi" {
		t.Fatalf("answer %q", m.Payload)
	}
	if err := Send(ctx, b, ClientID("test"), "x", []byte("1")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := f.Published(); len(got) != 2 || got[1].Topic != "x" {
		t.Fatalf("published %+v", got)
	}
}

func TestParseURL(t *testing.T) {
	b, err := ParseURL("mqtt://me:secret@10.0.0.5")
	if err != nil || b.Addr != "10.0.0.5:1883" || b.User != "me" || b.Password != "secret" {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := ParseURL("http://x"); err == nil {
		t.Fatal("http taken")
	}
}
