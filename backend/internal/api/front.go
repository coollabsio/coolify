package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"time"

	"app/internal/downtime"
	"app/internal/ingress"
	"app/internal/nophp"

	"go.laravel.com/routing"
)

// Front is what Nginx reaches. Without PHP it answers all requests itself. Next to PHP, as in the comparisons, it gives back
// each request for a route that is not registered.
func (a *App) Front(rt *routing.Router, next http.Handler) http.Handler {
	known := http.NewServeMux()
	seen := map[string]bool{}
	for _, route := range rt.Routes() {
		for _, method := range route.Methods {
			// A GET pattern also matches HEAD.
			if pattern := method + " " + route.URI; method != http.MethodHead && !seen[pattern] {
				seen[pattern] = true
				known.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) {})
			}
		}
	}
	return ingress.Peer(ingress.CORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if nophp.On() {
			r = withoutTrailingSlash(r)
		}
		_, pattern := known.Handler(r)
		if pattern == "" && !nophp.On() {
			ingress.Unported(w)
			return
		}
		if !downtime.Open(r.URL.Path) {
			mode, err := a.down(r.Context())
			switch {
			case err != nil && nophp.On():
				redisUnavailable(w)
				return
			case err != nil:
				ingress.Unported(w)
				return
			case mode != nil && !mode.Bypassed(r, time.Now()):
				closed(w, r, mode)
				return
			}
		}
		if pattern == "" {
			a.notFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})))
}

// withoutTrailingSlash finds the route of "/api/v1/projects/" too, as Laravel does.
func withoutTrailingSlash(r *http.Request) *http.Request {
	path := strings.TrimRight(r.URL.Path, "/")
	if path == "" || path == r.URL.Path {
		return r
	}
	r = r.Clone(r.Context())
	r.URL.Path, r.URL.RawPath = path, strings.TrimRight(r.URL.RawPath, "/")
	return r
}

// down returns nil when the instance is up.
func (a *App) down(ctx context.Context) (*downtime.Mode, error) {
	if a.Effects == nil {
		return nil, nil
	}
	return downtime.Read(ctx, a.Effects.Redis, a.Effects.Prefix)
}

// closed answers a request during the maintenance mode. An API client always gets JSON.
func closed(w http.ResponseWriter, r *http.Request, mode *downtime.Mode) {
	maps.Copy(w.Header(), mode.Header())
	if target := mode.Target(r); target != "" {
		w.Header().Set("Location", "/"+strings.TrimPrefix(target, "/"))
		w.WriteHeader(http.StatusFound)
		return
	}
	message(w, mode.Status, map[string]string{"message": "Service Unavailable"})
}

// notFound is the last route of routes/api.php. It counts for the limits, so nobody can search for paths without one.
func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	a.countFailures(w, r, func(w *statusWriter, now int64) {
		if a.Limits.allow(r.Context(), w, a.client(r), a.Rate, now) {
			message(w, http.StatusNotFound, map[string]string{"message": "Not found.", "docs": "https://coolify.io/docs"})
		}
	})
}

func message(w http.ResponseWriter, status int, body map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(body)
}
