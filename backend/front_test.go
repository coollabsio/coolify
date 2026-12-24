package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"app/internal/access"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

func TestFrontGivesOtherRequestsToPHP(t *testing.T) {
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	a := &api{extended: true, writes: true, apiWrites: true, effects: &access.Effects{}}
	rt, err := a.router()
	if err != nil {
		t.Fatal(err)
	}
	a.effects = nil // No Redis for the maintenance mode.
	reached := ""
	front := a.front(rt, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = r.RemoteAddr
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, test := range []struct {
		method, path string
		code         int
	}{
		{"GET", "/api/health", 204}, {"HEAD", "/api/v1/projects", 204}, {"GET", "/api/v1/projects/abc", 204}, {"PATCH", "/api/v1/projects/abc", 204},
		{"POST", "/api/v1/projects/", 501}, {"PUT", "/api/v1/projects/abc", 501}, {"GET", "/api/v1/unknown", 501}, {"GET", "/mcp", 501},
		{"POST", "/webhooks/source/github/events", 501}, {"OPTIONS", "/api/v1/projects", 501},
	} {
		w, r := httptest.NewRecorder(), httptest.NewRequest(test.method, test.path, nil)
		r.Header.Set("X-Coolify-Peer", "203.0.113.9")
		reached = ""
		front.ServeHTTP(w, r)
		if w.Code != test.code || (w.Header().Get("X-Coolify-Runtime") == "unported") != (test.code == 501) || (reached == "203.0.113.9:0") != (test.code == 204) {
			t.Errorf("%s %s: %d from %q", test.method, test.path, w.Code, reached)
		}
	}
}

func TestFrontGivesMaintenanceModeToPHP(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer client.Close()
	a := &api{effects: &access.Effects{Redis: client}}
	if !a.down(t.Context()) {
		t.Error("PHP must decide when Redis does not answer")
	}
}
