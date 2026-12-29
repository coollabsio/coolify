package terminalserver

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
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// useFakeSSH makes testdata/bin/ssh the ssh of the server. It runs the remote command on this computer and writes its
// arguments to the directory that this function returns.
func useFakeSSH(t *testing.T) string {
	t.Helper()
	directory, err := filepath.Abs("testdata/bin")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("PATH", directory+":"+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("TUNNEL_SERVICE_TOKEN_ID", "tunnel-id")
	t.Setenv("TUNNEL_SERVICE_TOKEN_SECRET", "")
	t.Setenv("SECRET_OF_COOLIFY", "x")
	return home
}

// The reference has the output of the Node server with the same driver, in the image of Coolify.
func TestPageAndCoolifyGetTheMessagesOfTheNodeServer(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("needs Node")
	}
	home := useFakeSSH(t)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	server := httptest.NewServer(New(fmt.Sprintf("http://127.0.0.1:%d", port), nil))
	defer server.Close()
	command := exec.CommandContext(t.Context(), "node", "testdata/session.mjs", server.URL, strconv.Itoa(port), home)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	reference, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]any
	if json.Unmarshal(output, &got) != nil || json.Unmarshal(reference, &want) != nil {
		t.Fatal("the results are no JSON")
	}
	for name := range want {
		if !reflect.DeepEqual(got[name], want[name]) {
			t.Errorf("%s\n got %v\nwant %v", name, got[name], want[name])
		}
	}
}

// coolify answers like the web server. A token is the remote command itself.
type coolify struct {
	*httptest.Server
	mu      sync.Mutex
	remote  string
	shown   bool // The page got the first output. Before that, Coolify allows the session.
	checks  func() (status int, body string)
	reasons chan string
}

func newCoolify(t *testing.T) *coolify {
	c := &coolify{reasons: make(chan string, 100), checks: func() (int, string) { return 200, `{"active":true}` }}
	c.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		status, body := 200, "{}"
		switch r.URL.Path {
		case "/terminal/auth/ips":
			body = `{"ipAddresses":["10.0.0.5"]}`
		case "/terminal/session":
			command := "ssh -i /var/www/html/storage/app/ssh/keys/ssh_key@a -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o PasswordAuthentication=no -o ConnectTimeout=10 -o ServerAliveInterval=20 " +
				"-F /dev/null -o IdentitiesOnly=yes -o ClearAllForwardings=yes -o ForwardAgent=no -o RequestTTY=no -o LogLevel=ERROR -p '22' -- 'root'@'10.0.0.5' 'bash -se' << \\S3cret\n" + c.remote + "\nS3cret"
			answer, _ := json.Marshal(map[string]string{"command": command, "session_id": "id"})
			body = string(answer)
		case "/terminal/session/check":
			body = `{"active":true}`
			if c.shown {
				status, body = c.checks()
			}
		case "/terminal/session/end":
			var end struct{ Reason string }
			json.NewDecoder(r.Body).Decode(&end)
			c.reasons <- end.Reason
			status, body = 204, ""
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(c.Close)
	return c
}

func (c *coolify) reason(t *testing.T) string {
	t.Helper()
	select {
	case reason := <-c.reasons:
		return reason
	case <-time.After(15 * time.Second):
		t.Fatal("Coolify got no end of the session")
		return ""
	}
}

func dial(t testing.TB, address string) *websocket.Conn {
	t.Helper()
	socket, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(address, "http")+path, http.Header{"Cookie": {"XSRF-TOKEN=x"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { socket.Close() })
	socket.SetReadDeadline(time.Now().Add(15 * time.Second))
	return socket
}

func say(t testing.TB, socket *websocket.Conn, name string, value any) {
	t.Helper()
	if err := socket.WriteJSON(map[string]any{name: value}); err != nil {
		t.Fatal(err)
	}
}

// texts reads until the wanted text frame and returns all text frames.
func texts(t testing.TB, socket *websocket.Conn, last string) (all []string) {
	t.Helper()
	for {
		kind, data, err := socket.ReadMessage()
		if err != nil {
			t.Fatalf("no %q after %q: %v", last, all, err)
		}
		if kind == websocket.TextMessage {
			if all = append(all, string(data)); string(data) == last {
				return all
			}
		}
	}
}

func output(t testing.TB, socket *websocket.Conn, wanted string) {
	t.Helper()
	var all []byte
	for !bytes.Contains(all, []byte(wanted)) {
		_, data, err := socket.ReadMessage()
		if err != nil {
			t.Fatalf("no output %q: %v", wanted, err)
		}
		all = append(all, data...)
	}
}

// open starts a remote command that prints READY.
func open(t *testing.T, c *coolify, address, remote string) *websocket.Conn {
	t.Helper()
	c.mu.Lock()
	c.remote = remote
	c.mu.Unlock()
	socket := dial(t, address)
	say(t, socket, "terminalToken", strings.Repeat("a", 64))
	texts(t, socket, "pty-ready")
	output(t, socket, "READY")
	c.mu.Lock()
	c.shown = true
	c.mu.Unlock()
	return socket
}

func processOf(t *testing.T, home string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "ssh.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// gone waits until no process of the session is left.
func gone(t *testing.T, group int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if syscall.Kill(-group, 0) != nil {
			return
		}
	}
	t.Fatal("processes of the session are left")
}

const cat = "echo READY; exec cat"

func TestCoolifyAndTheTimeLimitsEndASession(t *testing.T) {
	home := useFakeSSH(t)
	var revokeAfter int
	for name, test := range map[string]struct {
		change func(*Server)
		checks func(count int) (int, string)
		notice string
		reason string
	}{
		"401": {nil, func(int) (int, string) { return 401, "" }, "access to this terminal was revoked.", "revoked"},
		"403": {nil, func(int) (int, string) { return 403, "" }, "access to this terminal was revoked.", "revoked"},
		"404": {nil, func(int) (int, string) { return 404, "" }, "access to this terminal was revoked.", "revoked"},
		"419": {nil, func(int) (int, string) { return 419, "" }, "access to this terminal was revoked.", "revoked"},
		"three failed checks": {nil, func(count int) (int, string) {
			// Two failures, a good answer, and then only failures: the count starts again.
			if count == 3 {
				return 200, `{"active":true}`
			}
			revokeAfter = count
			return []int{302, 500, 200}[count%3], "<html>"
		}, "Coolify could not verify access to this terminal.", "revoked"},
		"maximum duration": {func(s *Server) { s.maxDuration = 2 * time.Second }, nil, "it reached the maximum duration of", "max_duration"},
		"idle":             {func(s *Server) { s.idleTimeout = 2 * time.Second }, nil, "no input or output for", "idle"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCoolify(t)
			if test.checks != nil {
				count := 0
				c.checks = func() (int, string) { count++; return test.checks(count) }
			}
			s := New(c.URL, nil)
			s.checkInterval = 20 * time.Millisecond
			if test.change != nil {
				test.change(s)
			}
			server := httptest.NewServer(s)
			defer server.Close()
			socket := open(t, c, server.URL, cat)
			all := texts(t, socket, "pty-exited")
			if len(all) != 2 || !strings.HasPrefix(all[0], "Terminal session ended: "+test.notice) {
				t.Errorf("the page got %q", all)
			}
			if reason := c.reason(t); reason != test.reason {
				t.Errorf("reason %q, want %q", reason, test.reason)
			}
			gone(t, processOf(t, home))
			say(t, socket, "checkActive", true)
			texts(t, socket, "false")
		})
	}
	if revokeAfter != 6 {
		t.Errorf("the session ended after check %d, want 6", revokeAfter)
	}
}

// The page can ask for the state as soon as it gets "pty-exited".
func TestProcessIsNotActiveWhenThePageLearnsItsEnd(t *testing.T) {
	useFakeSSH(t)
	started, active := make(chan *process, 1), make(chan bool, 1)
	p, err := startSSH([]string{"true"}, func([]byte) {}, func(string) { active <- (<-started).active() })
	if err != nil {
		t.Fatal(err)
	}
	started <- p
	if <-active {
		t.Error("the process is active after its end")
	}
}

func TestOutputAndInputKeepASessionActive(t *testing.T) {
	useFakeSSH(t)
	c := newCoolify(t)
	s := New(c.URL, nil)
	s.checkInterval, s.idleTimeout = 10*time.Millisecond, 400*time.Millisecond
	server := httptest.NewServer(s)
	defer server.Close()
	start := time.Now()
	open(t, c, server.URL, "echo READY; for i in 1 2 3 4 5 6 7 8; do sleep 0.1; echo x; done; exec cat")
	if reason := c.reason(t); reason != "idle" || time.Since(start) < 1100*time.Millisecond {
		t.Errorf("reason %q after %v", reason, time.Since(start))
	}
}

func TestProgramThatIgnoresTheEndIsKilledWithItsChildren(t *testing.T) {
	home := useFakeSSH(t)
	c := newCoolify(t)
	server := httptest.NewServer(New(c.URL, nil))
	defer server.Close()
	const stubborn = `trap "" INT TERM HUP; sleep 1000 & echo READY; while :; do sleep 1000; done`
	socket := open(t, c, server.URL, stubborn)
	first := processOf(t, home)
	say(t, socket, "terminalToken", strings.Repeat("b", 64)) // The Node server gives up here with "unprocessable".
	texts(t, socket, "pty-exited")
	texts(t, socket, "pty-ready")
	output(t, socket, "READY")
	gone(t, first)
	socket.NetConn().Close()
	gone(t, processOf(t, home))
	if reasons := []string{c.reason(t), c.reason(t)}; !reflect.DeepEqual(reasons, []string{"replaced", "disconnected"}) {
		t.Error(reasons)
	}
}

func TestInputForAProgramThatDoesNotReadDoesNotBlockTheConnection(t *testing.T) {
	home := useFakeSSH(t)
	c := newCoolify(t)
	server := httptest.NewServer(New(c.URL, nil))
	defer server.Close()
	socket := open(t, c, server.URL, "stty raw -echo; echo READY; exec sleep 1000")
	paste := strings.Repeat("x", 1_000_000)
	for range 5 {
		say(t, socket, "message", paste)
	}
	say(t, socket, "ping", true)
	texts(t, socket, "pong")
	for range 5 {
		say(t, socket, "message", paste)
	}
	if all := texts(t, socket, "pty-exited"); len(all) != 2 || all[0] != "Terminal session ended: the program did not read its input." {
		t.Errorf("the page got %q", all)
	}
	gone(t, processOf(t, home))
}

func TestPageThatDoesNotReadStopsTheProgramAndNotTheServer(t *testing.T) {
	home := useFakeSSH(t)
	c := newCoolify(t)
	s := New(c.URL, nil)
	s.heartbeat = 300 * time.Millisecond
	server := httptest.NewServer(s)
	defer server.Close()
	slow := open(t, c, server.URL, "echo READY; exec yes")
	pid := processOf(t, home)
	other := open(t, c, server.URL, cat)
	for range 3 {
		say(t, other, "message", "hello\n")
		output(t, other, "hello")
	}
	// The page answers no ping, so its shell ends.
	gone(t, pid)
	if reason := c.reason(t); reason != "disconnected" {
		t.Error(reason)
	}
	slow.Close()
}

func TestStopEndsEachShell(t *testing.T) {
	home := useFakeSSH(t)
	c := newCoolify(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- New(c.URL, nil).Serve(ctx, listener) }()
	address := "http://" + listener.Addr().String()
	idle := dial(t, address)
	say(t, idle, "ping", true)
	texts(t, idle, "pong")
	socket := open(t, c, address, cat)
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	gone(t, processOf(t, home))
	if reason := c.reason(t); reason != "disconnected" {
		t.Error(reason)
	}
	for _, socket := range []*websocket.Conn{idle, socket} {
		for err = nil; err == nil; {
			_, _, err = socket.ReadMessage()
		}
		if !websocket.IsCloseError(err, websocket.CloseGoingAway) {
			t.Error(err) // The page connects again after this code.
		}
	}
}

func TestManyIdleConnections(t *testing.T) {
	c := newCoolify(t)
	server := httptest.NewServer(New(c.URL, nil))
	defer server.Close()
	sockets := make([]*websocket.Conn, 1200)
	for i := range sockets {
		sockets[i] = dial(t, server.URL)
	}
	for _, socket := range sockets {
		say(t, socket, "ping", true)
	}
	for _, socket := range sockets {
		texts(t, socket, "pong")
	}
}
