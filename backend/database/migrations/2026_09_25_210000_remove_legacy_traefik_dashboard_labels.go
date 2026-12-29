package migrations

import (
	"context"

	"app/internal/compose/php"
	"app/internal/proxy"
)

func removeLegacyTraefikDashboardLabels(ctx context.Context) error {
	return removeDashboardLabels(newRun(ctx))
}

func removeDashboardLabels(r *run) error {
	return r.change("servers", "proxy", "deleted_at IS NULL", func(server row) changes {
		settings, _ := php.DecodeJSON(server.text("proxy")).(*php.Array)
		configuration, _ := settings.Get("last_saved_proxy_configuration").(string)
		if settings.Get("type") != "TRAEFIK" || php.Blank(configuration) {
			return nil
		}
		fixed := proxy.WithoutDashboardLabels(configuration)
		if fixed == configuration {
			return nil
		}
		if settings.Get("redirect_enabled") == nil {
			settings.Set("redirect_enabled", true) // The model of PHP saves this default.
		}
		// The running proxy still uses the old configuration, so the interface must ask for a restart.
		if php.Blank(settings.Get("last_applied_settings")) {
			settings.Set("last_applied_settings", proxy.Hash(configuration))
		}
		settings.Set("last_saved_proxy_configuration", fixed)
		settings.Set("last_saved_settings", proxy.Hash(fixed))
		return changes{"proxy": php.EncodeJSON(settings), "updated_at": touch}
	})
}
