// Package webauth runs the web middleware and the Fortify sign-in flows of the PHP application for signed-in pages.
package webauth

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/nophp"
	"app/internal/websession"

	"github.com/redis/go-redis/v9"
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

// Setting is env(): an unset or null variable gives the fallback.
func Setting(name, fallback string) string {
	value, ok := os.LookupEnv(name)
	if !ok || value == "null" || value == "(null)" {
		return fallback
	}
	if value == "empty" || value == "(empty)" {
		return ""
	}
	return value
}

func flag(name string, fallback bool) bool {
	switch strings.ToLower(Setting(name, strconv.FormatBool(fallback))) {
	case "true", "(true)", "1", "on", "yes":
		return true
	}
	return false
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(name string) string {
	return strings.Trim(notSlug.ReplaceAllString(strings.ToLower(name), "_"), "_")
}

// LoadConfig reads the environment. It refuses the settings that Go cannot serve, so that a wrong runtime does not
// start with other sessions than PHP.
func LoadConfig() (Config, error) {
	c := Config{Env: Setting("APP_ENV", "production"), Name: Setting("APP_NAME", "Laravel"), Key: os.Getenv("APP_KEY"), Version: os.Getenv("COOLIFY_VERSION"),
		UIStack: Setting("UI_STACK", ""), CachePrefix: Setting("REDIS_PREFIX", "") + Setting("CACHE_PREFIX", ""),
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
		unsupported(Setting("SESSION_DRIVER", "database") != "database", "SESSION_DRIVER must be database"),
		unsupported(Setting("SESSION_SERIALIZATION", "php") != "php" || !flag("SESSION_ENCRYPT", true), "sessions must be encrypted PHP payloads"),
		unsupported(Setting("ASSET_URL", "") != "", "ASSET_URL is not supported"),
	); err != nil {
		return c, err
	}
	if !flag("SELF_HOSTED", true) && !Cloud() {
		// The start command computes COOLIFY_CLOUD. Without it, Go would open Coolify Cloud to teams without a plan.
		return c, errors.New("COOLIFY_CLOUD must be true when SELF_HOSTED is false")
	}
	if c.Version == "" {
		return c, errors.New("COOLIFY_VERSION is required")
	}
	minutes, err := strconv.Atoi(Setting("SESSION_LIFETIME", "10080"))
	if err != nil || minutes < 1 {
		return c, errors.New("SESSION_LIFETIME must be a number of minutes")
	}
	s := websession.Config{Cookie: Setting("SESSION_COOKIE", slug(c.Name)+"_session"), Path: Setting("SESSION_PATH", "/"), Domain: Setting("SESSION_DOMAIN", ""),
		HTTPOnly: flag("SESSION_HTTP_ONLY", true), Partitioned: flag("SESSION_PARTITIONED_COOKIE", false), Lifetime: time.Duration(minutes) * time.Minute}
	switch strings.ToLower(Setting("SESSION_SAME_SITE", "lax")) {
	case "lax":
		s.SameSite = http.SameSiteLaxMode
	case "strict":
		s.SameSite = http.SameSiteStrictMode
	case "none":
		s.SameSite = http.SameSiteNoneMode
	case "":
	default:
		return c, errors.New("SESSION_SAME_SITE is not supported")
	}
	if Setting("SESSION_SECURE_COOKIE", "") != "" {
		secure := flag("SESSION_SECURE_COOKIE", false)
		s.Secure = &secure
	}
	c.Session = s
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

	HandlersTemp map[string]Handler
	uploads      map[string]int64 // The size limit of each route of HandleUpload.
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
	a := &App{Config: config, DB: db, Redis: client, Crypt: e, Table: table, Now: time.Now, HandlersTemp: map[string]Handler{}}
	a.Sessions = &websession.Store{DB: db, Crypt: e, Lifetime: config.Session.Lifetime, Now: func() time.Time { return a.Now() }}
	go AbsentPassword()
	registerSignIn(a)
	registerGuestPages(a)
	registerAccounts(a)
	registerTwoFactor(a)
	registerInvitations(a)
	registerOAuth(a)
	registerPasskeys(a)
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
	if a.HandlersTemp[name] != nil {
		panic("webauth: " + name + " is registered twice")
	}
	a.HandlersTemp[name] = h
}

// Missing lists the routes of the pages that only PHP serves.
func (a *App) Missing() []string {
	var missing []string
	for _, route := range a.Table.Routes {
		if !route.PHP && a.HandlersTemp[route.key()] == nil {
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

func (a *App) forget(ctx context.Context, keys ...string) error {
	for i := range keys {
		keys[i] = a.CachePrefix + keys[i]
	}
	return a.Redis.Del(ctx, keys...).Err()
}
