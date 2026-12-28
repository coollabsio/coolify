// Package web connects the parts of the web program and starts it.
package web

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"app/internal/config"
	"app/internal/inertia"
	"app/internal/ingress"
	"app/internal/latetx"
	"app/internal/webauth"
	"app/internal/webshell"
	routes "app/routes/web"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

//go:embed generated.json
var generated []byte

// routes.json has the routes that only Go has, in the format of generated.json. Edit it by hand.
//
//go:embed routes.json
var own []byte

// Run serves the pages alone on COOLIFY_GO_WEB_LISTEN until ctx ends.
func Run(ctx context.Context) error {
	address := config.Get().WebListen
	if address == "" {
		return errors.New("COOLIFY_GO_WEB_LISTEN is required, for example 127.0.0.1:8100")
	}
	host, _, err := net.SplitHostPort(address)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return errors.New("COOLIFY_GO_WEB_LISTEN must be a loopback address with a port")
	}
	return Pages(func(handler http.Handler) error {
		log.Printf("web: listening on %s", address)
		return ingress.Serve(ctx, &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
			WriteTimeout: 60 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}, ingress.StopTime)
	})
}

// Pages connects the parts of the web pages, calls run with their handler, and closes the connections when run ends.
func Pages(run func(http.Handler) error) error {
	s := config.Get()
	auth, err := webauth.LoadConfig()
	if err != nil {
		return err
	}
	dsn, cache := s.Database.URL, s.CacheURL
	if dsn == "" || cache == "" {
		return errors.New("DATABASE_URL and COOLIFY_CACHE_URL are required")
	}
	db, err := openPool(dsn, 8)
	if err != nil {
		return err
	}
	defer db.Close()
	transactions, err := openPool(dsn, 12)
	if err != nil {
		return err
	}
	defer transactions.Close()
	options, err := redis.ParseURL(cache)
	if err != nil {
		return errors.New("COOLIFY_CACHE_URL is not valid")
	}
	client := redis.NewClient(options)
	defer client.Close()
	handler, err := New(auth, db, client, webshell.Files{Root: s.Paths.Root, Storage: s.Paths.WebStorage, Public: s.Paths.Public})
	if err != nil {
		return err
	}
	queue, err := enableWrites(handler, db, latetx.Open(transactions, db), client)
	if err != nil {
		return err
	}
	defer queue.Redis.Close()
	return run(ingress.Peer(webshell.WithSprite(handler)))
}

// openPool opens a part of the connections to the database. Transactions and single queries have their own part, because a request
// with an open transaction also sends single queries. With one part, a few such requests would wait for each other forever.
func openPool(dsn string, connections int) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("DATABASE_URL is not valid")
	}
	// A page answers in 60 seconds at most. Without a limit, a few queries that wait for a lock would keep all connections.
	cfg.RuntimeParams["statement_timeout"] = "30000"
	cfg.ConnectTimeout = 3 * time.Second
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(connections)
	db.SetMaxIdleConns(connections) // With the default of two, parallel requests open a new one for almost each query.
	db.SetConnMaxIdleTime(time.Minute)
	return db, nil
}

func New(config webauth.Config, db *sql.DB, client *redis.Client, dirs webshell.Files) (*webauth.App, error) {
	table, err := webauth.ParseTable(generated, own)
	if err != nil {
		return nil, err
	}
	app, err := webauth.New(config, db, client, table)
	if err != nil {
		return nil, err
	}
	hot := ""
	if app.Env == "local" {
		hot = filepath.Join(dirs.Public, "hot")
	}
	manifest, err := os.ReadFile(filepath.Join(dirs.Public, "build", "manifest.json"))
	if err != nil && hot == "" {
		return nil, errors.New("the frontend is not built: public/build/manifest.json is missing")
	}
	if err == nil {
		if app.AssetVersion, err = inertia.Version(manifest); err != nil {
			return nil, err
		}
	}
	document, err := webshell.NewDocument(manifest, hot)
	if err != nil {
		return nil, err
	}
	app.Root = document.Render
	app.Shared = webshell.Shell{Files: dirs}.Props
	webshell.Directories = dirs
	routes.Register(app)
	return app, nil
}
