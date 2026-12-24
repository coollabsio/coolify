package webauth

import (
	"crypto/md5"
	"crypto/sha1"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// PHP stores the numbers without serialization. Both runtimes count in the same window, so an attacker gets no second
// set of attempts from the other runtime. The script checks and counts in one step.
var hit = redis.NewScript(`
local count = tonumber(redis.call('GET', KEYS[1]) or 0)
local reset = tonumber(redis.call('GET', KEYS[2]))
if count >= tonumber(ARGV[1]) then
    if reset then return {0, count, reset} end
    redis.call('DEL', KEYS[1])
end
if not reset then
    reset = tonumber(ARGV[2]) + tonumber(ARGV[3])
    redis.call('SET', KEYS[2], reset, 'EX', ARGV[3])
end
count = redis.call('INCR', KEYS[1])
if count == 1 then redis.call('EXPIRE', KEYS[1], ARGV[3]) end
return {1, count, reset}
`)

// attempt counts one attempt of a limit for a minute. It returns the attempts left and the seconds to wait.
func (c *Context) attempt(key string, limit int64) (allowed bool, left, wait int64, err error) {
	return c.attemptIn(key, limit, 60)
}

func (c *Context) attemptIn(key string, limit, seconds int64) (allowed bool, left, wait int64, err error) {
	now := c.App.Now().Unix()
	key = c.App.CachePrefix + key
	result, err := hit.Run(c, c.App.Redis, []string{key, key + ":timer"}, limit, now, seconds).Int64Slice()
	if err != nil {
		return false, 0, 0, err
	}
	return result[0] == 1, max(0, limit-result[1]), max(0, result[2]-now), nil
}

func limiterKey(name, by string) string { return fmt.Sprintf("%x", md5.Sum([]byte(name+by))) }

// throttle is ThrottleRequests:<name> for the login and two-factor limiters. An error of Redis refuses the attempt.
func (c *Context) throttle(name string) (*Response, http.Header, error) {
	var keys []string
	switch name {
	case "login":
		email := c.Input.String("email")
		keys = append(keys, email+"|"+c.ClientIP())
		if identity := emailIdentity(email); identity != "" {
			keys = append(keys, fmt.Sprintf("login:email-identity:%x", sha1.Sum([]byte(identity))))
		}
	case "two-factor":
		by := ""
		if id, ok := c.Session.Int("login.id"); ok {
			by = strconv.FormatInt(id, 10)
		}
		keys = append(keys, by)
	}
	lowest := int64(5)
	for _, by := range keys {
		allowed, left, wait, err := c.attempt(limiterKey(name, by), 5)
		if err != nil {
			return nil, nil, err
		}
		if !allowed {
			header := http.Header{}
			header.Set("X-RateLimit-Limit", "5")
			header.Set("X-RateLimit-Remaining", "0")
			header.Set("Retry-After", strconv.FormatInt(wait, 10))
			header.Set("X-RateLimit-Reset", strconv.FormatInt(c.App.Now().Unix()+wait, 10))
			r, err := c.fail(&Abort{Status: http.StatusTooManyRequests, Message: "Too Many Attempts.", Header: header})
			return r, nil, err
		}
		lowest = min(lowest, left)
	}
	return nil, http.Header{"X-Ratelimit-Limit": {"5"}, "X-Ratelimit-Remaining": {strconv.FormatInt(lowest, 10)}}, nil
}

// emailIdentity is normalize_email_identity(): aliases of one Gmail account share a limit.
func emailIdentity(email string) string {
	local, domain, found := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	if !found {
		return ""
	}
	if slices.Contains([]string{"gmail.com", "googlemail.com"}, domain) {
		local, _, _ = strings.Cut(local, "+")
		local = strings.ReplaceAll(local, ".", "")
	}
	if strings.TrimSpace(local) == "" || strings.TrimSpace(domain) == "" {
		return ""
	}
	return local + "@" + domain
}

// LimitForm is App\Support\FormRateLimit: both interfaces count the submissions of a client address together. The
// message is empty when the form can go on.
func (c *Context) LimitForm(form string, limit, seconds int64) (message string, err error) {
	allowed, _, wait, err := c.attemptIn("form:"+form+":"+c.ClientIP(), limit, seconds)
	if err != nil || allowed {
		return "", err
	}
	return fmt.Sprintf("Too many requests. Please try again in %d seconds.", wait), nil
}

// ConfirmPassword is checkCurrentUserPassword(): five attempts in a minute, counted before the check.
func (c *Context) ConfirmPassword(password string) error {
	key := "current-password:" + strconv.FormatInt(c.User.ID, 10)
	allowed, _, wait, err := c.attempt(key, 5)
	if err != nil {
		return err
	}
	if !allowed {
		return &Invalid{Errors: Fail("password", fmt.Sprintf("Too many attempts. Try again in %d seconds.", wait)).Errors, Status: http.StatusTooManyRequests}
	}
	if !c.User.check(password) {
		return Fail("password", "The provided password was incorrect.")
	}
	return c.App.forget(c, key, key+":timer")
}

// RecentlyConfirmed tells whether the password was confirmed within the timeout.
func (c *Context) RecentlyConfirmed() bool {
	at, ok := c.Session.Int("auth.password_confirmed_at")
	return ok && c.App.Now().Sub(time.Unix(at, 0)) < c.App.PasswordTimeout
}

// RequiresPassword is requiresPasswordConfirmation(): SSO users and users without a password have none to confirm.
func (c *Context) RequiresPassword() (bool, error) {
	if c.User.password == "" {
		return false, nil
	}
	var sso bool
	err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM oauth_identities WHERE user_id=$1)`, c.User.ID).Scan(&sso)
	return !sso, err
}
