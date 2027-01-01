// Package downtime is the maintenance mode of "artisan down". PHP and Go read the same key in Redis.
package downtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/phpserialize"

	"github.com/redis/go-redis/v9"
)

// Key follows the prefix of the Laravel cache. The mode is active while it exists.
const Key = "illuminate:foundation:down"

const (
	cookieName  = "laravel_maintenance"
	bypassHours = 12 * time.Hour
)

// Mode has the options of "artisan down". An empty text means that the option was not used.
type Mode struct {
	Secret   string // The path that gives a browser the bypass cookie.
	Redirect string // The only path that is open. All other requests go there.
	Template string // The page to show, already rendered.
	Retry    string // The header Retry-After.
	Refresh  string // The header Refresh.
	Status   int
}

// Read returns nil when the instance is up.
func Read(ctx context.Context, cache redis.UniversalClient, prefix string) (*Mode, error) {
	raw, err := cache.Get(ctx, prefix+Key).Result()
	if errors.Is(err, redis.Nil) || err == nil && raw == "N;" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := &Mode{Status: http.StatusServiceUnavailable}
	// The instance is down also when the options cannot be read.
	value, err := phpserialize.FromCache(raw)
	if err != nil || value.Kind() != phpserialize.Array {
		return m, nil
	}
	text := func(name string) string {
		option := value.Get(name)
		if n, ok := option.Integer(); ok {
			return strconv.FormatInt(n, 10)
		}
		s, _ := option.Str()
		return s
	}
	m.Secret, m.Redirect, m.Template, m.Retry, m.Refresh = text("secret"), text("redirect"), text("template"), text("retry"), text("refresh")
	if status, err := strconv.Atoi(text("status")); err == nil && status >= 200 && status <= 599 {
		m.Status = status
	}
	return m, nil
}

// Start turns the mode on, or changes its options.
func Start(ctx context.Context, cache redis.UniversalClient, prefix string, m Mode) error {
	text := func(value string) *phpserialize.Value {
		if value == "" {
			return phpserialize.Nil()
		}
		return phpserialize.Text(value)
	}
	retry := text(m.Retry)
	if seconds, err := strconv.ParseInt(m.Retry, 10, 64); err == nil {
		retry = phpserialize.Number(seconds)
	}
	if m.Status == 0 {
		m.Status = http.StatusServiceUnavailable
	}
	except := phpserialize.List(phpserialize.Text("webhooks/*"), phpserialize.Text("/api/health"))
	options := phpserialize.List()
	for _, option := range []struct {
		name  string
		value *phpserialize.Value
	}{{"except", except}, {"redirect", text(m.Redirect)}, {"retry", retry}, {"refresh", text(m.Refresh)}, {"secret", text(m.Secret)},
		{"status", phpserialize.Number(int64(m.Status))}, {"template", text(m.Template)}} {
		options.Set(option.name, option.value)
	}
	return cache.Set(ctx, prefix+Key, options.Encode(), 0).Err()
}

// End turns the mode off.
func End(ctx context.Context, cache redis.UniversalClient, prefix string) error {
	return cache.Del(ctx, prefix+Key).Err()
}

// Open tells whether a path answers also while the instance is down.
func Open(path string) bool {
	path = strings.Trim(path, "/")
	return path == "api/health" || strings.HasPrefix(path, "webhooks/")
}

// Enters tells whether the request opens the secret path.
func (m *Mode) Enters(r *http.Request) bool {
	return m.Secret != "" && requestPath(r) == m.Secret
}

// Bypassed tells whether the browser has a valid bypass cookie.
func (m *Mode) Bypassed(r *http.Request, now time.Time) bool {
	cookie, err := r.Cookie(cookieName)
	if err != nil || m.Secret == "" {
		return false
	}
	value, err := url.QueryUnescape(cookie.Value)
	if err != nil {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	var pass struct {
		Until json.Number `json:"expires_at"`
		MAC   string      `json:"mac"`
	}
	if err != nil || json.Unmarshal(raw, &pass) != nil {
		return false
	}
	until, err := pass.Until.Int64()
	return err == nil && hmac.Equal([]byte(sign(pass.Until.String(), m.Secret)), []byte(pass.MAC)) && until >= now.Unix()
}

func sign(until, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(until))
	return hex.EncodeToString(mac.Sum(nil))
}

// Pass is the cookie that lets a browser in for twelve hours. path and domain are those of the session cookie. secure keeps
// it on HTTPS.
func (m *Mode) Pass(now time.Time, path, domain string, secure bool) *http.Cookie {
	until := now.Add(bypassHours)
	text := strconv.FormatInt(until.Unix(), 10)
	raw, _ := json.Marshal(struct {
		Until int64  `json:"expires_at"`
		MAC   string `json:"mac"`
	}{until.Unix(), sign(text, m.Secret)})
	return &http.Cookie{Name: cookieName, Value: url.QueryEscape(base64.StdEncoding.EncodeToString(raw)), Path: path, Domain: domain,
		Expires: until, MaxAge: int(bypassHours / time.Second), HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode}
}

// Target is the path that the request must go to, or "" when it is there or no redirect is set.
func (m *Mode) Target(r *http.Request) string {
	if m.Redirect == "" {
		return ""
	}
	path := strings.Trim(m.Redirect, "/")
	if path == "" {
		path = "/"
	}
	if requestPath(r) == path {
		return ""
	}
	return path
}

// requestPath is $request->path().
func requestPath(r *http.Request) string {
	if path := strings.Trim(r.URL.Path, "/"); path != "" {
		return path
	}
	return "/"
}

var delay = regexp.MustCompile(`^[^\r\n]+$`)

// Header are the headers of the answer.
func (m *Mode) Header() http.Header {
	header := http.Header{}
	for name, value := range map[string]string{"Retry-After": m.Retry, "Refresh": m.Refresh} {
		if delay.MatchString(value) {
			header.Set(name, value)
		}
	}
	return header
}
