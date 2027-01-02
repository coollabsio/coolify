package migrations

import (
	"context"
	"regexp"
	"strings"

	"app/internal/apiwrite"

	"go.laravel.com/db"
)

func normalizeIpv6ServerIps(ctx context.Context) error {
	return normalizeIPv6(newRun(ctx))
}

var sentinelURL = regexp.MustCompile(`\A(https?)://([0-9A-Fa-f:.]+):(\d+)(/.*)?\z`)

func normalizeIPv6(r *run) error {
	err := r.each("servers", "ip hetzner_server_id", "ip LIKE '%:%'", func(list []row) error {
		for _, server := range list {
			ip := server.text("ip")
			if !strings.HasPrefix(apiwrite.HostForURL(ip), "[") || strings.Trim(ip, "[] \t\n\r\x00\v") != ip {
				continue // Not an IPv6 address.
			}
			normal := apiwrite.NormalizeIPAddress(ip)
			network, isNetwork := strings.CutSuffix(ip, "::64")
			if isNetwork && server["hetzner_server_id"].Valid {
				// An older version saved the network 2001:db8::/64 without its slash. A server that really has the address is reachable.
				var reachable bool
				if err := db.From(r.ctx).QueryRowContext(r.ctx, "SELECT coalesce((SELECT is_reachable FROM server_settings WHERE server_id = $1::bigint LIMIT 1), false)", server.text("id")).Scan(&reachable); err != nil {
					return err
				}
				if first := apiwrite.NormalizeIPAddress(network + "::1"); !reachable && first != network+"::1" || !reachable && strings.HasPrefix(apiwrite.HostForURL(first), "[") {
					normal = first
				}
			}
			if normal == ip {
				continue
			}
			var taken bool
			if err := db.From(r.ctx).QueryRowContext(r.ctx, "SELECT EXISTS (SELECT 1 FROM servers WHERE deleted_at IS NULL AND id != $1::bigint AND ip = $2)", server.text("id"), normal).Scan(&taken); err != nil {
				return err
			}
			if taken {
				r.Log("Kept the IPv6 address of server %s, because another server has its normal form.", server.text("id"))
			} else if err := r.save("servers", server.text("id"), changes{"ip": normal}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return r.change("server_settings", "sentinel_custom_url", "sentinel_custom_url LIKE '%://%:%:%'", func(setting row) changes {
		parts := sentinelURL.FindStringSubmatch(setting.text("sentinel_custom_url"))
		if parts == nil || !strings.HasPrefix(apiwrite.HostForURL(parts[2]), "[") {
			return nil
		}
		return changes{"sentinel_custom_url": parts[1] + "://" + apiwrite.HostForURL(parts[2]) + ":" + parts[3] + parts[4]}
	})
}
