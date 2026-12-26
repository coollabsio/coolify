package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"app/internal/access"
	"app/internal/api"
	"app/internal/nophp"

	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

func TestFrontGivesOtherRequestsToPHP(t *testing.T) {
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	a := &api.App{Extended: true, ProjectWrites: true, Writes: true, Effects: &access.Effects{}}
	rt, err := Router(a)
	if err != nil {
		t.Fatal(err)
	}
	a.Effects = nil // No Redis for the maintenance mode.
	reached := ""
	front := a.Front(rt, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

func TestFrontWithoutPHPAnswersEachRequest(t *testing.T) {
	t.Setenv("COOLIFY_GO_ONLY", "true")
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	a := &api.App{Extended: true, ProjectWrites: true, Writes: true, Effects: &access.Effects{}, Rate: 200, Failed: 30}
	rt, err := Router(a)
	if err != nil {
		t.Fatal(err)
	}
	a.Effects = nil
	front := a.Front(rt, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	before := nophp.Count()
	for _, test := range []struct {
		method, path string
		code         int
	}{
		{"GET", "/api/v1/projects/", 204}, {"PUT", "/api/v1/projects/abc", 404}, {"GET", "/api/v1/unknown", 404}, {"GET", "/api", 404},
		{"GET", "/mcp", 404}, {"POST", "/webhooks/unknown", 404}, {"OPTIONS", "/api/v1/projects", 404},
	} {
		w, r := httptest.NewRecorder(), httptest.NewRequest(test.method, test.path, nil)
		front.ServeHTTP(w, r)
		if w.Code != test.code || w.Header().Get("X-Coolify-Runtime") != "" {
			t.Errorf("%s %s: %d, want %d", test.method, test.path, w.Code, test.code)
		}
	}
	if nophp.Count() != before {
		t.Error("a request needed PHP")
	}
}

func TestBrowsersOfOtherSitesCanUseTheAPI(t *testing.T) {
	t.Setenv("COOLIFY_GO_ONLY", "true")
	a := &api.App{Rate: 200}
	rt, err := Router(a)
	if err != nil {
		t.Fatal(err)
	}
	front := a.Front(rt, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	w, r := httptest.NewRecorder(), httptest.NewRequest("OPTIONS", "/api/v1/projects", nil)
	r.Header.Set("Origin", "https://example.com")
	r.Header.Set("Access-Control-Request-Method", "patch")
	r.Header.Set("Access-Control-Request-Headers", "authorization")
	front.ServeHTTP(w, r)
	if w.Code != 204 || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Methods") != "PATCH" ||
		w.Header().Get("Access-Control-Allow-Headers") != "authorization" {
		t.Errorf("preflight: %d %v", w.Code, w.Header())
	}
	w = httptest.NewRecorder()
	front.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/projects", nil))
	if w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Expose-Headers") != "X-Total-Count" {
		t.Errorf("request: %v", w.Header())
	}
}

func TestFrontNeedsRedisForTheMaintenanceMode(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1})
	defer client.Close()
	a := &api.App{Effects: &access.Effects{Redis: client}}
	rt, err := Router((&api.App{}))
	if err != nil {
		t.Fatal(err)
	}
	front := a.Front(rt, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("served without a check") }))
	for only, code := range map[string]int{"false": 501, "true": 503} {
		t.Setenv("COOLIFY_GO_ONLY", only)
		w := httptest.NewRecorder()
		front.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/projects", nil))
		if w.Code != code {
			t.Errorf("COOLIFY_GO_ONLY=%s gives %d", only, w.Code)
		}
	}
}
