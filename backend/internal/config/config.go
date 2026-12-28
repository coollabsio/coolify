// Package config gives the Go programs the settings of config/*.php, from the variables of the container and the .env
// file. The errors of this package never have a value, because it can be a password.
package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// Load sets the variables of Environment for this process and keeps its Settings. Call it first in main. COOLIFY_ROOT is the directory with
// .env, release.json and storage, /var/www/html by default.
func Load() error {
	root := cmp.Or(os.Getenv("COOLIFY_ROOT"), "/var/www/html")
	variables, err := Environment(root, os.Environ())
	if err != nil {
		return err
	}
	for name, value := range variables {
		if err := os.Setenv(name, value); err != nil {
			return errors.New("cannot set the variable " + name)
		}
	}
	_, err = Use()
	return err
}

// Environment returns all variables of the Go programs: those of the container, those of .env that the container does
// not have, and the settings that Laravel computes from both. The computed settings win.
func Environment(root string, container []string) (map[string]string, error) {
	e, err := readWithFile(root, container)
	if err != nil {
		return nil, err
	}
	database, err := e.database()
	if err != nil {
		return nil, err
	}
	cache, err := e.redis("REDIS_CACHE_DB", "1")
	if err != nil {
		return nil, err
	}
	queue, err := e.redis("REDIS_DB", "0")
	if err != nil {
		return nil, err
	}
	sessions := e.text("SESSION_DRIVER", "database")
	if path, ok := strings.CutPrefix(database, "sqlite:"); ok { // No Redis runs next to it, see the package runtimestore.
		directory := "sqlite:" + filepath.Dir(path)
		cache, queue, sessions = directory+"/cache.sqlite", directory+"/queue.sqlite", "database"
	}
	version := e.text("COOLIFY_VERSION", "")
	if !phpvalue.Truthy(version) {
		if version, err = stableVersion(root); err != nil {
			return nil, err
		}
	}
	slug := strings.ReplaceAll(php.Slug(e.text("APP_NAME", "laravel")), "-", "_")
	result := maps.Clone(e)
	maps.Copy(result, map[string]string{
		"COOLIFY_ROOT":                  root,
		"COOLIFY_VERSION":               version,
		"COOLIFY_CLOUD":                 strconv.FormatBool(!phpvalue.Truthy(e.text("SELF_HOSTED", "1"))),
		"APP_ENV":                       e.text("APP_ENV", "production"),
		"APP_NAME":                      e.text("APP_NAME", "Coolify"),
		"APP_URL":                       e.text("APP_URL", "http://localhost"),
		"APP_KEY":                       e.text("APP_KEY", ""),
		"APP_PREVIOUS_KEYS":             e.list("APP_PREVIOUS_KEYS"),
		"DATABASE_URL":                  database,
		"COOLIFY_CACHE_URL":             cache,
		"COOLIFY_QUEUE_URL":             queue,
		"REDIS_PREFIX":                  e.text("REDIS_PREFIX", slug+"_database_"),
		"CACHE_PREFIX":                  e.text("CACHE_PREFIX", slug+"_cache_"),
		"HORIZON_PREFIX":                cmp.Or(e.text("HORIZON_PREFIX", slug+"_horizon:"), "horizon:"),
		"SESSION_DRIVER":                sessions,
		"SESSION_COOKIE":                e.text("SESSION_COOKIE", slug+"_session"),
		"SESSION_LIFETIME":              e.text("SESSION_LIFETIME", "10080"),
		"API_RATE_LIMIT":                e.text("API_RATE_LIMIT", "200"),
		"API_FAILED_REQUEST_RATE_LIMIT": e.text("API_FAILED_REQUEST_RATE_LIMIT", "30"),
		// The access checks of the write routes need the read routes and the shared caches.
		"COOLIFY_EXTENDED_API":   "true",
		"COOLIFY_API_EFFECTS":    "true",
		"COOLIFY_API_WRITES":     "true",
		"COOLIFY_PROJECT_WRITES": "true",
	})
	return result, nil
}

type environment map[string]string

func readWithFile(root string, container []string) (environment, error) {
	e := environment{}
	for _, variable := range container {
		if name, value, found := strings.Cut(variable, "="); found {
			e[name] = value
		}
	}
	file := filepath.Join(root, ".env")
	if name := e.text("APP_ENV", ""); phpvalue.Truthy(name) {
		if info, err := os.Stat(file + "." + name); err == nil && info.Mode().IsRegular() {
			file += "." + name
		}
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return e, nil
	}
	if err != nil {
		return nil, errors.New("cannot read the environment file")
	}
	return e, e.load(string(data))
}

// text is env(). A variable that is null in PHP exists, so it does not give the fallback.
func (e environment) text(name, fallback string) string {
	if value, found := e[name]; found {
		return native(value)
	}
	return fallback
}

func (e environment) list(name string) string {
	var values []string
	for value := range strings.SplitSeq(e.text(name, ""), ",") {
		if phpvalue.Truthy(value) {
			values = append(values, value)
		}
	}
	return strings.Join(values, ",")
}

func native(value string) string {
	switch strings.ToLower(value) {
	case "true", "(true)":
		return "1"
	case "false", "(false)", "empty", "(empty)", "null", "(null)":
		return ""
	}
	if last := len(value) - 1; last > 0 && (value[0] == '"' || value[0] == '\'') && value[last] == value[0] && !strings.Contains(value, "\n") {
		return value[1:last]
	}
	return value
}

func stableVersion(root string) (string, error) {
	var release struct{ Stable struct{ Coolify string } }
	data, err := os.ReadFile(filepath.Join(root, "release.json"))
	if err != nil || json.Unmarshal(data, &release) != nil || release.Stable.Coolify == "" {
		return "", errors.New("cannot read the version from release.json")
	}
	return release.Stable.Coolify, nil
}

// server is a connection of config/database.php by its keys.
type server map[string]string

func (e environment) database() (string, error) {
	// A SQLite file has no host or user: DATABASE_URL=sqlite:/path/to/file, or DB_CONNECTION=sqlite with the path in DB_DATABASE.
	if address := e.text("DATABASE_URL", ""); strings.HasPrefix(address, "sqlite:") {
		return address, nil
	}
	if e.text("DB_CONNECTION", "pgsql") == "sqlite" {
		path := e.text("DB_DATABASE", "")
		if !filepath.IsAbs(path) {
			return "", errors.New("DB_DATABASE must be the absolute path of the SQLite file")
		}
		return "sqlite:" + path, nil
	}
	if e.text("DB_CONNECTION", "pgsql") != "pgsql" {
		return "", errors.New("the Go services need PostgreSQL")
	}
	s := server{
		"driver": "pgsql", "host": e.text("DB_HOST", "coolify-db"), "port": e.text("DB_PORT", "5432"),
		"database": e.text("DB_DATABASE", "coolify"), "username": e.text("DB_USERNAME", "coolify"), "password": e.text("DB_PASSWORD", ""),
		"sslmode": "prefer", "search_path": "public",
	}
	if err := s.apply(e.text("DATABASE_URL", "")); err != nil {
		return "", err
	}
	if s["driver"] != "pgsql" {
		return "", errors.New("the Go services need PostgreSQL")
	}
	if phpvalue.Truthy(e.text("DB_READ_HOST", "")) {
		// A primary with replicas: Go uses only the primary, and its settings win over the URL.
		s["host"] = firstHost(e.text("DB_WRITE_HOST", ""), e.text("DB_HOST", "coolify-db"))
		s["port"] = e.text("DB_WRITE_PORT", e.text("DB_PORT", "5432"))
		s["username"] = e.text("DB_WRITE_USERNAME", e.text("DB_USERNAME", "coolify"))
		s["password"] = e.text("DB_WRITE_PASSWORD", e.text("DB_PASSWORD", ""))
	}
	var query []string
	for _, name := range []string{"sslmode", "search_path"} {
		if phpvalue.Truthy(s[name]) {
			query = append(query, name+"="+url.QueryEscape(s[name]))
		}
	}
	address := s.url("postgres", s["host"], s["database"])
	if len(query) > 0 {
		address += "?" + strings.Join(query, "&")
	}
	return address, nil
}

func firstHost(lists ...string) string {
	for _, list := range lists {
		for host := range strings.SplitSeq(list, ",") {
			if host = phpvalue.Trim(host); host != "" {
				return host
			}
		}
	}
	return "coolify-db"
}

func (e environment) redis(databaseVariable, database string) (string, error) {
	s := server{
		"host": e.text("REDIS_HOST", "coolify-redis"), "port": e.text("REDIS_PORT", "6379"), "database": e.text(databaseVariable, database),
		"username": e.text("REDIS_USERNAME", ""), "password": e.text("REDIS_PASSWORD", ""),
	}
	if err := s.apply(e.text("REDIS_URL", "")); err != nil {
		return "", err
	}
	scheme := "redis"
	host, tls := strings.CutPrefix(s["host"], "tls://")
	if tls || s["driver"] == "tls" || s["driver"] == "" && (s["scheme"] == "tls" || s["scheme"] == "rediss") {
		scheme = "rediss"
	}
	return s.url(scheme, strings.TrimPrefix(host, "tcp://"), s["database"]), nil
}

// apply is ConfigurationUrlParser: the parts of a URL win over the single settings, and its query wins over both.
func (s server) apply(address string) error {
	if !phpvalue.Truthy(address) {
		return nil
	}
	parts, ok := phpvalue.ParseURL(address)
	if !ok {
		return errors.New("a connection URL is malformed")
	}
	if parts.Scheme != "" {
		driver := decode(parts.Scheme)
		if alias, found := map[string]string{"postgres": "pgsql", "postgresql": "pgsql", "redis": "tcp", "rediss": "tls"}[driver]; found {
			driver = alias
		}
		s["driver"] = driver
	}
	for name, value := range map[string]string{"host": parts.Host, "username": parts.User, "password": parts.Pass, "database": strings.TrimPrefix(parts.Path, "/")} {
		if value != "" {
			s[name] = decode(value)
		}
	}
	if parts.HasPort {
		s["port"] = strconv.Itoa(parts.Port)
	}
	for pair := range strings.SplitSeq(parts.Query, "&") {
		name, value, _ := strings.Cut(pair, "=")
		if name = decode(strings.ReplaceAll(name, "+", " ")); name != "" {
			s[name] = decode(strings.ReplaceAll(value, "+", " "))
		}
	}
	return nil
}

func (s server) url(scheme, host, path string) string {
	login := ""
	if s["username"] != "" || s["password"] != "" {
		login = phpvalue.RawURLEncode(s["username"]) + ":" + phpvalue.RawURLEncode(s["password"]) + "@"
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	return scheme + "://" + login + host + ":" + s["port"] + "/" + phpvalue.RawURLEncode(path)
}

// decode is rawurldecode(), which keeps a "%" without two hexadecimal digits.
func decode(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) {
			if b, err := strconv.ParseUint(text[i+1:i+3], 16, 8); err == nil {
				out.WriteByte(byte(b))
				i += 2
				continue
			}
		}
		out.WriteByte(text[i])
	}
	return out.String()
}
