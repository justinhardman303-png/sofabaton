// Package mqttc is a small MQTT 3.1.1 client: enough to publish a message
// and to wait for an answer on another topic, one connection per
// exchange. It is how sbx talks to the hub over its MQTT broker (see
// docs/protocol/mqtt.md).
package mqttc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"
)

// Broker is an MQTT broker and the account to use on it.
type Broker struct {
	// Addr is host:port.
	Addr     string
	User     string
	Password string
}

// ParseURL reads a broker from mqtt://user:password@host:port (port
// 1883 when left out).
func ParseURL(s string) (Broker, error) {
	u, err := url.Parse(s)
	if err != nil {
		return Broker{}, err
	}
	if u.Scheme != "mqtt" && u.Scheme != "tcp" {
		return Broker{}, fmt.Errorf("mqttc: %q: the broker's address is mqtt://user:password@host:port", s)
	}
	b := Broker{Addr: u.Host}
	if u.Port() == "" {
		b.Addr = net.JoinHostPort(u.Hostname(), "1883")
	}
	if u.User != nil {
		b.User = u.User.Username()
		b.Password, _ = u.User.Password()
	}
	return b, nil
}

// Message is a message received.
type Message struct {
	Topic   string
	Payload []byte
}

// Conn is a connection to a broker.
type Conn struct {
	c   net.Conn
	r   *bufio.Reader
	ids uint16
}

// ErrRefused is the broker refusing the connection.
var ErrRefused = errors.New("mqttc: the broker refused the connection")

// Dial connects to a broker as clientID.
func Dial(ctx context.Context, b Broker, clientID string) (*Conn, error) {
	var d net.Dialer
	nc, err := d.DialContext(ctx, "tcp", b.Addr)
	if err != nil {
		return nil, err
	}
	c := &Conn{c: nc, r: bufio.NewReader(nc)}
	if dl, ok := ctx.Deadline(); ok {
		_ = nc.SetDeadline(dl)
	}
	var vh []byte
	vh = appendString(vh, "MQTT")
	flags := byte(0x02) // clean session
	if b.User != "" {
		flags |= 0x80
		if b.Password != "" {
			flags |= 0x40
		}
	}
	vh = append(vh, 4, flags, 0, 60) // level 4 (3.1.1), keep-alive 60 s
	vh = appendString(vh, clientID)
	if b.User != "" {
		vh = appendString(vh, b.User)
		if b.Password != "" {
			vh = appendString(vh, b.Password)
		}
	}
	if err := c.send(0x10, vh); err != nil {
		_ = nc.Close()
		return nil, err
	}
	typ, body, err := c.read()
	if err != nil {
		_ = nc.Close()
		return nil, err
	}
	if typ>>4 != 2 || len(body) != 2 {
		_ = nc.Close()
		return nil, fmt.Errorf("mqttc: the broker answered the connect with packet %#x", typ)
	}
	if rc := body[1]; rc != 0 {
		_ = nc.Close()
		why := map[byte]string{1: "protocol version", 2: "client id", 3: "server unavailable", 4: "bad user name or password", 5: "not authorized"}[rc]
		return nil, fmt.Errorf("%w (%s)", ErrRefused, why)
	}
	return c, nil
}

// Close disconnects.
func (c *Conn) Close() error {
	_ = c.send(0xE0, nil)
	return c.c.Close()
}

// Publish sends a message, QoS 0.
func (c *Conn) Publish(topic string, payload []byte) error {
	body := appendString(nil, topic)
	return c.send(0x30, append(body, payload...))
}

// Subscribe subscribes to topics, QoS 0, and waits for the broker's
// acknowledgement.
func (c *Conn) Subscribe(topics ...string) error {
	c.ids++
	id := c.ids
	body := []byte{byte(id >> 8), byte(id)}
	for _, t := range topics {
		body = appendString(body, t)
		body = append(body, 0)
	}
	if err := c.send(0x82, body); err != nil {
		return err
	}
	for {
		typ, b, err := c.read()
		if err != nil {
			return err
		}
		if typ>>4 == 9 && len(b) >= 2 && uint16(b[0])<<8|uint16(b[1]) == id {
			for _, rc := range b[2:] {
				if rc == 0x80 {
					return errors.New("mqttc: the broker refused the subscription")
				}
			}
			return nil
		}
	}
}

// Next waits for the next message.
func (c *Conn) Next() (Message, error) {
	for {
		typ, b, err := c.read()
		if err != nil {
			return Message{}, err
		}
		if typ>>4 != 3 {
			continue
		}
		if len(b) < 2 {
			return Message{}, errors.New("mqttc: a short publish")
		}
		n := int(b[0])<<8 | int(b[1])
		if len(b) < 2+n {
			return Message{}, errors.New("mqttc: a short publish")
		}
		m := Message{Topic: string(b[2 : 2+n])}
		rest := b[2+n:]
		if qos := (typ >> 1) & 3; qos > 0 {
			if len(rest) < 2 {
				return Message{}, errors.New("mqttc: a short publish")
			}
			if qos == 1 {
				_ = c.send(0x40, rest[:2]) // PUBACK
			}
			rest = rest[2:]
		}
		m.Payload = rest
		return m, nil
	}
}

// Request publishes a message and waits for the first on answerTopic.
func Request(ctx context.Context, b Broker, clientID, topic string, payload []byte, answerTopic string) (Message, error) {
	c, err := Dial(ctx, b, clientID)
	if err != nil {
		return Message{}, err
	}
	defer func() { _ = c.Close() }()
	if err := c.Subscribe(answerTopic); err != nil {
		return Message{}, err
	}
	if err := c.Publish(topic, payload); err != nil {
		return Message{}, err
	}
	for {
		m, err := c.Next()
		if err != nil {
			if ctx.Err() != nil {
				return Message{}, ctx.Err()
			}
			return Message{}, err
		}
		if m.Topic == answerTopic {
			return m, nil
		}
	}
}

// Send publishes one message.
func Send(ctx context.Context, b Broker, clientID, topic string, payload []byte) error {
	c, err := Dial(ctx, b, clientID)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	return c.Publish(topic, payload)
}

func (c *Conn) send(typ byte, body []byte) error {
	p := []byte{typ}
	n := len(body)
	for {
		d := byte(n % 128)
		n /= 128
		if n > 0 {
			d |= 0x80
		}
		p = append(p, d)
		if n == 0 {
			break
		}
	}
	_, err := c.c.Write(append(p, body...))
	return err
}

func (c *Conn) read() (byte, []byte, error) {
	typ, err := c.r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	n, mul := 0, 1
	for i := 0; ; i++ {
		d, err := c.r.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		n += int(d&0x7F) * mul
		if d&0x80 == 0 {
			break
		}
		if mul *= 128; i == 3 {
			return 0, nil, errors.New("mqttc: a bad length")
		}
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(c.r, b); err != nil {
		return 0, nil, err
	}
	return typ, b, nil
}

func appendString(b []byte, s string) []byte {
	return append(append(b, byte(len(s)>>8), byte(len(s))), s...)
}

// ClientID makes a client id unique enough for one exchange.
func ClientID(prefix string) string {
	return strings.ToLower(prefix) + fmt.Sprintf("-%x", time.Now().UnixNano()&0xFFFFFFFF)
}
