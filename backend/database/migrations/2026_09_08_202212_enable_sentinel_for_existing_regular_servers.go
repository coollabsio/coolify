package migrations

import "context"

func enableSentinelForExistingRegularServers(ctx context.Context) error {
	return exec(ctx, `update "server_settings" set "is_sentinel_enabled" = true where "is_sentinel_enabled" = false and "is_build_server" = false and "is_swarm_manager" = false and "is_swarm_worker" = false and "force_disabled" = false and "is_reachable" = true and "is_usable" = true`)
}
