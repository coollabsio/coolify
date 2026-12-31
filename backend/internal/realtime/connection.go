package realtime

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/access"

	"github.com/gorilla/websocket"
)

type connection struct {
	id     string
	socket *websocket.Conn
	wake   chan struct{} // Has room for one signal: the queue changed or the connection finished.

	// The mutex of the server guards these fields.
	queue         []frame
	queued        int               // Bytes in the queue.
	channels      map[string]string // The user of each channel, from the signed channel data.
	lastSeen      time.Time
	pinged        bool
	controlFrames bool // The client uses WebSocket pings, so it gets them too. A browser cannot send them.
	finished      bool
	closeCode     int
	address       string // Empty when the connection is not counted.
}

// message is a frame. Data is a text with JSON, except in the event of a client.
type message struct {
	Event   string `json:"event"`
	Data    any    `json:"data,omitempty"`
	Channel string `json:"channel,omitempty"`
	UserID  string `json:"user_id,omitempty"`
}

// frame can be in the queues of many connections.
type frame struct {
	message *websocket.PreparedMessage
	size    int
}

var pingFrame = prepare(websocket.PingMessage, nil)

func prepare(kind int, data []byte) frame {
	message, err := websocket.NewPreparedMessage(kind, data)
	if err != nil {
		panic(err) // Only for an unknown kind.
	}
	return frame{message, len(data)}
}

func marshal(value any) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		panic(err) // The values are texts, numbers and JSON that was read before.
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func encode(m message) frame {
	return prepare(websocket.TextMessage, []byte(marshal(m)))
}

func failure(code int, text string) frame {
	return encode(message{Event: "pusher:error", Data: marshal(struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}{code, text})})
}

// limitAddress gives the key that counts a connection, or "" for an address that is not limited.
// Private and loopback addresses can be shared by a proxy, such as Nginx in this container or a container
// in the local Docker network, when its forwarded headers are missing. Limiting them would lock out all users.
func (s *Server) limitAddress(r *http.Request) string {
	trusted := ""
	if s.config.DB != nil {
		if err := s.config.DB.QueryRowContext(r.Context(), "SELECT COALESCE(trusted_proxies,'') FROM instance_settings WHERE id=0").Scan(&trusted); err != nil {
			trusted = ""
		}
	}
	addr := access.ClientIP(r, trusted, s.config.Cloud).Unmap()
	if !addr.IsValid() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || !addr.IsGlobalUnicast() {
		return ""
	}
	if addr.Is6() { // One client can have all addresses of its network.
		if network, err := addr.WithZone("").Prefix(64); err == nil {
			return network.String()
		}
	}
	return addr.String()
}

func (s *Server) releaseAddress(address string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.release(address)
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	address := s.limitAddress(r)
	if address != "" {
		s.mu.Lock()
		if s.addresses[address] >= maxConnectionsPerAddress {
			s.mu.Unlock()
			http.Error(w, "Too many connections.", http.StatusTooManyRequests)
			return
		}
		s.addresses[address]++
		s.mu.Unlock()
	}
	socket, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.releaseAddress(address)
		return // The upgrader sent the answer.
	}
	defer socket.Close()
	if r.PathValue("key") != s.config.Key {
		s.releaseAddress(address)
		socket.SetWriteDeadline(time.Now().Add(writeTimeout))
		socket.WritePreparedMessage(failure(4001, "Application does not exist").message)
		return
	}
	socket.SetReadLimit(maxMessageBytes)
	c := &connection{
		id: fmt.Sprintf("%d.%d", 1+rand.IntN(1_000_000_000), 1+rand.IntN(1_000_000_000)), socket: socket,
		wake: make(chan struct{}, 1), channels: map[string]string{}, lastSeen: time.Now(), address: address,
	}
	control := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		c.controlFrames = true
		c.touch()
	}
	answer := socket.PingHandler()
	socket.SetPingHandler(func(data string) error { control(); return answer(data) })
	socket.SetPongHandler(func(string) error { control(); return nil })

	if !s.open(c) {
		s.releaseAddress(address)
		return
	}
	go s.write(c)
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.finish(c, 0)
	}()
	for {
		_, data, err := socket.ReadMessage()
		if err != nil {
			return
		}
		s.receive(c, data)
	}
}

func (s *Server) open(c *connection) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return false
	}
	s.connections[c] = struct{}{}
	s.writers.Add(1)
	s.push(c, encode(message{Event: "pusher:connection_established", Data: marshal(struct {
		SocketID        string `json:"socket_id"`
		ActivityTimeout int    `json:"activity_timeout"`
	}{c.id, activityTimeout})}))
	return true
}

func (s *Server) write(c *connection) {
	defer s.writers.Done()
	defer c.socket.Close()
	for range c.wake {
		s.mu.Lock()
		frames, finished, code := c.queue, c.finished, c.closeCode
		c.queue, c.queued = nil, 0
		s.mu.Unlock()
		for _, f := range frames {
			c.socket.SetWriteDeadline(time.Now().Add(writeTimeout))
			if c.socket.WritePreparedMessage(f.message) != nil {
				return
			}
		}
		if finished {
			if code != 0 {
				c.socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
			}
			return
		}
	}
}

func (c *connection) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *connection) touch() { c.lastSeen, c.pinged = time.Now(), false }

var errFormat = errors.New("invalid message format")

func (s *Server) receive(c *connection, data []byte) {
	s.mu.Lock()
	c.touch()
	s.mu.Unlock()
	if err := s.handle(c, data); err != nil {
		s.reply(c, failure(4200, "Invalid message format"))
	}
}

func (s *Server) reply(c *connection, f frame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.push(c, f)
}

// handle returns an error for a message with a wrong format.
func (s *Server) handle(c *connection, data []byte) error {
	// A map compares the names exactly. The fields of a struct also match in other letter cases.
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return errFormat
	}
	event, ok := text(fields["event"])
	if !ok || event == "" {
		return errFormat
	}
	payload := fields["data"]
	if inner, ok := text(payload); ok && json.Valid([]byte(inner)) {
		payload = json.RawMessage(inner)
	}
	name, internal := strings.CutPrefix(event, "pusher:")
	if !internal {
		return s.clientEvent(c, event, fields["channel"], payload)
	}
	switch name {
	case "ping":
		s.reply(c, encode(message{Event: "pusher:pong"}))
		return nil
	case "pong":
		return nil
	case "subscribe", "unsubscribe":
		var values map[string]json.RawMessage
		if json.Unmarshal(payload, &values) != nil {
			return errFormat
		}
		channel, ok := text(values["channel"])
		if !ok || channel == "" {
			return errFormat
		}
		if name == "subscribe" {
			return s.subscribe(c, channel, values["auth"], values["channel_data"])
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.leave(c, channel)
		return nil
	}
	return errFormat
}

// text returns a JSON text. A missing value and null are no text.
func text(raw json.RawMessage) (string, bool) {
	var value *string
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil || value == nil {
		return "", false
	}
	return *value, true
}

func isNull(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

func (s *Server) subscribe(c *connection, channel string, rawAuth, rawData json.RawMessage) error {
	auth, isText := text(rawAuth)
	if !isText && !isNull(rawAuth) {
		return errFormat
	}
	data, isText := text(rawData)
	if !isText && !isNull(rawData) || data != "" && !json.Valid([]byte(data)) {
		return errFormat
	}
	refuse := func(kind, reason string) error {
		s.reply(c, encode(message{Event: "pusher:subscription_error", Channel: channel, Data: marshal(struct {
			Type   string `json:"type"`
			Error  string `json:"error"`
			Status int    `json:"status"`
		}{kind, reason, 4300})}))
		return nil
	}
	if utf8.RuneCountInString(channel) > maxChannelName {
		return refuse("InvalidChannelName", "Channel name is too long")
	}
	if strings.HasPrefix(channel, "presence") {
		return refuse("InvalidChannelName", "Presence channels are not supported")
	}
	if strings.HasPrefix(channel, "private") && !s.signed(c.id, channel, data, auth) {
		s.reply(c, failure(4009, "Connection is unauthorized"))
		return nil
	}

	identity := userID(data)
	if strings.HasPrefix(channel, "private") && s.config.DB != nil {
		user, err := strconv.ParseInt(identity, 10, 64)
		if err != nil {
			return refuse("AuthError", "Missing user")
		}
		ctx, cancel := context.WithTimeout(context.Background(), accessTimeout)
		defer cancel()
		if allowed, err := Allowed(ctx, s.config.DB, user, channel); err != nil || !allowed {
			return refuse("AuthError", "Access denied")
		}
	}
	s.mu.Lock()
	_, member := c.channels[channel]
	if full := !member && len(c.channels) >= maxChannels; full {
		s.mu.Unlock()
		return refuse("LimitReached", "Connection is over channel quota")
	}
	defer s.mu.Unlock()
	if c.finished {
		return nil
	}
	c.channels[channel] = identity
	if s.channels[channel] == nil {
		s.channels[channel] = map[*connection]struct{}{}
	}
	s.channels[channel][c] = struct{}{}
	s.push(c, encode(message{Event: "pusher_internal:subscription_succeeded", Data: "{}", Channel: channel}))
	return nil
}

// signed checks the signature that /broadcasting/auth gives to a user who may read the channel.
func (s *Server) signed(socketID, channel, data, auth string) bool {
	subject := socketID + ":" + channel
	if data != "" {
		subject += ":" + data
	}
	_, signature, found := strings.Cut(auth, ":")
	return found && hmac.Equal([]byte(s.sign(subject)), []byte(signature))
}

func (s *Server) sign(subject string) string {
	mac := hmac.New(sha256.New, []byte(s.config.Secret))
	mac.Write([]byte(subject))
	return hex.EncodeToString(mac.Sum(nil))
}

func userID(data string) string {
	var user struct {
		ID json.RawMessage `json:"user_id"`
	}
	if json.Unmarshal([]byte(data), &user) != nil || isNull(user.ID) {
		return ""
	}
	if id, ok := text(user.ID); ok {
		return id
	}
	return string(user.ID)
}

// clientEvent passes an event of a member of the channel to the other members.
func (s *Server) clientEvent(c *connection, event string, rawChannel, data json.RawMessage) error {
	channel, ok := text(rawChannel)
	if !ok || channel == "" || !isNull(data) && data[0] != '{' && data[0] != '[' {
		return errFormat
	}
	if !strings.HasPrefix(event, "client-") {
		return nil
	}
	s.mu.Lock()
	user, member := c.channels[channel]
	s.mu.Unlock()
	if !member {
		s.reply(c, failure(4009, "The client is not a member of the specified channel."))
		return nil
	}
	if isNull(data) {
		data = json.RawMessage("null")
	}
	s.broadcast(channel, c.id, message{Event: event, Data: data, UserID: user})
	return nil
}
