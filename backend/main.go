// Development-only API pilot. No production ingress or database migrations.
package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"app/internal/handoff"
	"app/internal/other"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

func main() {
	request := flag.Bool("request", false, "serve one JSON request from stdin for the PHP comparison suite")
	port := flag.Int("port", 0, "serve the development API on this loopback port")
	flag.Parse()
	if *request == (*port != 0) || *port < 0 || *port > 65535 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*port); err != nil {
		log.Fatal(err)
	}
}

func openDB(url string, readOnly bool) (*sql.DB, error) {
	if url == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL DATABASE_URL")
	}
	if readOnly {
		cfg.RuntimeParams["default_transaction_read_only"] = "on"
	}
	cfg.RuntimeParams["statement_timeout"] = "5000"
	cfg.ConnectTimeout = 3 * time.Second
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(8)
	// The default of two idle connections opens a new one for almost each query of parallel requests.
	db.SetMaxIdleConns(8)
	db.SetConnMaxIdleTime(time.Minute)
	return db, nil
}

func run(port int) error {
	db, err := openDB(os.Getenv("DATABASE_URL"), true)
	if err != nil {
		return err
	}
	defer db.Close()
	root := os.Getenv("COOLIFY_ROOT")
	if root == "" {
		root = ".."
	}
	a := &api{db: db, version: os.Getenv("COOLIFY_VERSION"), rate: 200, failed: 30}
	if a.version == "" || a.version == "0" {
		data, err := os.ReadFile(filepath.Join(root, "release.json"))
		if err != nil {
			return err
		}
		var release struct{ Stable struct{ Coolify string } }
		if json.Unmarshal(data, &release) != nil || release.Stable.Coolify == "" {
			return errors.New("missing stable.coolify in release.json")
		}
		a.version = release.Stable.Coolify
	}
	for key, value := range map[string]*int{"API_RATE_LIMIT": &a.rate, "API_FAILED_REQUEST_RATE_LIMIT": &a.failed} {
		if raw := os.Getenv(key); raw != "" {
			*value, err = strconv.Atoi(raw)
			if err != nil || *value < 0 {
				return fmt.Errorf("invalid %s", key)
			}
		}
	}
	var effects bool
	a.enabled = true
	for key, value := range map[string]*bool{"COOLIFY_EXTENDED_API": &a.extended, "COOLIFY_PROJECT_WRITES": &a.writes, "COOLIFY_API_WRITES": &a.apiWrites, "COOLIFY_GO_WEBHOOKS": &a.webhooks, "COOLIFY_GO_MCP": &a.mcpServer, "COOLIFY_API_EFFECTS": &effects, "MIGRATION_ENABLED": &a.enabled, "COOLIFY_CLOUD": &a.cloud} {
		if raw := os.Getenv(key); raw != "" {
			*value, err = strconv.ParseBool(raw)
			if err != nil {
				return fmt.Errorf("invalid %s", key)
			}
		}
	}
	if a.writes && !effects {
		return errors.New("COOLIFY_PROJECT_WRITES requires COOLIFY_API_EFFECTS")
	}
	if a.apiWrites && (!effects || !a.extended) {
		return errors.New("COOLIFY_API_WRITES requires COOLIFY_API_EFFECTS and COOLIFY_EXTENDED_API")
	}
	if a.webhooks && !effects {
		return errors.New("COOLIFY_GO_WEBHOOKS requires COOLIFY_API_EFFECTS")
	}
	// The tools call the read and write routes in this process.
	if a.mcpServer && (!a.apiWrites || !a.writes) {
		return errors.New("COOLIFY_GO_MCP requires COOLIFY_API_WRITES and COOLIFY_PROJECT_WRITES")
	}
	if effects {
		if err := a.enableEffects(root); err != nil {
			return err
		}
		defer a.effects.Redis.Close()
		defer a.effects.Writer.Close()
	}
	if effects {
		queue, err := handoff.FromEnv()
		if err != nil {
			return err
		}
		defer queue.Redis.Close()
		a.queue = queue
	}
	if a.enabled {
		a.migrations, err = other.MigrationNames(root)
		if err != nil {
			return err
		}
	}
	rt, err := a.router()
	if err != nil {
		return err
	}
	h, err := a.kernel(rt)
	if err != nil {
		return err
	}
	if port == 0 {
		return a.compare(h, os.Stdin, os.Stdout)
	}
	return serve(port, a.front(rt, h))
}

// Keep test credentials out of process arguments and avoid starting a second server.
func (a *api) compare(h http.Handler, in io.Reader, out io.Writer) error {
	var q struct {
		Method, Path string
		Headers      map[string]string
		Body         json.RawMessage
		// Raw is a body that need not be JSON.
		Raw string
		// Bytes is a body that is not UTF-8, in base64.
		Bytes []byte
		// Now freezes the clock of the write routes and audit events, so stored times are equal in PHP and Go.
		Now *time.Time
	}
	if err := json.NewDecoder(in).Decode(&q); err != nil {
		return errors.New("invalid comparison input")
	}
	if q.Now != nil && a.write != nil {
		a.write.Clock = func() time.Time { return *q.Now }
		a.effects.Clock = a.write.Clock
		if a.write.Remote != nil {
			a.write.Remote.Now = a.write.Clock
		}
		a.write.Debug = true
		// The harness reads the audit table, not the log file.
		a.effects.LogAudit = nil
	}
	if q.Raw != "" {
		q.Body = []byte(q.Raw)
	}
	if len(q.Bytes) > 0 {
		q.Body = q.Bytes
	}
	r, err := http.NewRequest(q.Method, q.Path, bytes.NewReader(q.Body))
	if err != nil || r.URL.IsAbs() || r.URL.Host != "" {
		return errors.New("expected a local request path")
	}
	r.RemoteAddr = "127.0.0.1:12345"
	for k, v := range q.Headers {
		r.Header.Set(k, v)
	}
	if len(q.Body) > 0 && r.Header.Get("Content-Type") == "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	headers := map[string]string{}
	for k := range w.Header() {
		headers[k] = w.Header().Get(k)
	}
	return json.NewEncoder(out).Encode(map[string]any{"status": w.Code, "headers": headers, "body": w.Body.String()})
}
