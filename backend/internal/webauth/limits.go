package webauth

// Limit counts one attempt of a RateLimiter key, as RateLimiter::tooManyAttempts() and hit() do. wait has the seconds of
// availableIn() for a refused attempt.
func (c *Context) Limit(key string, limit, seconds int64) (allowed bool, wait int64, err error) {
	allowed, _, wait, err = c.attemptIn(key, limit, seconds)
	return allowed, wait, err
}
