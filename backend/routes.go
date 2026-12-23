package main

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/other"
	"app/internal/projects"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

type api struct {
	effects        *access.Effects
	root           string
	db             *sql.DB
	version        string
	migrations     []string
	enabled, cloud bool
	rate, failed   int
	limits         limits
}

func (a *api) routes() (http.Handler, error) {
	routes := routing.New()
	routes.Handle("GET /api/health", http.HandlerFunc(a.health))
	routes.Handle("GET /api/v1/health", http.HandlerFunc(a.health))
	routes.Handle("GET /api/v1/version", http.HandlerFunc(a.protected))
	routes.Handle("GET /api/v1/projects", http.HandlerFunc(a.protected))
	routes.Handle("GET /api/v1/projects/{uuid}", http.HandlerFunc(a.protected))
	handler, err := routes.Handler()
	if err != nil {
		return nil, err
	}
	return &web.Kernel{Handler: handler}, nil
}

func (a *api) client(r *http.Request) string {
	var proxies string
	if a.db != nil {
		// Health must still work while the instance settings table is being migrated.
		_ = a.db.QueryRowContext(r.Context(), "SELECT COALESCE(trusted_proxies,'') FROM instance_settings WHERE id=0").Scan(&proxies)
	}
	return "ip:" + access.ClientIP(r, proxies, a.cloud).String()
}

func (a *api) health(w http.ResponseWriter, r *http.Request) {
	limit := a.rate
	if r.URL.Path == "/api/health" {
		limit = 1000
	}
	if a.limits.allow(r.Context(), w, a.client(r), limit, time.Now().Unix()) {
		other.Health(w, r, a.db, a.enabled, a.migrations)
	}
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func (a *api) protected(w http.ResponseWriter, r *http.Request) {
	now := time.Now().Unix()
	key := ""
	header := r.Header.Get("Authorization")
	if scheme, token, ok := strings.Cut(header, " "); ok && strings.EqualFold(scheme, "Bearer") && token != "" {
		key = fmt.Sprintf("token:%x", sha256.Sum256([]byte(token)))
	} else {
		key = a.client(r)
	}
	if a.failed > 0 && a.limits.checkBlock(r.Context(), w, key, now) {
		return
	}
	response := &statusWriter{w, http.StatusOK}
	defer func() {
		if a.limits.record(r.Context(), key, response.code, a.failed, now) && a.effects != nil {
			a.notifyFailure(r, response.code)
		}
	}()
	p, ok := access.Authenticate(response, r, a.db, a.cloud, func(userID int64) bool {
		client := "user:" + strconv.FormatInt(userID, 10)
		if userID == 0 {
			client = a.client(r)
		}
		return a.limits.allow(r.Context(), response, client, a.rate, now)
	}, a.effects)
	if !ok {
		return
	}
	if r.URL.Path == "/api/v1/version" {
		other.Version(response, a.version)
		return
	}
	projects.Serve(response, r, a.db, p, r.PathValue("uuid"))
}
