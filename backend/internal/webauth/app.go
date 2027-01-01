// Package webauth runs the web middleware and the Fortify sign-in flows of the PHP application for signed-in pages.
package webauth

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/cryptreader"
	"app/internal/identity"
	"app/internal/inertia"
	"app/internal/nophp"
	"app/internal/websession"

	"github.com/redis/go-redis/v9"
	laravel "go.laravel.com/config"
	"go.laravel.com/crypt"
)

// Config holds the environment of the PHP application. Both runtimes must get the same values.
type Config struct {
	Env, Name, Key, Version, UIStack string
	// CachePrefix is REDIS_PREFIX followed by CACHE_PREFIX.
	CachePrefix     string
	Session         websession.Config
	PasswordTimeout time.Duration
}

// LoadConfig reads the environment. It refuses the settings that Go cannot serve, so that a wrong runtime does not
// start with other sessions than PHP.
func LoadConfig() (Config, error) {
	s := config.Get()
	c := Config{Env: string(s.App.Env), Name: s.App.Name, Key: s.App.Key, Version: s.Version, UIStack: s.UIStack, CachePrefix: s.CachePrefix,
		PasswordTimeout: 10800 * time.Second}
	// Without PHP nobody else reads the sessions, so an old setting must not keep Coolify down. The users sign in again.
	unsupported := func(bad bool, reason string) error {
		if bad && nophp.On() {
			log.Printf("web: this setting has no effect: %s", reason)
			return nil
		}
		if bad {
			return errors.New(reason)
		}
		return nil
	}
	if err := cmp.Or(
		unsupported(!slices.Contains([]string{"database", "redis"}, s.Session.Driver), "SESSION_DRIVER must be database or redis"),
		unsupported(s.Session.Driver == "redis" && (!slices.Contains([]string{"", "redis"}, s.Sessions.Store) ||
			!slices.Contains([]string{"", "default", "cache"}, s.Session.Connection)), "SESSION_STORE must be redis, and SESSION_CONNECTION default or cache"),
		unsupported(s.Sessions.Serialization != "php" || !s.Session.Encrypt, "sessions must be encrypted PHP payloads"),
		unsupported(s.App.AssetURL != "", "ASSET_URL is not supported"),
	); err != nil {
		return c, err
	}
	if c.Version == "" {
		return c, errors.New("COOLIFY_VERSION is required")
	}
	c.Session = websession.Config{Cookie: s.Session.Cookie, Path: s.Session.Path, Domain: s.Session.Domain, SameSite: s.Session.SameSite,
		HTTPOnly: s.Session.HTTPOnly, Partitioned: s.Sessions.Partitioned, Lifetime: s.Session.Lifetime}
	if s.Session.Secure != laravel.SecureAuto {
		secure := s.Session.Secure == laravel.SecureAlways
		c.Session.Secure = &secure
	}
	return c, nil
}

// App serves the ported routes. Every other route gets the unported answer.
type App struct {
	Config
	DB       *sql.DB
	Redis    *redis.Client
	Crypt    *crypt.Encrypter
	Sessions *websession.Store
	Table    *Table
	Now      func() time.Time
	// Write saves what form actions change. Use it through Context.Write.
	Write *apiwrite.Service

	// Shared returns the props of HandleInertiaRequests::share() without errors.
	Shared func(*Context) inertia.Props
	// Root renders the first HTML document of an Inertia page.
	Root func(c *Context, page inertia.Props) ([]byte, error)
	// AssetVersion is the version that both runtimes send for the built frontend.
	AssetVersion string

	// Mail sends the emails of the sign-in pages.
	Mail Mailer

	handlers map[string]Handler
	uploads  map[string]int64 // The size limit of each route of HandleUpload.
}

// Mailer sends emails through the settings of the instance.
type Mailer interface {
	// ResetPassword sends the link to the page that sets a new password.
	ResetPassword(ctx context.Context, email, token string) error
	// VerifyEmail sends the signed link that proves the address of a user.
	VerifyEmail(ctx context.Context, user int64) error
}

// Handler serves one route. It returns an *Abort or a *Invalid as error to stop with a PHP-equal error response.
type Handler func(*Context) (*Response, error)

// New connects the parts. Register the routes before the server starts.
func New(config Config, db *sql.DB, client *redis.Client, table *Table) (*App, error) {
	e, err := cryptreader.New()
	if err != nil {
		return nil, err
	}
	sessions, err := websession.RedisFromEnv()
	if err != nil {
		return nil, err
	}
	a := &App{Config: config, DB: db, Redis: client, Crypt: e, Table: table, Now: time.Now, handlers: map[string]Handler{}}
	a.Sessions = &websession.Store{DB: db, Redis: sessions, Crypt: e, Lifetime: config.Session.Lifetime, Now: func() time.Time { return a.Now() }}
	go identity.AbsentPassword()
	return a, nil
}

// Handle registers the handler of a PHP route name. The method, the path and the middleware come from the PHP route
// table. A route with a middleware that Go does not have cannot be registered. A route without a name is registered with
// its method and path, for example "GET security".
func (a *App) Handle(name string, h Handler) {
	route := a.Table.Named(name)
	if route == nil {
		panic("webauth: PHP has no route " + name)
	}
	if missing := route.unsupported(); missing != "" {
		panic("webauth: " + name + " needs the middleware " + missing)
	}
	if a.handlers[name] != nil {
		panic("webauth: " + name + " is registered twice")
	}
	a.handlers[name] = h
}

// Serves tells whether a route has a handler. Ask it before a page links to a part that Go may not have yet.
func (a *App) Serves(name string) bool { return a.handlers[name] != nil }

// Missing lists the routes of the pages that only PHP serves.
func (a *App) Missing() []string {
	var missing []string
	for _, route := range a.Table.Routes {
		if !route.PHP && a.handlers[route.key()] == nil {
			missing = append(missing, route.key())
		}
	}
	return missing
}

// Cached returns a value of the PHP cache in its stored form, or "".
func (a *App) Cached(ctx context.Context, key string) (string, error) {
	value, err := a.Redis.Get(ctx, a.CachePrefix+key).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	return value, err
}

func (a *App) Forget(ctx context.Context, keys ...string) error {
	for i := range keys {
		keys[i] = a.CachePrefix + keys[i]
	}
	return a.Redis.Del(ctx, keys...).Err()
}
