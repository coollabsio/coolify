package webauth

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/runtimestore"
	"app/models"
)

// PHP stores the numbers without serialization. Both runtimes count in the same window, so an attacker gets no second
// set of attempts from the other runtime. The script checks and counts in one step.
var hit = runtimestore.NewScript(`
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
`, func(tx *runtimestore.Tx, keys, args []string) any {
	window := runtimestore.Seconds(args[2])
	count, reset := tx.Int(keys[0], 0), tx.Int(keys[1], 0)
	if count >= runtimestore.Number(args[0]) {
		if reset != 0 {
			return []any{int64(0), count, reset}
		}
		tx.Del(keys[0])
	}
	if reset == 0 {
		reset = runtimestore.Number(args[1]) + runtimestore.Number(args[2])
		tx.Set(keys[1], reset, window)
	}
	if count = tx.Incr(keys[0]); count == 1 {
		tx.Expire(keys[0], window)
	}
	return []any{int64(1), count, reset}
})

// attempt counts one attempt of a limit for a minute. It returns the attempts left and the seconds to wait.
func (c *Context) attempt(key string, limit int64) (allowed bool, left, wait int64, err error) {
	return c.AttemptIn(key, limit, 60)
}

func (c *Context) AttemptIn(key string, limit, seconds int64) (allowed bool, left, wait int64, err error) {
	now := c.App.Now().Unix()
	key = c.App.CachePrefix + key
	result, err := hit.Run(c, c.App.Redis, []string{key, key + ":timer"}, limit, now, seconds).Int64Slice()
	if err != nil {
		return false, 0, 0, err
	}
	return result[0] == 1, max(0, limit-result[1]), max(0, result[2]-now), nil
}

func limiterKey(name, by string) string { return fmt.Sprintf("%x", md5.Sum([]byte(name+by))) }

type limit struct {
	key          string
	max, seconds int64
}

// limits are the named limiters of RouteServiceProvider.
func (c *Context) limits(name string) []limit {
	named := func(by string, max, seconds int64) limit { return limit{limiterKey(name, by), max, seconds} }
	switch name {
	case "login":
		email := c.Input.String("email")
		out := []limit{named(email+"|"+c.ClientIP(), 5, 60)}
		if identity := EmailIdentity(email); identity != "" {
			out = append(out, named(fmt.Sprintf("login:email-identity:%x", sha1.Sum([]byte(identity))), 5, 60))
		}
		return out
	case "two-factor":
		by := ""
		if id, ok := c.Session.Int("login.id"); ok {
			by = strconv.FormatInt(id, 10)
		}
		return []limit{named(by, 5, 60)}
	case "passkeys":
		return []limit{named("passkeys:"+c.ClientIP(), 30, 60)}
	case "forgot-password":
		out := []limit{named(fmt.Sprintf("forgot-password:ip:%x", sha1.Sum([]byte(c.ClientIP()))), 3, 600)}
		if identity := EmailIdentity(c.Input.String("email")); identity != "" {
			out = append(out, named(fmt.Sprintf("forgot-password:email-identity:%x", sha1.Sum([]byte(identity))), 3, 3600))
		}
		return out
	case "magic-link":
		return []limit{named(fmt.Sprintf("%x", sha256.Sum256([]byte(c.Input.String("token")+"|"+c.ClientIP()))), 5, 60)}
	case "force-password-reset":
		return []limit{named(strconv.FormatInt(c.User.ID, 10), 15, 60)}
	case "10,1", "60,1":
		// The routes with a number share the counter of the user.
		most := map[string]int64{"10,1": 10, "60,1": 60}[name]
		return []limit{{fmt.Sprintf("%x", sha1.Sum([]byte(strconv.FormatInt(c.User.ID, 10)))), most, 60}}
	}
	panic("webauth: unknown limiter " + name)
}

// throttle is ThrottleRequests:<name>. An error of Redis refuses the attempt.
func (c *Context) throttle(name string) (*Response, http.Header, error) {
	var headers http.Header
	lowest := int64(math.MaxInt64)
	for _, l := range c.limits(name) {
		allowed, left, wait, err := c.AttemptIn(l.key, l.max, l.seconds)
		if err != nil {
			return nil, nil, err
		}
		if !allowed {
			header := http.Header{}
			header.Set("X-RateLimit-Limit", strconv.FormatInt(l.max, 10))
			header.Set("X-RateLimit-Remaining", "0")
			header.Set("Retry-After", strconv.FormatInt(wait, 10))
			header.Set("X-RateLimit-Reset", strconv.FormatInt(c.App.Now().Unix()+wait, 10))
			r, err := c.fail(&Abort{Status: http.StatusTooManyRequests, Message: "Too Many Attempts.", Header: header})
			return r, nil, err
		}
		if left < lowest {
			lowest = left
			headers = http.Header{"X-Ratelimit-Limit": {strconv.FormatInt(l.max, 10)}, "X-Ratelimit-Remaining": {strconv.FormatInt(left, 10)}}
		}
	}
	return nil, headers, nil
}

// EmailIdentity is normalize_email_identity(): aliases of one Gmail account share a limit.
func EmailIdentity(email string) string {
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
	allowed, _, wait, err := c.AttemptIn("form:"+form+":"+c.ClientIP(), limit, seconds)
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
	if !c.User.Check(password) {
		return Fail("password", "The provided password was incorrect.")
	}
	return c.App.Forget(c, key, key+":timer")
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
	sso, err := models.Exists[models.OauthIdentity](c, "user_id=$1", c.User.ID)
	return !sso, err
}
