// Package servers ports the rules of App\Models\Server that API routes, jobs
// and pages share. The model events are in apiwrite/hooks_server.go.
package servers

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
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
	if _, err := u.Tx.ExecContext(u.Ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", fmt.Sprintf("server_ssh_endpoint:%s:%d", remote.NormalizeIP(ip), port)); err != nil {
		return false, err
	}
	return models.Exists[models.Server](u.Ctx, "ip=$1 AND port=$2 AND ($3::bigint IS NULL OR id<>$3)", remote.NormalizeIP(ip), port, except)
}

func init() {
	apiwrite.RegisterHook("subscription", "created", restoreTeamIPs)
	apiwrite.RegisterHook("subscription", "saved", func(u *apiwrite.Unit, subscription *apiwrite.Record) error {
		if slices.Contains(subscription.Changed, "stripe_invoice_paid") || slices.Contains(subscription.Changed, "stripe_past_due") {
			return restoreTeamIPs(u, subscription)
		}
		return nil
	})
}

// One unavailable address must not prevent a payment or the recovery of another server.
func restoreTeamIPs(u *apiwrite.Unit, subscription *apiwrite.Record) error {
	if !apiwrite.Paying(subscription) {
		return nil
	}
	team := apiwrite.Int(subscription.Raw("team_id"))
	rows, err := models.ListOwnedRecords[models.Server](u, team, "id", `ip_previous IS NOT NULL AND btrim(coalesce(ip,'')) IN `+remote.PlaceholderIPs)
	if err != nil {
		return err
	}
	for _, candidate := range rows {
		err = u.AsSavepoint(func() error {
			row, err := models.LoadOwnedRecord[models.Server](u, team, "id=$2", candidate.ID())
			if err != nil || row == nil {
				return err
			}
			restored, _, err := restorePreviousIP(u, row, false)
			if err == nil && restored {
				u.Dispatch(handoff.Job{Class: `App\Jobs\CheckRestoredServerIpJob`, Args: handoff.Args{"server": handoff.Model("Server", row.ID())}})
			}
			return err
		})
		if err != nil {
			log.Printf("could not restore the previous address of server %d", candidate.ID())
		}
	}
	return nil
}

const CannotRestoreIP = "The previous IP address cannot be restored. Set the IP address manually."

// RestorePreviousIP runs on the authorized, locked row. The same endpoint lock protects creation and edits.
func RestorePreviousIP(u *apiwrite.Unit, row *apiwrite.Record, throttle bool) (*apiwrite.Response, error) {
	restored, reply, err := restorePreviousIP(u, row, throttle)
	if !restored && reply == nil && err == nil {
		return nil, apiwrite.FailMessage(422, CannotRestoreIP)
	}
	return reply, err
}

func restorePreviousIP(u *apiwrite.Unit, row *apiwrite.Record, throttle bool) (bool, *apiwrite.Response, error) {
	previous := remote.NormalizeIP(row.Text("ip_previous"))
	if apiwrite.TransferredAway(row) || !(&remote.Server{IP: apiwrite.ServerIP(row)}).HasPlaceholderIP() || (&remote.Server{IP: previous}).HasPlaceholderIP() {
		return false, nil, nil
	}
	id := row.ID()
	used, err := EndpointInUse(u, previous, apiwrite.ServerPort(row), &id)
	if err != nil {
		return false, nil, err
	}
	if used {
		return false, nil, nil
	}
	if throttle {
		if reply, err := ThrottleValidation(u, apiwrite.Int(row.Raw("team_id")), previous); reply != nil || err != nil {
			return false, reply, err
		}
	}
	if err := row.Fill(apiwrite.M("ip", previous, "validation_logs", nil)); err != nil {
		return false, nil, err
	}
	return true, nil, u.Save(row)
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

func SentinelUnavailable(s *serverstate.Server) string {
	switch {
	case s.IsBuild() && !s.BuildSentinel:
		return "Sentinel is off on this build server."
	case s.IsSwarm():
		return "Sentinel does not run on Swarm servers."
	case s.Server.Settings.ForceDisabled:
		return "Sentinel does not run on a disabled server."
	case s.IsTransferredAway():
		return "Sentinel does not run on a server that was transferred to another Coolify instance."
	}
	return ""
}
