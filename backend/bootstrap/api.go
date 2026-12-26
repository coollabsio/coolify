package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"app/internal/access"
	"app/internal/api"
	"app/internal/auditlog"
	"app/internal/handoff"
	"app/internal/ingress"
	"app/internal/schema"

	"github.com/redis/go-redis/v9"
)

// Keep request queries on the read-only pool. Project writes require a separate opt-in.
func EnableEffects(a *api.App, root string) error {
	options, err := redis.ParseURL(os.Getenv("COOLIFY_CACHE_URL"))
	if err != nil {
		return errors.New("COOLIFY_API_EFFECTS requires a valid COOLIFY_CACHE_URL for the Laravel cache database")
	}
	prefix, cache := os.Getenv("REDIS_PREFIX"), os.Getenv("CACHE_PREFIX")
	if prefix == "" || cache == "" {
		return errors.New("set REDIS_PREFIX and CACHE_PREFIX to the PHP cache prefixes")
	}
	if _, err := os.Stat(filepath.Join(root, "storage")); err != nil {
		return errors.New("COOLIFY_ROOT must contain the storage directory of the PHP application")
	}
	file, err := auditlog.FromEnv(root, a.Cloud)
	if err != nil {
		return err
	}
	writer, err := openDB(os.Getenv("DATABASE_URL"), false)
	if err != nil {
		return err
	}
	client := redis.NewClient(options)
	a.Root, a.AuditFile = root, file
	a.Effects = &access.Effects{Writer: writer, Redis: client, Prefix: prefix + cache, LogAudit: a.LogAudit}
	a.Limits.Client = client
	a.Limits.Prefix = a.Effects.Prefix
	return nil
}

// serve listens on loopback until SIGTERM. A handler that needs more time than WriteTimeout calls SlowReply.
func serve(port int, handler http.Handler) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("api: listening on 127.0.0.1:%d", port)
	return ingress.Serve(ctx, &http.Server{
		Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: handler,
		// PHP-FPM allows 99 seconds for a request. Nginx keeps an idle connection for 60 seconds, so Go must not close
		// it first: Nginx cannot send a POST again when that happens.
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 99 * time.Second, IdleTimeout: 2 * time.Minute,
	}, ingress.StopTime)
}

func API(port int) error {
	db, err := openDB(os.Getenv("DATABASE_URL"), true)
	if err != nil {
		return err
	}
	defer db.Close()
	root := os.Getenv("COOLIFY_ROOT")
	if root == "" {
		root = ".."
	}
	a := &api.App{DB: db, Version: os.Getenv("COOLIFY_VERSION"), Rate: 200, Failed: 30}
	if a.Version == "" || a.Version == "0" {
		data, err := os.ReadFile(filepath.Join(root, "release.json"))
		if err != nil {
			return err
		}
		var release struct{ Stable struct{ Coolify string } }
		if json.Unmarshal(data, &release) != nil || release.Stable.Coolify == "" {
			return errors.New("missing stable.coolify in release.json")
		}
		a.Version = release.Stable.Coolify
	}
	for key, value := range map[string]*int{"API_RATE_LIMIT": &a.Rate, "API_FAILED_REQUEST_RATE_LIMIT": &a.Failed} {
		if raw := os.Getenv(key); raw != "" {
			*value, err = strconv.Atoi(raw)
			if err != nil || *value < 0 {
				return fmt.Errorf("invalid %s", key)
			}
		}
	}
	var effects bool
	a.Enabled = true
	for key, value := range map[string]*bool{"COOLIFY_EXTENDED_API": &a.Extended, "COOLIFY_PROJECT_WRITES": &a.ProjectWrites, "COOLIFY_API_WRITES": &a.Writes, "COOLIFY_GO_WEBHOOKS": &a.Webhooks, "COOLIFY_GO_MCP": &a.MCPServer, "COOLIFY_API_EFFECTS": &effects, "MIGRATION_ENABLED": &a.Enabled, "COOLIFY_CLOUD": &a.Cloud} {
		if raw := os.Getenv(key); raw != "" {
			*value, err = strconv.ParseBool(raw)
			if err != nil {
				return fmt.Errorf("invalid %s", key)
			}
		}
	}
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
		if err := EnableEffects(a, root); err != nil {
			return err
		}
		defer a.Effects.Redis.Close()
		defer a.Effects.Writer.Close()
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
	if port == 0 {
		return Compare(a, h, os.Stdin, os.Stdout)
	}
	return serve(port, a.Front(rt, h))
}
