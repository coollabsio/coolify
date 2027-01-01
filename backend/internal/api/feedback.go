package api

import (
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
)

// feedback needs no token. Both the limit of the API and throttle:feedback apply.
func (a *App) feedback(handler apiwrite.Handler) http.HandlerFunc {
	handle := a.Write.Handle(handler)
	return func(w http.ResponseWriter, r *http.Request) {
		client, now := a.client(r), time.Now().Unix()
		if a.Failed > 0 && a.Limits.checkBlock(r.Context(), w, client, now) {
			return
		}
		if a.Limits.allow(r.Context(), w, client, a.Rate, now) && a.allowFeedback(r.Context(), w, client[len("ip:"):], now) {
			handle(w, r, access.Principal{})
		}
	}
}

func (a *App) allowFeedback(ctx context.Context, w http.ResponseWriter, ip string, now int64) bool {
	const limit = 3
	ok, left, reset := false, 0, int64(0)
	if a.Limits.Client == nil {
		ok, left, reset = a.Limits.localWindow("feedback:"+ip, limit, now)
	} else {
		key := a.Limits.Prefix + fmt.Sprintf("%x", md5.Sum([]byte("feedback"+ip)))
		result, err := hitWindow.Run(ctx, a.Limits.Client, []string{key, key + ":timer"}, limit, now).Int64Slice()
		if err != nil {
			redisUnavailable(w)
			return false
		}
		ok, left, reset = result[0] == 1, int(result[1]), max(now, result[2])
	}
	w.Header().Set("X-RateLimit-Limit", fmt.Sprint(limit))
	w.Header().Set("X-RateLimit-Remaining", fmt.Sprint(left))
	if !ok {
		w.Header().Set("X-RateLimit-Reset", fmt.Sprint(reset))
		reject(w, reset-now, "Too Many Attempts.")
	}
	return ok
}
