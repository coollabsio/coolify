package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"app/internal/access"
	"github.com/redis/go-redis/v9"
)

// Keep request queries on the read-only pool. Project writes require a separate opt-in.
func (a *api) enableEffects(root string) error {
	options, err := redis.ParseURL(os.Getenv("COOLIFY_CACHE_URL"))
	if err != nil {
		return errors.New("COOLIFY_API_EFFECTS requires a valid COOLIFY_CACHE_URL for the Laravel cache database")
	}
	prefix, cache := os.Getenv("REDIS_PREFIX"), os.Getenv("CACHE_PREFIX")
	if prefix == "" || cache == "" {
		return errors.New("set REDIS_PREFIX and CACHE_PREFIX to the PHP cache prefixes")
	}
	if _, err := os.Stat(filepath.Join(root, "artisan")); err != nil {
		return errors.New("COOLIFY_ROOT must contain the PHP application")
	}
	if _, err := exec.LookPath("php"); err != nil {
		return errors.New("the notification bridge requires PHP CLI")
	}
	writer, err := openDB(os.Getenv("DATABASE_URL"), false)
	if err != nil {
		return err
	}
	client := redis.NewClient(options)
	a.root = root
	a.effects = &access.Effects{Writer: writer, Redis: client, Prefix: prefix + cache, LogAudit: a.logAudit}
	a.limits.client = client
	a.limits.prefix = a.effects.Prefix
	return nil
}

// Bound concurrent PHP processes even when many tokens fail at once.
var phpSlots = make(chan struct{}, 2)

// PHP owns delivery, membership lookup and the daily notification key.
// Only a newly blocked token reaches this command. Never log the input.
func (a *api) notifyFailure(r *http.Request, status int) {
	digest, id, ok := access.Bearer(r.Header.Get("Authorization"))
	if !ok {
		return
	}
	a.php(r, "api:notify-token-failure", map[string]any{"digest": digest, "token_id": id, "status": status})
}

// Use the existing PHP redaction and rotation rules for the optional audit file.
func (a *api) logAudit(r *http.Request, id int64) {
	a.php(r, "api:log-auth-failure", map[string]any{"audit_id": id})
}

func (a *api) encodeProjectChanges(r *http.Request, report map[string]any) ([]byte, error) {
	return a.php(r, "api:encode-project-changes", report)
}

func (a *api) php(r *http.Request, command string, report map[string]any) ([]byte, error) {
	report["method"] = r.Method
	report["path"] = r.URL.Path
	data, err := json.Marshal(report)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	select {
	case phpSlots <- struct{}{}:
		defer func() { <-phpSlots }()
	case <-ctx.Done():
		log.Printf("PHP command %s timed out waiting for a slot", command)
		return nil, ctx.Err()
	}
	cmd := exec.CommandContext(ctx, "php", "artisan", command, "--no-interaction")
	cmd.Dir = a.root
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	if err != nil {
		log.Printf("PHP command %s failed", command)
	}
	return out, err
}
