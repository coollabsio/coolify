package main

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/handlers/api/credentials"
	"app/internal/access"
	"go.laravel.com/routing"
)

func init() {
	registerWrites(func(a *api, routes *routing.Router) {
		const github, gitlab, keys = "/api/v1/github-apps", "/api/v1/gitlab-apps", "/api/v1/security/keys"
		a.handleWrite(routes, "POST "+github, credentials.CreateGithub)
		a.handleWrite(routes, "PATCH "+github+"/{github_app_id}", credentials.UpdateGithub)
		a.handleWrite(routes, "DELETE "+github+"/{github_app_id}", credentials.DeleteGithub)
		a.handleWrite(routes, "GET "+github+"/{github_app_id}/repositories", credentials.Repositories)
		a.handleWrite(routes, "GET "+github+"/{github_app_id}/repositories/{owner}/{repo}/branches", credentials.Branches)
		a.handleWrite(routes, "POST "+gitlab, credentials.CreateGitlab)
		a.handleWrite(routes, "PATCH "+gitlab+"/{gitlab_app_id}", credentials.UpdateGitlab)
		a.handleWrite(routes, "DELETE "+gitlab+"/{gitlab_app_id}", credentials.DeleteGitlab)
		a.handleWrite(routes, "POST "+keys, credentials.CreateKey)
		a.handleWrite(routes, "PATCH "+keys+"/{uuid}", credentials.UpdateKey)
		a.handleWrite(routes, "DELETE "+keys+"/{uuid}", credentials.DeleteKey)
		const integrations = "/api/v1/security/integration-tokens"
		a.handleWrite(routes, "POST "+integrations, credentials.CreateIntegration)
		a.handleWrite(routes, "PATCH "+integrations+"/{uuid}", credentials.UpdateIntegration)
		a.handleWrite(routes, "DELETE "+integrations+"/{uuid}", credentials.DeleteIntegration)
		a.handleWrite(routes, "POST "+integrations+"/{uuid}/sync-zones", credentials.SyncZones)
		const storages = "/api/v1/s3-storages"
		a.handleWrite(routes, "POST "+storages, credentials.CreateStorage)
		a.handleWrite(routes, "PATCH "+storages+"/{uuid}", credentials.UpdateStorage)
		a.handleWrite(routes, "DELETE "+storages+"/{uuid}", credentials.DeleteStorage)
		a.handleWrite(routes, "POST "+storages+"/{uuid}/validate", credentials.ValidateStorage)
		routes.Handle("POST /api/v1/auth/oidc/token", a.exchangeToken())
	})
}

// exchangeToken needs no API token, because a CI job sends its ID token instead.
// A refusal counts as a failed request of the client, and at most 30 requests of
// one address can reach the exchange each minute.
func (a *api) exchangeToken() http.HandlerFunc {
	handle := a.write.HandleGuest(credentials.ExchangeOIDCToken)
	return func(w http.ResponseWriter, r *http.Request) {
		client, now := a.client(r), time.Now().Unix()
		key := client
		if scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " "); ok && strings.EqualFold(scheme, "Bearer") && token != "" {
			key = fmt.Sprintf("token:%x", sha256.Sum256([]byte(token)))
		}
		if a.failed > 0 && a.limits.checkBlock(r.Context(), w, key, now) {
			return
		}
		response := &statusWriter{w, http.StatusOK}
		defer func() {
			if a.limits.record(r.Context(), key, response.code, a.failed, now) && a.effects != nil {
				a.notifyFailure(r, response.code)
			}
		}()
		if a.limits.allow(r.Context(), response, client, a.rate, now) &&
			a.limits.allowExchange(r.Context(), response, strings.TrimPrefix(client, "ip:"), now) && access.AllowGuest(response, r, a.db, a.cloud) {
			handle(response, r)
		}
	}
}

// allowExchange is throttle:trusted-publisher.
func (l *limits) allowExchange(ctx context.Context, w http.ResponseWriter, ip string, now int64) bool {
	const limit = 30
	if l.client == nil {
		ok, left, reset := l.localWindow("trusted-publisher:"+ip, limit, now)
		return exchangeReply(w, ok, left, limit, reset, now)
	}
	key := l.prefix + fmt.Sprintf("%x", md5.Sum([]byte("trusted-publishertrusted-publisher:"+ip)))
	result, err := hitWindow.Run(ctx, l.client, []string{key, key + ":timer"}, limit, now).Int64Slice()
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
