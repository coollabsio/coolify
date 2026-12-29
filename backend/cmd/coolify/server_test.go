package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServerGivesRequestsToTheAPIOrThePages(t *testing.T) {
	answer := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, name) })
	}
	for _, test := range []struct{ method, path, want string }{
		{"GET", "/api/v1/projects", "api"}, {"OPTIONS", "/api/v1/projects", "api"}, {"GET", "/api/health", "api"}, {"GET", "/api", "pages"}, {"GET", "/apis/x", "pages"},
		{"POST", "/mcp", "api"}, {"GET", "/mcp", "api"}, {"GET", "/mcp/x", "pages"},
		{"POST", "/webhooks/source/github/events", "api"}, {"GET", "/webhooks/source/github/redirect", "pages"},
		{"GET", "/", "pages"}, {"POST", "/login", "pages"},
	} {
		w := httptest.NewRecorder()
		split(answer("api"), answer("pages")).ServeHTTP(w, httptest.NewRequest(test.method, test.path, nil))
		if w.Body.String() != test.want {
			t.Errorf("%s %s reaches %q, want %q", test.method, test.path, w.Body, test.want)
		}
		w = httptest.NewRecorder()
		split(answer("api"), http.HandlerFunc(headless)).ServeHTTP(w, httptest.NewRequest(test.method, test.path, nil))
		if page := test.want == "pages"; (w.Code == 404) != page || strings.Contains(w.Body.String(), "/api/v1") != page {
			t.Errorf("headless %s %s gives %d %q", test.method, test.path, w.Code, w.Body)
		}
	}
}
