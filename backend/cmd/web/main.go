// web serves signed-in pages of the Svelte interface from Go. It is off by default: nothing starts it, it listens on
// loopback only, and it answers "501" with X-Coolify-Runtime: unported for everything that PHP must serve.
package main

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"app/internal/inertia"
	"app/internal/ingress"
	"app/internal/latetx"
	"app/internal/webauth"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

//go:embed generated.json
var generated []byte

// pages collects the register functions of the page_<area>.go files.
var pages []func(*webauth.App)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	address := webauth.Setting("COOLIFY_GO_WEB_LISTEN", "")
	if address == "" {
		return errors.New("COOLIFY_GO_WEB_LISTEN is required, for example 127.0.0.1:8100")
	}
	host, _, err := net.SplitHostPort(address)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return errors.New("COOLIFY_GO_WEB_LISTEN must be a loopback address with a port")
	}
	root := webauth.Setting("COOLIFY_ROOT", "..")
	if os.Getenv("COOLIFY_VERSION") == "" {
		var release struct{ Stable struct{ Coolify string } }
		raw, err := os.ReadFile(filepath.Join(root, "release.json"))
		if err != nil || json.Unmarshal(raw, &release) != nil || release.Stable.Coolify == "" {
			return errors.New("missing stable.coolify in release.json")
		}
		os.Setenv("COOLIFY_VERSION", release.Stable.Coolify)
	}
	config, err := webauth.LoadConfig()
	if err != nil {
		return err
	}
	dsn, cache := os.Getenv("DATABASE_URL"), os.Getenv("COOLIFY_CACHE_URL")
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
	handler, err := newApp(config, db, client, files{
		root: root, storage: webauth.Setting("COOLIFY_STORAGE", filepath.Join(root, "storage")), public: webauth.Setting("COOLIFY_PUBLIC", filepath.Join(root, "public")),
	})
	if err != nil {
		return err
	}
	queue, err := enableWrites(handler, db, latetx.Open(transactions, db), client)
	if err != nil {
		return err
	}
	defer queue.Redis.Close()
	server := &http.Server{Addr: address, Handler: ingress.Peer(withSprite(handler)), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	log.Printf("web: listening on %s", address)
	return ingress.Serve(ctx, server, ingress.StopTime)
}

// openPool opens a part of the connections to the database. Transactions and single queries have their own part, because a request
// with an open transaction also sends single queries. With one part, a few such requests would wait for each other forever.
func openPool(dsn string, connections int) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, errors.New("DATABASE_URL is not valid")
	}
	db.SetMaxOpenConns(connections)
	db.SetMaxIdleConns(connections) // With the default of two, parallel requests open a new one for almost each query.
	db.SetConnMaxIdleTime(time.Minute)
	return db, nil
}

// files are directories of the PHP application.
type files struct{ root, storage, public string }

// directories are set before the first request.
var directories files

func newApp(config webauth.Config, db *sql.DB, client *redis.Client, dirs files) (*webauth.App, error) {
	table, err := webauth.ParseTable(generated)
	if err != nil {
		return nil, err
	}
	app, err := webauth.New(config, db, client, table)
	if err != nil {
		return nil, err
	}
	manifest, err := os.ReadFile(filepath.Join(dirs.public, "build", "manifest.json"))
	if err != nil {
		return nil, errors.New("the frontend is not built: public/build/manifest.json is missing")
	}
	if app.AssetVersion, err = inertia.Version(manifest); err != nil {
		return nil, err
	}
	document, err := newDocument(manifest)
	if err != nil {
		return nil, err
	}
	app.Root = document.render
	app.Shared = shell{dirs}.props
	directories = dirs
	for _, register := range pages {
		register(app)
	}
	return app, nil
}
