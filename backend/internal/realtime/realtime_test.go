package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

var testConfig = Config{AppID: "app-id", Key: "app-key", Secret: "app-secret"}

// The reference file has the output of Laravel Reverb 1.x with the same client. To record it again, start Reverb with the
// credentials app-id, app-key and app-secret, and run: node testdata/client.mjs http://127.0.0.1:6001 > testdata/reverb.json
func TestBrowserClientGetsTheFramesOfReverb(t *testing.T) {
	if _, err := os.Stat("../../../node_modules/pusher-js"); err != nil {
		t.Skip("needs the packages of the frontend")
	}
	server := httptest.NewServer(newServer(testConfig))
	defer server.Close()
	command := exec.CommandContext(t.Context(), "node", "testdata/client.mjs", server.URL)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	reference, err := os.ReadFile("testdata/reverb.json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(reference, &want); err != nil {
		t.Fatal(err)
	}
	for name := range want {
		if !reflect.DeepEqual(got[name], want[name]) {
			t.Errorf("%s\n got %s\nwant %s", name, marshal(got[name]), marshal(want[name]))
		}
	}
}

func dial(t testing.TB, address string) (*websocket.Conn, string) {
	t.Helper()
	socket, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(address, "http")+"/app/app-key", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { socket.Close() })
	socket.SetReadDeadline(time.Now().Add(20 * time.Second))
	var established struct {
		SocketID string `json:"socket_id"`
	}
	if err := json.Unmarshal([]byte(read(t, socket).Data.(string)), &established); err != nil {
		t.Fatal(err)
	}
	return socket, established.SocketID
}

func read(t testing.TB, socket *websocket.Conn) (m message) {
	t.Helper()
	if err := socket.ReadJSON(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func subscribe(t testing.TB, s *Server, socket *websocket.Conn, id string) {
	t.Helper()
	socket.WriteJSON(map[string]any{"event": "pusher:subscribe", "data": map[string]string{"channel": "private-team.1", "auth": "app-key:" + s.sign(id+":private-team.1")}})
	if m := read(t, socket); m.Event != "pusher_internal:subscription_succeeded" {
		t.Fatal(m)
	}
}

func TestIdleConnectionGetsAPingAndEndsWithoutAnAnswer(t *testing.T) {
	s := newServer(testConfig)
	server := httptest.NewServer(s)
	defer server.Close()
	quiet, _ := dial(t, server.URL)
	answers, _ := dial(t, server.URL)

	s.checkIdle(time.Now().Add(pingInterval / 2)) // Too early for a ping.
	s.checkIdle(time.Now().Add(2 * pingInterval))
	for _, socket := range []*websocket.Conn{quiet, answers} {
		if m := read(t, socket); m.Event != "pusher:ping" {
			t.Fatal(m)
		}
	}
	answers.WriteJSON(map[string]string{"event": "pusher:pong"})
	answers.WriteJSON(map[string]string{"event": "pusher:ping"})
	read(t, answers) // The server read the pong now.
	s.checkIdle(time.Now().Add(2 * pingInterval))
	if m := read(t, quiet); m.Event != "pusher:error" || !strings.Contains(m.Data.(string), "4201") {
		t.Fatal(m)
	}
	if _, _, err := quiet.ReadMessage(); err == nil {
		t.Fatal("the connection without an answer stays open")
	}
	if m := read(t, answers); m.Event != "pusher:ping" {
		t.Fatal(m)
	}
}

func TestSlowClientLosesItsConnectionAndDoesNotStopTheOthers(t *testing.T) {
	s := newServer(testConfig)
	server := httptest.NewServer(s)
	defer server.Close()
	slow, slowID := dial(t, server.URL)
	subscribe(t, s, slow, slowID)
	fast, fastID := dial(t, server.URL)
	subscribe(t, s, fast, fastID)

	// Together 50 MB, more than the queue and the socket buffers of the slow client hold.
	data := strings.Repeat("x", 50_000)
	for range 50 {
		for range 20 {
			s.broadcast("private-team.1", "", message{Event: "Large", Data: data})
		}
		for range 20 {
			if m := read(t, fast); m.Event != "Large" {
				t.Fatal(m)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.connections) != 1 {
		t.Errorf("%d connections are open, want only the fast one", len(s.connections))
	}
}

func TestStopSendsWaitingEventsAndClosesEachConnection(t *testing.T) {
	s := newServer(testConfig)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, listener) }()
	const count = 1200
	sockets := make([]*websocket.Conn, count)
	for i := range sockets {
		var id string
		sockets[i], id = dial(t, "http://"+listener.Addr().String())
		subscribe(t, s, sockets[i], id)
	}
	s.broadcast("private-team.1", "", message{Event: "Last", Data: "{}"})
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, socket := range sockets {
		if m := read(t, socket); m.Event != "Last" {
			t.Fatal(m)
		}
		if _, _, err := socket.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseGoingAway) {
			t.Fatal(err)
		}
	}
	if _, err := http.Get("http://" + listener.Addr().String() + "/up"); err == nil {
		t.Fatal("the server still answers")
	}
}

func TestSignatureCoversTheWholeRequest(t *testing.T) {
	s := newServer(testConfig)
	request := func(method, path, query, signature string) int {
		if signature != "" {
			query += "&auth_signature=" + signature
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, path+"?"+query, nil))
		return w.Code
	}
	query := fmt.Sprintf("auth_key=app-key&auth_timestamp=%d", time.Now().Unix())
	signature := s.sign("GET\n/apps/app-id/channels\n" + query)
	if status := request("GET", "/apps/app-id/channels", query, signature); status != 200 {
		t.Fatalf("a valid signature gives %d", status)
	}
	for name, status := range map[string]int{
		"another path":      request("GET", "/apps/app-id/connections", query, signature),
		"another method":    request("POST", "/apps/app-id/events", query, signature),
		"a new parameter":   request("GET", "/apps/app-id/channels", query+"&info=occupied", signature),
		"a second value":    request("GET", "/apps/app-id/channels", query+"&auth_key=app-key", signature),
		"no signature":      request("GET", "/apps/app-id/channels", query, ""),
		"two signatures":    request("GET", "/apps/app-id/channels", query+"&auth_signature=x", signature),
		"an unsigned stop":  request("POST", "/apps/app-id/users/1/terminate_connections", query, "x"),
		"an unsigned event": request("POST", "/apps/app-id/batch_events", query, "x"),
	} {
		if status != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, status)
		}
	}
}
