// Package servers ports the rules of App\Models\Server that API routes, jobs
// and pages share. The model events are in apiwrite/hooks_server.go.
package servers

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

// ValidProxyType tells if the text names a case of ProxyTypes in any letter case.
func ValidProxyType(name string) bool {
	return slices.Contains([]string{"NONE", "TRAEFIK", "NGINX", "CADDY"}, strings.ToUpper(name))
}

// ProxyType is $server->proxyType(). It is empty without a proxy.
func ProxyType(server *models.Server) string {
	proxy, _ := server.Proxy.Decode().(*apiwrite.Map)
	return apiwrite.String(proxy.Get("type"))
}

// ChangeProxy is $server->changeProxy($type, async: true). It starts the new
// proxy when the server can run it.
func ChangeProxy(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting, proxyType string) error {
	return ChangeProxyWith(u, server, settings, proxyType, func() error {
		u.Dispatch(handoff.Job{Class: `App\Actions\Proxy\StartProxy`, Args: handoff.Args{"server": handoff.Model("Server", server.ID)}})
		return nil
	})
}

// ChangeProxyWith is $server->changeProxy() with start for the start of the new proxy.
func ChangeProxyWith(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting, proxyType string, start func() error) error {
	if !ValidProxyType(proxyType) {
		return errors.New("Invalid proxy type.")
	}
	proxy, err := models.ServerProxy(u.Ctx, server)
	if err != nil {
		return err
	}
	previous := proxy.Get("type")
	next := strings.ToUpper(proxyType)
	proxy.Set("type", next)
	proxy.Set("status", "exited")
	proxy.Set("last_saved_proxy_configuration", nil)
	proxy.Set("last_saved_settings", nil)
	proxy.Set("last_applied_settings", nil)
	proxy.Set("certificates_restart_required", false)
	if err := models.Update(u.Ctx, server, apiwrite.M("proxy", proxy, "detected_traefik_version", nil, "traefik_outdated_info", nil)); err != nil {
		return err
	}
	state, err := serverstate.Load(u.Ctx, u.Tx, server.ID)
	if err != nil {
		return err
	}
	if (&serverstate.Env{}).ProxySet(state) {
		if err := start(); err != nil {
			return err
		}
	}
	// Sentinel keeps the traffic log mount, path and log format of the old proxy until it is recreated.
	if previous != next && settings.IsSentinelEnabled && state.SentinelEnabled() && settings.IsTrafficAnalyticsEnabled {
		u.RestartSentinel(server.ID)
	}
	return nil
}

// EndpointInUse is Server::sshEndpointInUse(). It checks the servers of all teams.
func EndpointInUse(u *apiwrite.Unit, ip string, port int64, except *int64) (bool, error) {
	return models.Exists[models.Server](u.Ctx, "ip=$1 AND port=$2 AND ($3::bigint IS NULL OR id<>$3)", remote.NormalizeIP(ip), port, except)
}

// ThrottleValidation is Server::throttleValidation(): on Coolify Cloud it limits
// the logins that a team can start, for each address and for the team. The response
// is the 429 reply, or nil below the limits.
func ThrottleValidation(u *apiwrite.Unit, team int64, ip string) (*apiwrite.Response, error) {
	if !u.Cloud {
		return nil, nil
	}
	settings, err := models.Find[models.InstanceSettings](u.Ctx, 0)
	if err == nil && settings == nil {
		err = sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	window := settings.ServerValidationRateLimitSeconds
	cache, err := u.Cache()
	if err != nil {
		return nil, err
	}
	limits := []struct {
		key string
		max int64
	}{
		{"server-validation:ip:" + strings.ToLower(remote.NormalizeIP(ip)), settings.ServerValidationMaxFailuresPerIP},
		{fmt.Sprintf("server-validation:team:%d", team), settings.ServerValidationMaxFailuresPerTeam},
	}
	now := u.Now().Unix()
	for _, limit := range limits {
		attempts, _, err := cache.Get(u.Ctx, limit.key)
		if err != nil {
			return nil, err
		}
		if apiwrite.Int(attempts) < limit.max {
			continue
		}
		until, blocked, err := cache.Get(u.Ctx, limit.key+":timer")
		if err != nil {
			return nil, err
		}
		if blocked {
			wait := fmt.Sprint(max(0, apiwrite.Int(until)-now))
			return &apiwrite.Response{
				Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {wait}},
				Body: apiwrite.M("message", "Too many server validations. Please try again in "+wait+" seconds."),
			}, nil
		}
		if err := cache.Forget(u.Ctx, limit.key); err != nil {
			return nil, err
		}
	}
	ttl := time.Duration(window) * time.Second
	for _, limit := range limits {
		if _, err := cache.Add(u.Ctx, limit.key+":timer", fmt.Sprint(now+window), ttl); err != nil {
			return nil, err
		}
		if _, err := cache.Add(u.Ctx, limit.key, "0", ttl); err != nil {
			return nil, err
		}
		if err := u.Effects.Redis.Incr(u.Ctx, u.Effects.Prefix+limit.key).Err(); err != nil {
			return nil, err
		}
	}
	return nil, nil
}
