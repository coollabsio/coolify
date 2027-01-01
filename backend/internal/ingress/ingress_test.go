package ingress

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPeerIsTheClientOfNginx(t *testing.T) {
	for _, test := range []struct{ header, want string }{
		{"203.0.113.9", "203.0.113.9:0"}, {"::ffff:203.0.113.9", "203.0.113.9:0"}, {"2001:db8::1", "[2001:db8::1]:0"},
		{"", "127.0.0.1:9"}, {"203.0.113.9, 10.0.0.1", "127.0.0.1:9"}, {"unix:", "127.0.0.1:9"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "127.0.0.1:9"
		r.Header.Set("X-Coolify-Peer", test.header)
		Peer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if r.RemoteAddr != test.want || r.Header.Get("X-Coolify-Peer") != "" {
				t.Errorf("peer %q gives %q", test.header, r.RemoteAddr)
			}
		})).ServeHTTP(httptest.NewRecorder(), r)
	}
}

func TestServeFinishesTheRunningRequest(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	ctx, stop := context.WithCancel(t.Context())
	started := make(chan struct{})
	server := &http.Server{Addr: address, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		stop()
		time.Sleep(200 * time.Millisecond)
		io.WriteString(w, "done")
	})}
	ended := make(chan error, 1)
	go func() { ended <- Serve(ctx, server, 5*time.Second) }()
	var response *http.Response
	for range 50 {
		if response, err = http.Get("http://" + address); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if body, err := io.ReadAll(response.Body); err != nil || string(body) != "done" {
		t.Fatalf("%q %v", body, err)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	if _, err := http.Get("http://" + address); err == nil {
		t.Error("the server still accepts requests")
	}
}
