package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// The API waits up to a minute for the address of a new cloud server.
func TestRouteCanReplyAfterTheWriteTimeout(t *testing.T) {
	routes := routing.New()
	routes.Handle("GET /slow", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := &statusWriter{ResponseWriter: w}
		if err := http.NewResponseController(response).SetWriteDeadline(time.Now().Add(time.Minute)); err != nil {
			t.Error(err)
		}
		time.Sleep(300 * time.Millisecond)
		io.WriteString(response, "created")
	}))
	handler, err := routes.Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(&web.Kernel{Handler: handler})
	server.Config.WriteTimeout = 100 * time.Millisecond
	server.Start()
	defer server.Close()
	response, err := http.Get(server.URL + "/slow")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if body, err := io.ReadAll(response.Body); err != nil || string(body) != "created" {
		t.Fatalf("body %q, error %v", body, err)
	}
}
