package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"app/internal/access"
	"app/internal/api"
	"app/internal/auditlog"
	"app/internal/config"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/ingress"
	"app/internal/runtimestore"
	"app/internal/schema"

	"go.laravel.com/routing"
)

// Keep request queries on the read-only pool. Project writes require a separate opt-in.
// The caller calls the returned function at the end.
func EnableEffects(a *api.App, root string) (func(), error) {
	s := config.Get()
	if s.RedisPrefix == "" || s.CachePrefix == s.RedisPrefix {
		return nil, errors.New("set REDIS_PREFIX and CACHE_PREFIX to the PHP cache prefixes")
	}
	if _, err := os.Stat(filepath.Join(root, "storage")); err != nil {
		return nil, errors.New("COOLIFY_ROOT must contain the storage directory of the PHP application")
	}
	file, err := auditlog.FromEnv(root, a.Cloud)
	if err != nil {
		return nil, err
	}
	transactions, err := openDB(s.Database.URL, false)
	if err != nil {
		return nil, err
	}
	// A request with an open transaction also sends single queries. With one pool, a few such requests would wait for each other
	// forever, as in web.openPool.
	queries, err := openDB(s.Database.URL, false)
	if err != nil {
		transactions.Close()
		return nil, err
	}
	closeDB := func() { transactions.Close(); queries.Close() }
	client, err := runtimestore.Open(s.CacheURL)
	if err != nil {
		closeDB()
		return nil, fmt.Errorf("COOLIFY_API_EFFECTS requires COOLIFY_CACHE_URL, the Laravel cache database: %w", err)
	}
	a.Root, a.AuditFile = root, file
	a.Effects = &access.Effects{Writer: database.Late(s.Database.URL, transactions, queries), Redis: client, Prefix: s.CachePrefix, LogAudit: a.LogAudit}
	a.Limits.Client = client
	a.Limits.Prefix = a.Effects.Prefix
	return func() { client.Close(); closeDB() }, nil
}

// Serve runs the API alone on a loopback port until ctx ends. A handler that needs more time than WriteTimeout calls SlowReply.
func Serve(ctx context.Context, port int) error {
	return API(func(handler http.Handler) error {
		log.Printf("api: listening on 127.0.0.1:%d", port)
		return ingress.Serve(ctx, &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: handler,
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 99 * time.Second, IdleTimeout: 2 * time.Minute}, ingress.StopTime)
	})
}

// Request answers one request of the comparison with PHP from stdin.
func Request() error {
	return connect(func(a *api.App, _ *routing.Router, h http.Handler) error { return Compare(a, h, os.Stdin, os.Stdout) })
}

// API connects the parts of the API, calls run with its handler, and closes the connections when run ends.
func API(run func(http.Handler) error) error {
	return connect(func(a *api.App, rt *routing.Router, h http.Handler) error { return run(a.Front(rt, h)) })
}

func connect(run func(*api.App, *routing.Router, http.Handler) error) error {
	s := config.Get()
	db, err := openDB(s.Database.URL, true)
	if err != nil {
		return err
	}
	defer db.Close()
	if s.Version == "" {
		return errors.New("missing stable.coolify in release.json")
	}
	a := &api.App{DB: db, Version: s.Version, Rate: s.API.Rate, Failed: s.API.FailedRate, Enabled: s.Migrate, Cloud: s.Cloud,
		Extended: s.API.Extended, ProjectWrites: s.API.ProjectWrites, Writes: s.API.Writes, Webhooks: s.API.Webhooks, MCPServer: s.API.MCP}
	effects := s.API.Effects
	if a.ProjectWrites && !effects {
		return errors.New("COOLIFY_PROJECT_WRITES requires COOLIFY_API_EFFECTS")
	}
	if a.Writes && (!effects || !a.Extended) {
		return errors.New("COOLIFY_API_WRITES requires COOLIFY_API_EFFECTS and COOLIFY_EXTENDED_API")
	}
	if a.Webhooks && !effects {
		return errors.New("COOLIFY_GO_WEBHOOKS requires COOLIFY_API_EFFECTS")
	}
	// The tools call the read and write routes in this process.
	if a.MCPServer && (!a.Writes || !a.ProjectWrites) {
		return errors.New("COOLIFY_GO_MCP requires COOLIFY_API_WRITES and COOLIFY_PROJECT_WRITES")
	}
	if effects {
		closeEffects, err := EnableEffects(a, s.Paths.Root)
		if err != nil {
			return err
		}
		defer closeEffects()
	}
	if effects {
		queue, err := handoff.FromEnv()
		if err != nil {
			return err
		}
		defer queue.Redis.Close()
		a.Queue = queue
	}
	if a.Enabled {
		a.Migrations = schema.Names()
	}
	rt, err := Router(a)
	if err != nil {
		return err
	}
	h, err := Kernel(a, rt)
	if err != nil {
		return err
	}
	return run(a, rt, h)
}
