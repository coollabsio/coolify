package websession

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/cookie"
	"go.laravel.com/crypt"
)

// Config is config/session.php of the PHP application.
type Config struct {
	Cookie, Path, Domain string
	SameSite             http.SameSite
	HTTPOnly             bool
	Partitioned          bool
	// Secure is nil when SESSION_SECURE_COOKIE is not set. Then the scheme of the request decides.
	Secure   *bool
	Lifetime time.Duration
}

// Jar reads and writes the cookies of one request.
type Jar struct {
	config  Config
	session string
	xsrf    string
	secure  bool
	crypt   *crypt.Encrypter
	now     time.Time
	in      map[string]string
	out     []*http.Cookie
}

// The remembered list views are the only cookies that PHP does not encrypt.
var plain = regexp.MustCompile(`^coolify_\d+_[a-z_]+_view$`)

// Jar opens the cookies of a request. Plain HTTP uses its own cookie names, because a browser does not let plain
// HTTP replace the Secure cookies of the same host.
func (c Config) Jar(r *http.Request, https bool, e *crypt.Encrypter, now time.Time) *Jar {
	j := &Jar{config: c, session: c.Cookie, xsrf: "XSRF-TOKEN", crypt: e, now: now, in: map[string]string{}}
	switch {
	case c.Secure != nil:
		j.secure = *c.Secure
	case https:
		j.secure = true
	default:
		j.session = strings.TrimSuffix(c.Cookie, "_http") + "_http"
		j.xsrf = "XSRF-TOKEN-HTTP"
	}
	for _, in := range r.Cookies() {
		if _, seen := j.in[in.Name]; seen {
			continue
		}
		j.in[in.Name] = cookie.Unescape(in.Value)
	}
	return j
}

// Get returns a cookie value. The prefix check refuses a value that was encrypted for another cookie name.
func (j *Jar) Get(name string) string {
	value := j.in[name]
	if value == "" || plain.MatchString(name) {
		return value
	}
	text, ok := cookie.Decrypt(j.crypt, name, value)
	if !ok {
		return ""
	}
	return text
}

func (j *Jar) add(name, value string, lifetime time.Duration, httpOnly bool) {
	if !plain.MatchString(name) {
		value = cookie.Encrypt(j.crypt, name, value)
	}
	c := &http.Cookie{Name: name, Value: cookie.Escape(value), Path: j.config.Path, Domain: j.config.Domain, Secure: j.secure,
		HttpOnly: httpOnly, SameSite: j.config.SameSite, Partitioned: j.config.Partitioned}
	if lifetime > 0 {
		c.Expires, c.MaxAge = j.now.Add(lifetime), int(lifetime/time.Second)
	}
	j.replace(c)
}

func (j *Jar) replace(c *http.Cookie) {
	for i := range j.out {
		if j.out[i].Name == c.Name {
			j.out[i] = c
			return
		}
	}
	j.out = append(j.out, c)
}

// Set queues an encrypted, HttpOnly cookie.
func (j *Jar) Set(name, value string, lifetime time.Duration) { j.add(name, value, lifetime, true) }

// Forever queues a cookie for 400 days.
func (j *Jar) Forever(name, value string) { j.Set(name, value, 576000*time.Minute) }

// Forget tells the browser to delete a cookie.
func (j *Jar) Forget(name string) {
	j.replace(&http.Cookie{Name: name, Path: j.config.Path, Domain: j.config.Domain, Secure: j.secure, HttpOnly: true,
		SameSite: j.config.SameSite, Partitioned: j.config.Partitioned, Expires: j.now.Add(-5 * 365 * 24 * time.Hour), MaxAge: -1})
}

// SessionID returns the id in the session cookie.
func (j *Jar) SessionID() string { return j.Get(j.session) }

// Write sends the queued cookies, the session id and, unless the request failed the CSRF check, the CSRF token.
func (j *Jar) Write(w http.ResponseWriter, s *Session, token bool) {
	j.add(j.session, s.id, j.config.Lifetime, j.config.HTTPOnly)
	if token {
		j.add(j.xsrf, s.Token(), j.config.Lifetime, false)
	}
	for _, c := range j.out {
		http.SetCookie(w, c)
	}
}
