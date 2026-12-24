package main

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"go.laravel.com/routing"
)

const terminalRate = 30 // Commands in a minute, for each token.

// handleTerminal registers a route with the middleware of the terminal API:
// throttle:terminal-api-exec and terminal.team.enabled.
func (a *api) handleTerminal(routes *routing.Router, pattern string, handler apiwrite.Handler) {
	handle := a.write.Handle(handler)
	routes.Handle(pattern, a.throttled(a.allowTerminal, func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		if a.terminalEnabled(w, r, p) {
			handle(w, r, p)
		}
	}))
}

func (a *api) terminalEnabled(w http.ResponseWriter, r *http.Request, p access.Principal) bool {
	var instance, team bool
	err := a.effects.Writer.QueryRowContext(r.Context(), `SELECT COALESCE((SELECT is_terminal_api_enabled FROM instance_settings WHERE id=0),false),
 COALESCE((SELECT t.is_terminal_api_enabled FROM teams t JOIN team_user m ON m.team_id=t.id WHERE t.id=$1 AND m.user_id=$2),false)`, p.TeamID, p.UserID).Scan(&instance, &team)
	switch {
	case err != nil:
		terminalReply(w, http.StatusInternalServerError, map[string]any{"message": "Server Error"})
	case !instance:
		terminalReply(w, http.StatusForbidden, map[string]any{"message": "Terminal API is disabled on this instance."})
	case !team:
		terminalReply(w, http.StatusForbidden, map[string]any{"message": "Terminal API is disabled for this team."})
	default:
		return true
	}
	return false
}

func (a *api) allowTerminal(w http.ResponseWriter, r *http.Request, p access.Principal) bool {
	at := time.Now()
	if a.write.Clock != nil {
		at = a.write.Clock()
	}
	name := fmt.Sprintf("terminal-api-exec:team:%d:token:%d", p.TeamID, p.TokenID)
	ok, left, reset := false, 0, int64(0)
	if a.limits.client == nil {
		ok, left, reset = a.limits.localWindow(name, terminalRate, at.Unix())
	} else {
		key := a.limits.prefix + fmt.Sprintf("%x", md5.Sum([]byte("terminal-api-exec"+name)))
		result, err := hitWindow.Run(r.Context(), a.limits.client, []string{key, key + ":timer"}, terminalRate, at.Unix()).Int64Slice()
		if err != nil {
			redisUnavailable(w)
			return false
		}
		ok, left, reset = result[0] == 1, int(result[1]), result[2]
	}
	// The API limit already set its headers. The lower remaining number stays, as in ThrottleRequests.
	if outer, err := strconv.Atoi(w.Header().Get("X-RateLimit-Remaining")); err != nil || left <= outer {
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(terminalRate))
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(left))
	}
	if ok {
		return true
	}
	wait := max(0, reset-at.Unix())
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
	w.Header().Set("Retry-After", strconv.FormatInt(wait, 10))
	terminalReply(w, http.StatusTooManyRequests, map[string]any{
		"message": fmt.Sprintf("Too many terminal command requests. Please retry in %d seconds.", wait), "retry_after": wait,
	})
	return false
}

func terminalReply(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
