package bootstrap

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
	"path/filepath"
	"time"

	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/ingress"
	"app/internal/latetx"
	"app/internal/webauth"
	"app/internal/websession"
	"app/internal/webshell"
	"app/routes"
	"github.com/redis/go-redis/v9"
)

//go:embed web.json
var generated []byte

func Web(ctx context.Context) error {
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
	handler, err := NewWeb(config, db, client, webshell.Files{
		Root: root, Storage: webauth.Setting("COOLIFY_STORAGE", filepath.Join(root, "storage")), Public: webauth.Setting("COOLIFY_PUBLIC", filepath.Join(root, "public")),
	})
	if err != nil {
		return err
	}
	queue, err := enableWebWrites(handler, db, latetx.Open(transactions, db), client)
	if err != nil {
		return err
	}
	defer queue.Redis.Close()
	server := &http.Server{Addr: address, Handler: ingress.Peer(webshell.WithSprite(handler)), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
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

func NewWeb(config webauth.Config, db *sql.DB, client *redis.Client, dirs webshell.Files) (*webauth.App, error) {
	table, err := webauth.ParseTable(generated)
	if err != nil {
		return nil, err
	}
	app, err := New(config, db, client, table)
	if err != nil {
		return nil, err
	}
	manifest, err := os.ReadFile(filepath.Join(dirs.Public, "build", "manifest.json"))
	if err != nil {
		return nil, errors.New("the frontend is not built: public/build/manifest.json is missing")
	}
	if app.AssetVersion, err = inertia.Version(manifest); err != nil {
		return nil, err
	}
	document, err := webshell.NewDocument(manifest)
	if err != nil {
		return nil, err
	}
	app.Root = document.Render
	app.Shared = webshell.Shell{Files: dirs}.Props
	webshell.Directories = dirs
	routes.Web(app)
	return app, nil
}

// New connects the parts. Register the routes before the server starts.
func New(config webauth.Config, db *sql.DB, client *redis.Client, table *webauth.Table) (*webauth.App, error) {
	e, err := cryptreader.New()
	if err != nil {
		return nil, err
	}
	a := &webauth.App{Config: config, DB: db, Redis: client, Crypt: e, Table: table, Now: time.Now, HandlersTemp: map[string]webauth.Handler{}}
	a.Sessions = &websession.Store{DB: db, Crypt: e, Lifetime: config.Session.Lifetime, Now: func() time.Time { return a.Now() }}
	go webauth.AbsentPassword()
	routes.RegisterSignIn(a)
	routes.RegisterGuestPages(a)
	routes.RegisterAccounts(a)
	routes.RegisterTwoFactor(a)
	routes.RegisterInvitations(a)
	routes.RegisterOAuth(a)
	routes.RegisterPasskeys(a)
	return a, nil
}
