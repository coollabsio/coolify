package api

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
)

// exchangeToken needs no API token, because a CI job sends its ID token instead.
// A refusal counts as a failed request of the client, and at most 30 requests of
// one address can reach the exchange each minute.
func (a *App) exchangeToken(handler apiwrite.Handler) http.HandlerFunc {
	handle := a.Write.HandleGuest(handler)
	return func(w http.ResponseWriter, r *http.Request) {
		client, now := a.client(r), time.Now().Unix()
		key := client
		if scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " "); ok && strings.EqualFold(scheme, "Bearer") && token != "" {
			key = fmt.Sprintf("token:%x", sha256.Sum256([]byte(token)))
		}
		if a.Failed > 0 && a.Limits.checkBlock(r.Context(), w, key, now) {
			return
		}
		response := &statusWriter{w, http.StatusOK}
		defer func() {
			if a.Limits.record(r.Context(), key, response.code, a.Failed, now) && a.Effects != nil {
				a.notifyFailure(r, response.code)
			}
		}()
		if a.Limits.allow(r.Context(), response, client, a.Rate, now) &&
			a.Limits.allowExchange(r.Context(), response, strings.TrimPrefix(client, "ip:"), now) && access.AllowGuest(response, r, a.DB, a.Cloud) {
			handle(response, r)
		}
	}
}

// allowExchange is throttle:trusted-publisher.
func (l *limits) allowExchange(ctx context.Context, w http.ResponseWriter, ip string, now int64) bool {
	const limit = 30
	if l.Client == nil {
		ok, left, reset := l.localWindow("trusted-publisher:"+ip, limit, now)
		return exchangeReply(w, ok, left, limit, reset, now)
	}
	key := l.Prefix + fmt.Sprintf("%x", md5.Sum([]byte("trusted-publishertrusted-publisher:"+ip)))
	result, err := hitWindow.Run(ctx, l.Client, []string{key, key + ":timer"}, limit, now).Int64Slice()
	if err != nil {
		redisUnavailable(w)
		return false
	}
	return exchangeReply(w, result[0] == 1, int(result[1]), limit, max(now, result[2]), now)
}

func exchangeReply(w http.ResponseWriter, ok bool, left, limit int, reset, now int64) bool {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(left))
	if !ok {
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
		reject(w, reset-now, "Too Many Attempts.")
	}
	return ok
}
