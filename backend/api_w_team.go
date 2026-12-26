package main

import (
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"os"
	"time"

	"app/handlers/api/resources"
	"app/handlers/api/system"
	"app/handlers/api/teams"
	"app/handlers/api/workers"
	"app/internal/access"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		for _, channel := range []string{"discord", "email", "gotify", "ntfy", "pushover", "slack", "telegram", "webhook"} {
			a.handleWrite(routes, "PATCH /api/v1/notifications/"+channel, teams.UpdateChannel(channel))
		}
		a.handleWrite(routes, "PATCH /api/v1/team", teams.UpdateTeam)
		a.handleWrite(routes, "PATCH /api/v1/settings/email", teams.UpdateInstanceEmail)
		a.handleWrite(routes, "POST /api/v1/disable", system.InstanceSwitch{
			Field: "is_api_enabled", Value: false, Event: "api.instance.disabled", DeniedEvent: "api.instance.disable_denied",
			Done: "API disabled.", Denied: "You are not allowed to disable the API.",
		}.Handle)
		a.handleWrite(routes, "POST /api/v1/mcp/enable", system.InstanceSwitch{
			Field: "is_mcp_server_enabled", Value: true, Event: "api.mcp.enabled", DeniedEvent: "api.mcp.enable_denied",
			Done: "MCP server enabled.", Denied: "You are not allowed to enable the MCP server.",
		}.Handle)
		a.handleWrite(routes, "POST /api/v1/mcp/disable", system.InstanceSwitch{
			Field: "is_mcp_server_enabled", Value: false, Event: "api.mcp.disabled", DeniedEvent: "api.mcp.disable_denied",
			Done: "MCP server disabled.", Denied: "You are not allowed to disable the MCP server.",
		}.Handle)
		a.handleWrite(routes, "POST /api/v1/workers/failed-jobs/{uuid}/retry", workers.RetryFailedJob)
		a.handleWrite(routes, "DELETE /api/v1/workers/failed-jobs/{uuid}", workers.DeleteFailedJob)
		routes.Handle("POST /api/feedback", a.feedback())
		for _, kind := range []string{"application", "database", "service"} {
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/move", resources.Move(kind))
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/clone", resources.Clone(kind))
			a.handleWrite(routes, "POST /api/v1/"+kind+"s/{uuid}/migrate", resources.Migrate(kind))
		}
	})
}

// feedback needs no token. Both the limit of the API and throttle:feedback apply.
func (a *api) feedback() http.HandlerFunc {
	handle := a.write.Handle(system.Feedback(os.Getenv("FEEDBACK_DISCORD_WEBHOOK")))
	return func(w http.ResponseWriter, r *http.Request) {
		client, now := a.client(r), time.Now().Unix()
		if a.failed > 0 && a.limits.checkBlock(r.Context(), w, client, now) {
			return
		}
		if a.limits.allow(r.Context(), w, client, a.rate, now) && a.allowFeedback(r.Context(), w, client[len("ip:"):], now) {
			handle(w, r, access.Principal{})
		}
	}
}

func (a *api) allowFeedback(ctx context.Context, w http.ResponseWriter, ip string, now int64) bool {
	const limit = 3
	ok, left, reset := false, 0, int64(0)
	if a.limits.client == nil {
		ok, left, reset = a.limits.localWindow("feedback:"+ip, limit, now)
	} else {
		key := a.limits.prefix + fmt.Sprintf("%x", md5.Sum([]byte("feedback"+ip)))
		result, err := hitWindow.Run(ctx, a.limits.client, []string{key, key + ":timer"}, limit, now).Int64Slice()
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
