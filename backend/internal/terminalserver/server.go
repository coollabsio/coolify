// Package terminalserver connects the terminal of a page with a shell on a server. It replaces the Node program in
// docker/coolify-terminal and has the same messages.
//
// The page logs in with its cookies and then sends a token that works one time. Coolify gives the SSH command or
// the container of a Node for the token. The page never sends a command or an address itself.
package terminalserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const (
	path            = "/terminal/ws"
	maxMessageBytes = 1 << 20
	maxFailedChecks = 3
	writeTimeout    = 30 * time.Second
	closeTimeout    = 2 * time.Second
	stopTimeout     = 4 * time.Second
)

// Server is an http.Handler.
type Server struct {
	coolify  string
	client   *http.Client
	log      *slog.Logger // nil without debug messages
	upgrader websocket.Upgrader
	running  sync.WaitGroup
	stopping chan struct{}

	heartbeat     time.Duration
	checkInterval time.Duration
	maxDuration   time.Duration
	idleTimeout   time.Duration // 0 keeps a command without output until maxDuration.
}

// New returns a server that asks Coolify at an address such as http://127.0.0.1:8080. log can be nil.
func New(coolify string, log *slog.Logger) *Server {
	return &Server{
		coolify: coolify, log: log, stopping: make(chan struct{}),
		client: &http.Client{
			Transport:     &http.Transport{MaxIdleConnsPerHost: 8, IdleConnTimeout: 30 * time.Second}, // Never through a proxy.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		// The page can have another host name than this server, so the origin does not decide. A page of another origin
		// cannot read a token, and without a token a connection can do nothing.
		upgrader:  websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }},
		heartbeat: 30 * time.Second, checkInterval: time.Minute, maxDuration: 8 * time.Hour,
	}
}

func (s *Server) debug(text string, args ...any) {
	if s.log != nil {
		s.log.Info(text, args...)
	}
}

// Serve answers until the context ends. Then it ends each shell.
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	close(s.stopping)
	deadline, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	err := server.Shutdown(deadline)
	done := make(chan struct{})
	go func() { s.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-deadline.Done():
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return server.Close()
	}
	return err
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case websocket.IsWebSocketUpgrade(r):
		if r.URL.Path != path {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		s.running.Add(1)
		defer s.running.Done()
		s.connect(w, r)
	case r.URL.Path == "/ready":
		w.Write([]byte("OK"))
	default:
		http.Error(w, "Not Found", http.StatusNotFound)
	}
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request) {
	header, refused := s.login(r)
	if r.Context().Err() != nil {
		return
	}
	socket, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // The upgrader sent the answer.
	}
	defer socket.Close()
	socket.SetReadLimit(maxMessageBytes)
	c := &session{server: s, socket: socket, header: header}
	if refused != nil {
		c.refuse(*refused)
		return
	}
	c.run()
}

// session is one WebSocket connection. It has at most one process at a time.
type session struct {
	server *Server
	socket *websocket.Conn
	header http.Header
	hosts  []string

	alive   atomic.Bool // It answered the last ping.
	writing sync.Mutex
	process *process // Only the goroutine of run uses this field.
}

func (c *session) send(kind int, data []byte) {
	c.writing.Lock()
	defer c.writing.Unlock()
	c.socket.SetWriteDeadline(time.Now().Add(writeTimeout))
	if c.socket.WriteMessage(kind, data) != nil {
		c.socket.NetConn().Close() // Ends run.
	}
}

// sendText sends a message of this server. The output of a shell has binary frames, so it cannot look like one.
func (c *session) sendText(text string) { c.send(websocket.TextMessage, []byte(text)) }

func (c *session) refuse(r refusal) {
	c.server.debug("Closing a connection.", "code", r.code, "reason", r.reason)
	deadline := time.Now().Add(closeTimeout)
	c.socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(r.code, r.reason), deadline)
	c.socket.SetReadDeadline(deadline)
	for {
		if _, _, err := c.socket.NextReader(); err != nil {
			return
		}
	}
}

func (c *session) run() {
	done := make(chan struct{})
	defer close(done)
	c.alive.Store(true)
	c.socket.SetPongHandler(func(string) error { c.alive.Store(true); return nil })
	c.server.running.Go(func() { c.beat(done) })

	var ok bool
	if c.hosts, ok = c.server.authorizedHosts(context.Background(), c.header); !ok {
		c.refuse(refusal{unavailable, "Failed to fetch terminal authorization data"})
		return
	}
	stop := func() {
		if c.process != nil {
			c.process.stop("disconnected")
		}
	}
	defer stop()
	for {
		_, data, err := c.socket.ReadMessage()
		if errors.Is(err, websocket.ErrReadLimit) {
			// The page gets the close code only when the rest of the message is read before the end of the connection.
			c.server.running.Go(stop)
			c.socket.NetConn().SetReadDeadline(time.Now().Add(closeTimeout / 4))
			io.Copy(io.Discard, c.socket.NetConn())
		}
		if err != nil {
			return
		}
		if refused := c.receive(data); refused != nil {
			c.server.running.Go(stop) // The shell must not wait for the close handshake.
			c.refuse(*refused)
			return
		}
	}
}

// beat ends a connection that does not answer pings, and each connection when the server stops.
func (c *session) beat(done <-chan struct{}) {
	ticker := time.NewTicker(c.server.heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-c.server.stopping:
			c.socket.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, ""), time.Now().Add(time.Second))
			c.socket.NetConn().Close()
			return
		case <-ticker.C:
			if !c.alive.Swap(false) {
				c.socket.NetConn().Close()
				return
			}
			c.socket.WriteControl(websocket.PingMessage, nil, time.Now().Add(c.server.heartbeat/2)) // Waits for a slow write.
		}
	}
}

func (c *session) active() bool { return c.process != nil && c.process.active() }

// receive handles a message: a JSON object with the name of the action. It returns a refusal for a wrong token.
func (c *session) receive(data []byte) *refusal {
	var message map[string]json.RawMessage
	if json.Unmarshal(data, &message) != nil {
		return nil
	}
	for _, name := range []string{"ping", "resize", "message", "pause", "resume", "checkActive", "terminalToken"} {
		value, found := message[name]
		if !found {
			continue
		}
		switch {
		case name == "ping":
			c.sendText("pong")
		case name == "checkActive":
			c.checkActive(text(value) == "force")
		case name == "terminalToken":
			return c.redeem(text(value))
		case !c.active():
		case name == "message":
			if input := text(value); input != "" && c.process.write(input) {
				c.end(c.process, "disconnected", "the program did not read its input.")
			}
		case name == "resize":
			var size struct{ Cols, Rows any }
			json.Unmarshal(value, &size)
			c.process.client.resize(dimension(size.Cols, defaultCols), dimension(size.Rows, defaultRows))
		case name == "pause":
			c.process.pause()
		case name == "resume":
			c.process.resume()
		}
	}
	return nil
}

// text returns "" for a value that is no text.
func text(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

func dimension(value any, fallback uint16) uint16 {
	if number, ok := value.(float64); ok && number == math.Trunc(number) && number > 0 && number <= 1000 {
		return uint16(number)
	}
	return fallback
}

func (c *session) checkActive(force bool) {
	if force && c.active() {
		c.process.stop("replaced")
		return
	}
	if c.active() {
		c.sendText("true")
	} else {
		c.sendText("false")
	}
}

var tokenPattern = regexp.MustCompile(`^[a-zA-Z0-9]{64}$`)

// redeem starts the shell of a token.
func (c *session) redeem(token string) *refusal {
	if !tokenPattern.MatchString(token) {
		return &refusal{tokenRefused, "Unauthorized: Invalid terminal token"}
	}
	var grant struct {
		Command string `json:"command"`
		Node    struct {
			UUID      string `json:"uuid"`
			Container string `json:"container"`
		} `json:"node"` // In place of the command: a container of a Node.
		ID string `json:"session_id"`
	}
	rejected := &refusal{tokenRefused, "Unauthorized: Terminal token was rejected"}
	response, err := c.server.post(context.Background(), "/terminal/session", c.header, map[string]string{"token": token})
	if err != nil || response.status != http.StatusOK || !response.decode(&grant) || (grant.Command == "") == (grant.Node.Container == "") || grant.ID == "" {
		c.server.debug("Coolify refused a token.", "status", response.status, "error", err)
		return rejected
	}
	// Also waits for the "pty-exited" of a shell that is over, which must come before the next "pty-ready".
	if c.process != nil && !c.process.stop("replaced") {
		c.server.reportEnd(grant.ID, "rejected")
		c.sendText("unprocessable")
		return nil
	}
	if grant.Node.Container != "" {
		err := c.start(grant.ID, func(onOutput func([]byte), onEnd func(string)) (*process, error) {
			return startNode(grant.Node.UUID, grant.Node.Container, onOutput, onEnd)
		})
		if err != nil {
			c.server.reportEnd(grant.ID, "rejected")
			c.sendText("Terminal session ended: " + err.Error())
			c.sendText("pty-exited")
		}
		return nil
	}
	args, err := sshArguments(grant.Command, c.hosts)
	if err != nil {
		c.server.debug("Refused a command.", "error", err)
		c.server.reportEnd(grant.ID, "rejected")
		c.sendText(err.Error())
		return nil
	}
	if err := c.start(grant.ID, func(onOutput func([]byte), onEnd func(string)) (*process, error) {
		return startSSH(args, onOutput, onEnd)
	}); err != nil {
		c.server.debug("Cannot start ssh.", "error", err)
		c.server.reportEnd(grant.ID, "rejected")
		return rejected
	}
	return nil
}

func (c *session) start(id string, open func(onOutput func([]byte), onEnd func(reason string)) (*process, error)) error {
	ready := make(chan struct{}) // The page must get "pty-ready" before the output.
	defer close(ready)
	p, err := open(func(output []byte) {
		<-ready
		c.send(websocket.BinaryMessage, output)
	}, func(reason string) {
		<-ready
		c.server.reportEnd(id, reason)
		c.sendText("pty-exited")
	})
	if err != nil {
		return err
	}
	c.process = p
	c.server.running.Go(func() { c.watch(p, id) })
	c.sendText("pty-ready")
	return nil
}

// watch ends the process after the time limits, and when Coolify no longer allows it: after a logout, a lost role, a
// removal from the team, or when terminals were turned off on the server.
func (c *session) watch(p *process, id string) {
	limit := time.NewTimer(c.server.maxDuration)
	defer limit.Stop()
	ticker := time.NewTicker(c.server.checkInterval)
	defer ticker.Stop()
	failed := 0
	for {
		select {
		case <-p.ended:
			return
		case <-limit.C:
			c.end(p, "max_duration", "it reached the maximum duration of "+hours(c.server.maxDuration)+" hours.")
			return
		case <-ticker.C:
		}
		if idle := c.server.idleTimeout; idle > 0 && p.idle() >= idle {
			c.end(p, "idle", "no input or output for "+minutes(idle)+" minutes.")
			return
		}
		switch c.server.checkAccess(c.header, id) {
		case accessAllowed:
			failed = 0
		case accessRevoked:
			c.end(p, "revoked", "access to this terminal was revoked.")
			return
		case accessUnknown: // For example during an upgrade.
			if failed++; failed == maxFailedChecks {
				c.end(p, "revoked", "Coolify could not verify access to this terminal.")
				return
			}
		}
	}
}

func (c *session) end(p *process, reason, notice string) {
	if p.active() {
		c.sendText("Terminal session ended: " + notice)
		p.stop(reason)
	}
}

func hours(d time.Duration) string   { return strconv.FormatFloat(d.Hours(), 'f', -1, 64) }
func minutes(d time.Duration) string { return strconv.FormatFloat(d.Minutes(), 'f', -1, 64) }
