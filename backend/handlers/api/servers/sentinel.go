package servers

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/sentinelreport"
	"app/internal/servers"
	"app/internal/serverstate"
	"app/models"
)

// PushSentinel receives the report of the Sentinel agent of a server. The token
// is the only login: it is encrypted with the key of this instance, and it must
// be the token that the server has now.
func PushSentinel(c *apiwrite.Call) (*apiwrite.Response, error) {
	refuse := func(status int, message, reason string, about *apiwrite.Map, wait int) (*apiwrite.Response, error) {
		if err := c.WebhookFailure("sentinel", reason, about); err != nil {
			return nil, err
		}
		reply := &apiwrite.Response{Status: status, Body: apiwrite.M("message", message)}
		if wait > 0 {
			reply.Header = http.Header{"Retry-After": {fmt.Sprint(wait)}}
		}
		return reply, nil
	}
	header := c.R.Header.Get("Authorization")
	if !apiwrite.Bool(header) {
		return refuse(401, "Unauthorized", "token_missing", apiwrite.M(), 0)
	}
	token := strings.ReplaceAll(header, "Bearer ", "")
	payload, err := cryptreader.SerializedString(c.Crypt, token)
	if err != nil {
		// Usually a Sentinel of another instance or of an old APP_KEY: it cannot recover, so it waits one hour.
		return refuse(401, "Invalid token", "decrypt_failed", apiwrite.M(), 3600)
	}
	decoded, _ := apiwrite.Decode([]byte(payload))
	fields, _ := decoded.(*apiwrite.Map)
	uuid := fields.Get("server_uuid")
	if !apiwrite.Bool(uuid) {
		return refuse(401, "Invalid token", "invalid_token_payload", apiwrite.M(), 0)
	}
	server, err := models.Load[models.Server](c.Ctx, "uuid=$1", apiwrite.String(uuid))
	if err != nil {
		return nil, err
	}
	if server == nil {
		// 410 and Retry-After make Sentinel wait one day before it pushes again.
		return refuse(410, "Server not found", "server_not_found", apiwrite.M("server_uuid", uuid), 86400)
	}
	about := apiwrite.M("server_uuid", server.UUID, "team_id", server.TeamID)
	env, err := servers.Env(c.Unit)
	if err != nil {
		return nil, err
	}
	problem := func(text string) error {
		return sentinelreport.RememberProblem(c.Ctx, env, server.ID, "Coolify rejected the push: "+text)
	}

	if c.Cloud && server.TeamID != 0 {
		unpaid := true
		if err := c.Tx.QueryRowContext(c.Ctx, "SELECT coalesce((SELECT stripe_invoice_paid IS false FROM subscriptions WHERE team_id=$1 ORDER BY id LIMIT 1),true)", server.TeamID).Scan(&unpaid); err != nil {
			return nil, err
		}
		if unpaid {
			if err := problem("the subscription of this team is not active."); err != nil {
				return nil, err
			}
			// Remove the Sentinel container of the unpaid server once a day. Server validation starts it again after payment.
			first, err := env.Cache.Add(c.Ctx, fmt.Sprintf("sentinel:stop-unpaid:%d", server.ID), "1", 24*time.Hour)
			if err != nil {
				return nil, err
			}
			if first {
				c.Dispatch(handoff.Job{Class: `App\Actions\Server\StopSentinel`, Args: handoff.Args{"server": handoff.Model("Server", server.ID)}})
			}
			return refuse(402, "Subscription is not active", "subscription_unpaid", about, 3600)
		}
	}

	state, err := serverstate.Load(c.Ctx, c.Tx, server.ID)
	if err != nil {
		return nil, err
	}
	if !env.Functional(state) {
		if err := problem("the server is marked unreachable, not usable, or disabled. Validate the server connection."); err != nil {
			return nil, err
		}
		// SSH checks mark the server reachable again, so pushes can wait 5 minutes.
		return refuse(401, "Server is not functional", "server_not_functional", about, 300)
	}
	settings, err := models.SettingsOf(c.Ctx, server.ID)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(settings.SentinelToken.Text(c.Crypt)), []byte(token)) != 1 {
		if err := problem("the Sentinel token does not match. Sync Sentinel to apply the current token."); err != nil {
			return nil, err
		}
		return refuse(401, "Unauthorized", "token_mismatch", about, 0)
	}

	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(nil, apiwrite.F("containers", "present|array"))
	// The report has its own transactions.
	if err := c.Commit(); err != nil {
		return nil, err
	}
	err = sentinelreport.Process(c.Ctx, env, state, in.Map, c.R.Header.Get("X-Sentinel-Version"))
	if errors.Is(err, sentinelreport.ErrNoContainers) {
		return nil, apiwrite.Invalid(errs)
	}
	if err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "ok")
}

var sentinelRules = []apiwrite.FieldRules{
	apiwrite.F("is_build_server_sentinel_enabled", "boolean"),
	apiwrite.F("is_metrics_enabled", "boolean"),
	apiwrite.F("is_sentinel_debug_enabled", "boolean"),
	apiwrite.F("sentinel_token", "string", "max:500", `regex:/\A[a-zA-Z0-9._\-+=\/]+\z/`),
	apiwrite.F("sentinel_metrics_refresh_rate_seconds", "integer|min:1"),
	apiwrite.F("sentinel_metrics_history_days", "integer|min:1"),
	apiwrite.F("sentinel_push_interval_seconds", "integer|min:10"),
	apiwrite.F("sentinel_custom_url", "nullable|url"),
	apiwrite.F("is_sentinel_pull_enabled", "boolean"),
	apiwrite.F("traffic_topn", "integer|min:1|max:1000"),
	apiwrite.F("traffic_sample_threshold", "integer|min:0"),
	apiwrite.F("traffic_retention_1h_days", "integer|min:1|max:365"),
	apiwrite.F("traffic_retention_1d_days", "integer|min:1|max:3650"),
	apiwrite.F("is_geoip_enabled", "boolean"),
	apiwrite.F("geoip_refresh_days", "integer|min:1"),
	apiwrite.F("geoip_maxmind_license_key", "nullable|string|max:255"),
	apiwrite.F("traffic_ip_mode", "string|in:full,anonymized,off"),
	apiwrite.F("is_container_log_archive_enabled", "boolean"),
	apiwrite.F("log_archive_max_file_mb", "integer|min:1|max:1024"),
	apiwrite.F("log_archive_max_total_mb", "integer|min:1|max:102400"),
	apiwrite.F("log_archive_retention_days", "integer|min:1|max:365"),
}

func UpdateSentinel(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	fields := make([]string, len(sentinelRules))
	for i, rule := range sentinelRules {
		fields[i] = rule.Name
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), sentinelRules...).Extra(in, fields...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if in.Has("sentinel_token") && in.Text("sentinel_token") == "" {
		return nil, apiwrite.InvalidField("sentinel_token", "Invalid sentinel token characters.")
	}
	if !settings.IsMetricsEnabled && in.Boolean("is_metrics_enabled", false) {
		state, err := serverstate.Load(c.Ctx, c.Tx, server.ID())
		if err != nil {
			return nil, err
		}
		state.BuildSentinel = in.Boolean("is_build_server_sentinel_enabled", state.BuildSentinel)
		if reason := servers.SentinelUnavailable(state); reason != "" {
			return nil, apiwrite.InvalidField("is_metrics_enabled", reason)
		}
	}
	if err := models.Update(c.Ctx, settings, given(in, fields)); err != nil {
		return nil, err
	}
	if err := c.Audit("api.server.sentinel.updated", auditContext(c, server, "changed_fields", changed(in, fields))); err != nil {
		return nil, err
	}
	return reply(c, server, "sentinel")
}
