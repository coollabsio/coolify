// Package realtime is the WebSocket server that tells open pages about changes. It replaces Laravel Reverb with the
// settings of config/reverb.php: protocol 7 of Pusher, one application, and no scaling through Redis.
//
// Coolify uses only private channels. Presence channels are refused, and a cache channel is a normal channel.
package realtime

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	activityTimeout    = 30 // Seconds without a message after which pusher-js sends a ping.
	pingInterval       = time.Minute
	maxMessageBytes    = 10_000
	maxRequestBytes    = 64_000
	maxChannels        = 1000 // For each connection.
	maxChannelName     = 164
	signatureTolerance = 10 * time.Minute

	// A client that reads slower than this loses its connection, and pusher-js connects again.
	maxQueueBytes = 4 << 20
	writeTimeout  = 30 * time.Second
	stopTimeout   = 3 * time.Second
)

// Config has the credentials of the one application.
type Config struct{ AppID, Key, Secret string }

// Server is an http.Handler. One mutex guards all its state and the state of its connections.
type Server struct {
	config   Config
	mux      *http.ServeMux
	upgrader websocket.Upgrader
	writers  sync.WaitGroup

	mu          sync.Mutex
	stopped     bool
	connections map[*connection]struct{}
	channels    map[string]map[*connection]struct{}
}

func New(config Config) *Server {
	s := &Server{
		config: config, mux: http.NewServeMux(), connections: map[*connection]struct{}{}, channels: map[string]map[*connection]struct{}{},
		upgrader: websocket.Upgrader{
			WriteBufferPool: &sync.Pool{}, // Idle connections need no buffer.
			// allowed_origins is "*": a private channel needs a signature that only a signed-in page can get.
			CheckOrigin: func(*http.Request) bool { return true },
		},
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Serve answers until the context ends. Then it closes every connection, and the pages connect again.
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: maxRequestBytes}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case err := <-failed:
			return err
		case now := <-ticker.C:
			s.checkIdle(now)
		case <-ctx.Done():
			deadline, cancel := context.WithTimeout(context.Background(), stopTimeout)
			defer cancel()
			err := server.Shutdown(deadline)
			s.stop(deadline)
			if errors.Is(err, context.DeadlineExceeded) {
				return server.Close()
			}
			return err
		}
	}
}

func (s *Server) stop(ctx context.Context) {
	s.mu.Lock()
	s.stopped = true
	for c := range s.connections {
		s.finish(c, websocket.CloseGoingAway)
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.writers.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// checkIdle ends each connection that did not answer the ping of the last round, and sends a ping to each other
// connection without a message in the interval.
func (s *Server) checkIdle(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.connections {
		switch {
		case now.Sub(c.lastSeen) < pingInterval:
		case c.pinged:
			s.push(c, failure(4201, "Pong reply not received in time"))
			s.finish(c, 0)
		default:
			c.pinged = true
			if c.controlFrames {
				s.push(c, pingFrame)
			} else {
				s.push(c, encode(message{Event: "pusher:ping"}))
			}
		}
	}
}

// broadcast sends one frame to all subscribers of the channel except one.
func (s *Server) broadcast(channel string, except string, m message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.channels[channel]) == 0 {
		return
	}
	m.Channel = channel
	frame := encode(m)
	for c := range s.channels[channel] {
		if c.id != except {
			s.push(c, frame)
		}
	}
}

// push needs the mutex. It never waits: a client with a full queue is too slow and loses its connection.
func (s *Server) push(c *connection, f frame) {
	if c.finished {
		return
	}
	if c.queued += f.size; c.queued > maxQueueBytes {
		s.finish(c, 0)
		c.socket.NetConn().Close()
		return
	}
	c.queue = append(c.queue, f)
	c.signal()
}

// finish needs the mutex. It removes the connection, which closes after the frames in its queue. Without a code the
// connection closes without a close frame, like Reverb.
func (s *Server) finish(c *connection, code int) {
	if c.finished {
		return
	}
	c.finished, c.closeCode = true, code
	delete(s.connections, c)
	for channel := range c.channels {
		s.leave(c, channel)
	}
	c.signal()
}

func (s *Server) leave(c *connection, channel string) {
	delete(c.channels, channel)
	delete(s.channels[channel], c)
	if len(s.channels[channel]) == 0 {
		delete(s.channels, channel)
	}
}
