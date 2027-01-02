package apiwrite

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"app/internal/config"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sqltext"
)

func init() {
	for _, field := range []string{"public_ipv4", "public_ipv6"} {
		RegisterMutator("server_setting", field, func(_ *Unit, _ *Record, value any) (any, error) {
			if Blank(value) {
				return nil, nil
			}
			return NormalizeIPAddress(String(value)), nil
		})
	}
	cron := func(_ *Unit, _ *Record, value any) (any, error) { return TranslateCron(String(value)), nil }
	RegisterMutator("server_setting", "docker_cleanup_frequency", cron)
	RegisterAccessor("server_setting", "docker_cleanup_frequency", cron)
	RegisterHook("server_setting", "creating", serverSettingCreating)
	RegisterHook("server_setting", "saving", func(_ *Unit, rec *Record) error {
		// A build server keeps Sentinel and metrics on only when the team turned Sentinel on for it.
		if ServerRole(rec) != "build" || Bool(rec.Get("is_build_server_sentinel_enabled")) {
			return nil
		}
		return rec.Fill(M("is_metrics_enabled", false, "is_sentinel_enabled", false, "is_sentinel_debug_enabled", false))
	})
	RegisterHook("server_setting", "updated", serverSettingUpdated)
}

var cronNames = map[string]string{
	"every_minute": "* * * * *", "hourly": "0 * * * *", "daily": "0 0 * * *", "weekly": "0 0 * * 0", "monthly": "0 0 1 * *", "yearly": "0 0 1 1 *",
	"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@weekly": "0 0 * * 0", "@monthly": "0 0 1 * *", "@yearly": "0 0 1 1 *",
}

// TranslateCron is translate_cron_expression().
func TranslateCron(expression string) string {
	if cron, ok := cronNames[expression]; ok {
		return cron
	}
	return expression
}

// NormalizeIPAddress is normalizeIpAddress(): an IPv6 address loses its brackets and gets its short form.
func NormalizeIPAddress(value string) string {
	value = phpvalue.Trim(value)
	if inner := strings.Trim(value, "[]"); strings.Contains(inner, ":") {
		if short := remote.NormalizeIP(inner); validIP(inner, anyIP) {
			return short
		}
	}
	return value
}

// HostForURL is formatHostForUrl(): an IPv6 address gets brackets.
func HostForURL(host string) string {
	if host = NormalizeIPAddress(host); strings.Contains(host, ":") && validIP(host, anyIP) {
		return "[" + host + "]"
	}
	return host
}

// ServerRole is ServerSetting::effectiveServerRole(): deployment, build or both.
func ServerRole(settings *Record) string {
	if role := settings.Raw("server_role"); role != nil {
		return String(role)
	}
	if Bool(settings.Get("is_build_server")) {
		return "build"
	}
	return "both"
}

func serverSettingCreating(u *Unit, rec *Record) error {
	server, err := u.one("server", rec.Raw("server_id"))
	if err != nil || server == nil {
		return err // PHP logs the missing server and saves the row without a token.
	}
	if String(rec.Get("sentinel_token")) == "" {
		if err := u.GenerateSentinelToken(rec, server); err != nil {
			return err
		}
	}
	if String(rec.Raw("sentinel_custom_url")) == "" {
		address, err := u.SentinelURL(server)
		if err != nil {
			return err
		}
		return rec.Set("sentinel_custom_url", address)
	}
	return nil
}

// one is Model::find() without a lock.
func (u *Unit) one(kind string, id any) (*Record, error) {
	if id == nil {
		return nil, nil
	}
	list, err := u.List(kind, "id", "id=$1", id)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// GenerateSentinelToken is generateSentinelToken(save: false). Sentinel sends
// the token back, and PHP reads it with decrypt(), so its content is a
// serialized string.
func (u *Unit) GenerateSentinelToken(settings, server *Record) error {
	content, err := Encode(M("server_uuid", server.UUID()))
	if err != nil {
		return err
	}
	return settings.Set("sentinel_token", u.Crypt.EncryptString(fmt.Sprintf(`s:%d:"%s";`, len(content), content)))
}

// SentinelURL is the address that generateSentinelUrl() saves for Sentinel
// pushes. It is nil when the instance has no address that a server can reach.
func (u *Unit) SentinelURL(server *Record) (any, error) {
	if server.ID() == 0 || ServerIP(server) == "host.docker.internal" {
		return "http://coolify:8080", nil
	}
	instance, err := u.one("instance_settings", int64(0))
	if err != nil || instance == nil {
		return nil, err
	}
	if address := InstanceSentinelURL(instance.Raw("fqdn"), instance.Raw("public_ipv4"), instance.Raw("public_ipv6")); address != nil {
		return address, nil
	}
	root := config.Get().App.URL // The request of a queue worker has this address.
	if u.actor != nil {
		root = requestRoot(u.actor.R)
	}
	parsed, err := url.Parse(root)
	if err != nil || parsed.Host == "" {
		return nil, nil
	}
	host := NormalizeIPAddress(phpvalue.ASCIILower(parsed.Hostname()))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || host == "::1" || host == "::" || host == "0.0.0.0" || strings.HasPrefix(host, "127.") {
		return nil, nil
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

// InstanceSentinelURL is ServerSetting::instanceSentinelUrl(): the Sentinel URL
// that the instance URL or a public IP address gives to a remote server, or nil.
func InstanceSentinelURL(fqdn, ipv4, ipv6 any) any {
	if !Blank(fqdn) {
		return fqdn
	}
	for _, ip := range []any{ipv4, ipv6} {
		if !Blank(ip) {
			return "http://" + HostForURL(String(ip)) + ":8000"
		}
	}
	return nil
}

// FollowInstanceURLChange is ServerSetting::followInstanceUrlChange(). It moves
// the remote servers with the generated Sentinel URL to the new instance URL,
// which restarts their Sentinel. Servers with a custom URL keep it.
func (u *Unit) FollowInstanceURLChange(from, to any) error {
	if Blank(from) || Blank(to) || String(from) == String(to) {
		return nil
	}
	list, err := u.List("server_setting", "id", "sentinel_custom_url=$1 AND server_id<>0", String(from))
	if err != nil {
		return err
	}
	for _, settings := range list {
		if err := settings.Set("sentinel_custom_url", to); err != nil {
			return err
		}
		if err := u.Save(settings); err != nil {
			return err
		}
	}
	return nil
}

// sentinelFields are the settings that recreate a running Sentinel.
var sentinelFields = strings.Fields(`sentinel_token sentinel_custom_url is_sentinel_pull_enabled is_metrics_enabled is_sentinel_debug_enabled
is_container_log_archive_enabled sentinel_metrics_refresh_rate_seconds sentinel_metrics_history_days sentinel_push_interval_seconds
traffic_topn traffic_sample_threshold traffic_retention_1h_days traffic_retention_1d_days is_geoip_enabled geoip_refresh_days
geoip_maxmind_license_key traffic_ip_mode log_archive_max_file_mb log_archive_max_total_mb log_archive_retention_days`)

func serverSettingUpdated(u *Unit, rec *Record) error {
	changed := func(fields ...string) bool {
		return slices.ContainsFunc(fields, func(field string) bool { return slices.Contains(rec.Changed, field) })
	}
	server, err := u.one("server", rec.Raw("server_id"))
	if err != nil {
		return err
	}
	build := ServerRole(rec) == "build"
	sentinel, buildSentinel := Bool(rec.Get("is_sentinel_enabled")), Bool(rec.Get("is_build_server_sentinel_enabled"))
	if build && Bool(rec.Get("is_usable")) && server != nil && !TransferredAway(server) {
		// A server that was unusable when Sentinel was turned off gets the stop when it is usable again.
		if !sentinel && changed("is_sentinel_enabled", "is_usable") {
			u.Dispatch(handoff.Job{Class: `App\Actions\Server\StopSentinel`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
		} else if changed("is_build_server_sentinel_enabled") && buildSentinel {
			u.RestartSentinel(server.ID())
		}
	}
	// A save that sets the key too (a transfer import) already has the key of the new address.
	if changed("is_cloudflare_tunnel") && !changed("ssh_host_key") {
		if err := u.ForgetHostKey(rec, "cloudflare_tunnel_changed"); err != nil {
			return err
		}
	}
	if server == nil {
		return nil
	}
	if changed("ssh_host_key") {
		u.forgetKnownHosts(server.UUID(), String(rec.Raw("ssh_host_key")))
	}
	// The stored security statuses mark a result stale by the rescan days of its server.
	if changed("image_rescan_days") {
		u.Dispatch(handoff.Job{Class: `App\Jobs\RefreshImageScanSummariesJob`, Args: handoff.Args{"teamId": Int(server.Raw("team_id")), "serverId": server.ID()}})
	}
	// Only a Sentinel that runs is recreated, because StartSentinel also turns Sentinel on.
	if changed(sentinelFields...) && (sentinel || build && buildSentinel) {
		u.RestartSentinel(server.ID())
	}
	return nil
}

// RestartSentinel is Server::restartSentinel(async: true).
func (u *Unit) RestartSentinel(serverID int64) {
	u.Dispatch(handoff.Job{Class: `App\Actions\Server\StartSentinel`, Args: handoff.Args{
		"server": handoff.Model("Server", serverID), "restart": true, "latestVersion": nil, "customImage": nil}})
}

// ForgetHostKey is forgetSshHostKey(): it removes the pinned and the pending
// key after the address of the server changed, so the next connection trusts
// the key of the new address.
func (u *Unit) ForgetHostKey(settings *Record, reason string) error {
	pinned := String(settings.Raw("ssh_host_key"))
	if Blank(pinned) && Blank(settings.Raw("ssh_host_key_pending")) {
		return nil
	}
	fields := []sqltext.SQL{"ssh_host_key", "ssh_host_key_source", "ssh_host_key_trusted_at", "ssh_host_key_pending"}
	// A query update, so other unsaved changes stay unsaved and no model event runs again.
	if _, err := u.Tx.ExecContext(u.Ctx, "UPDATE server_settings SET "+sqltext.Join(fields, "=NULL,")+"=NULL,updated_at=$1 WHERE id=$2",
		u.Now().Format(timeFormat), settings.ID()); err != nil {
		return err
	}
	for _, field := range fields {
		settings.raw.Set(string(field), nil)
		settings.original.Set(string(field), nil)
	}
	server, err := u.one("server", settings.Raw("server_id"))
	if err != nil {
		return err
	}
	var team, uuid any
	if server != nil {
		team, uuid = server.Raw("team_id"), server.Raw("uuid")
		u.forgetKnownHosts(server.UUID(), "")
	}
	return u.Audit("server.ssh_host_key.forgotten", M("team_id", team, "server_uuid", uuid, "reason", reason, "previous_fingerprints", HostKeyFingerprints(pinned)))
}

// HostKeyFingerprints is sshHostKeyFingerprints(), the format of ssh-keygen -lf.
func HostKeyFingerprints(keys string) []any {
	out := []any{}
	for line := range strings.SplitSeq(keys, "\n") {
		if !Bool(line) {
			continue
		}
		kind, blob, _ := strings.Cut(line, " ")
		data, _ := base64.RawStdEncoding.DecodeString(strings.TrimRight(blob, "="))
		sum := sha256.Sum256(data)
		out = append(out, "SHA256:"+base64.RawStdEncoding.EncodeToString(sum[:])+" ("+kind+")")
	}
	return out
}
