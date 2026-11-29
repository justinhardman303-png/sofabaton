package mqttc

import (
	"bufio"
	"context"
	"net"
	"sync"
)

// Fake is a broker for tests: it takes any account, routes messages to
// subscribers of their exact topic, and hands each message published to
// Handle, whose answers it publishes.
type Fake struct {
	// Handle, if set, gets every message published and returns messages
	// to publish in answer (as a hub would).
	Handle func(Message) []Message

	ln   net.Listener
	mu   sync.Mutex
	subs map[*Conn][]string
	got  []Message
}

// NewFake starts a fake broker on a local port.
func NewFake() (*Fake, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &Fake{ln: ln, subs: map[*Conn][]string{}}
	go f.serve()
	return f, nil
}

// Addr is the broker's host:port.
func (f *Fake) Addr() string { return f.ln.Addr().String() }

// Close stops the broker.
func (f *Fake) Close() error { return f.ln.Close() }

// Published is the messages published to the broker so far.
func (f *Fake) Published() []Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Message(nil), f.got...)
}

func (f *Fake) serve() {
	for {
		nc, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.client(&Conn{c: nc, r: bufio.NewReader(nc)})
	}
}

func (f *Fake) client(c *Conn) {
	defer func() {
		f.mu.Lock()
		delete(f.subs, c)
		f.mu.Unlock()
		_ = c.c.Close()
	}()
	for {
		typ, b, err := c.read()
		if err != nil {
			return
		}
		switch typ >> 4 {
		case 1: // CONNECT
			_ = c.send(0x20, []byte{0, 0})
		case 8: // SUBSCRIBE
			if len(b) < 2 {
				return
			}
			var topics []string
			acks := []byte{b[0], b[1]}
			for rest := b[2:]; len(rest) >= 3; {
				n := int(rest[0])<<8 | int(rest[1])
				if len(rest) < 3+n {
					return
				}
				topics = append(topics, string(rest[2:2+n]))
				acks = append(acks, 0)
				rest = rest[3+n:]
			}
			f.mu.Lock()
			f.subs[c] = append(f.subs[c], topics...)
			f.mu.Unlock()
			_ = c.send(0x90, acks)
		case 3: // PUBLISH (QoS 0 from our client)
			n := int(b[0])<<8 | int(b[1])
			m := Message{Topic: string(b[2 : 2+n]), Payload: append([]byte(nil), b[2+n:]...)}
			f.mu.Lock()
			f.got = append(f.got, m)
			f.mu.Unlock()
			f.route(m)
			if f.Handle != nil {
				for _, a := range f.Handle(m) {
					f.route(a)
				}
			}
		case 14: // DISCONNECT
			return
		}
	}
}

func (f *Fake) route(m Message) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for c, topics := range f.subs {
		for _, t := range topics {
			if t == m.Topic {
				_ = c.Publish(m.Topic, m.Payload)
			}
		}
	}
}
