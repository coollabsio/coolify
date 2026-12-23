<?php

namespace App\Actions\Server;

use App\Enums\ProxyTypes;
use App\Enums\TrafficIpMode;
use App\Models\Server;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Traffic analytics" card of the Analytics page of a server: saves the collection settings (which restarts
 * Sentinel), and turns traffic analytics on or off (which restarts the proxy and Sentinel). The Livewire component
 * (Livewire\Server\TrafficAnalyticsSettings) and its Svelte version (Web\Server\ServerAnalyticsController) use this
 * action. The caller authorizes `update` on the server.
 */
class UpdateTrafficAnalyticsSettings
{
    use AsAction;

    /** Field name => validation rules (the #[Validate] attributes of the Livewire properties). */
    public const RULES = [
        'trafficTopn' => ['required', 'integer', 'min:1', 'max:1000'],
        'trafficSampleThreshold' => ['required', 'integer', 'min:0'],
        'trafficRetention1hDays' => ['required', 'integer', 'min:1', 'max:365'],
        'trafficRetention1dDays' => ['required', 'integer', 'min:1', 'max:3650'],
        'geoipRefreshDays' => ['required', 'integer', 'min:1'],
        'geoipMaxmindLicenseKey' => ['nullable', 'string', 'max:255'],
        'trafficIpMode' => ['required', 'string', 'in:full,anonymized,off'],
    ];

    /**
     * The form values of the saved settings (the Livewire properties after syncData()).
     *
     * @return array<string, mixed>
     */
    public static function values(Server $server): array
    {
        return [
            'trafficTopn' => $server->settings->traffic_topn,
            'trafficSampleThreshold' => $server->settings->traffic_sample_threshold,
            'trafficRetention1hDays' => $server->settings->traffic_retention_1h_days,
            'trafficRetention1dDays' => $server->settings->traffic_retention_1d_days,
            'isGeoipEnabled' => (bool) $server->settings->is_geoip_enabled,
            'geoipRefreshDays' => $server->settings->geoip_refresh_days,
            'geoipMaxmindLicenseKey' => $server->settings->geoip_maxmind_license_key,
            'trafficIpMode' => TrafficIpMode::forServer($server)->value,
        ];
    }

    /**
     * Livewire saveTrafficAnalyticsSettings().
     *
     * @param  array<string, mixed>  $values  the keys of values()
     *
     * @throws ValidationException
     */
    public function handle(Server $server, array $values): void
    {
        Validator::make($values, self::RULES)->validate();

        $server->settings->traffic_topn = $values['trafficTopn'];
        $server->settings->traffic_sample_threshold = $values['trafficSampleThreshold'];
        $server->settings->traffic_retention_1h_days = $values['trafficRetention1hDays'];
        $server->settings->traffic_retention_1d_days = $values['trafficRetention1dDays'];
        $server->settings->is_geoip_enabled = (bool) $values['isGeoipEnabled'];
        $server->settings->geoip_refresh_days = $values['geoipRefreshDays'];
        $server->settings->geoip_maxmind_license_key = $values['geoipMaxmindLicenseKey'];
        $server->settings->traffic_ip_mode = TrafficIpMode::from($values['trafficIpMode']);
        $server->settings->save();

        auditLog('ui.server.traffic_analytics.updated', self::auditContext($server, [
            'changed_fields' => ['traffic_topn', 'traffic_sample_threshold', 'traffic_retention_1h_days', 'traffic_retention_1d_days', 'is_geoip_enabled', 'geoip_refresh_days', 'geoip_maxmind_license_key', 'traffic_ip_mode'],
        ]));
    }

    /**
     * Livewire toggleTrafficAnalytics(): the toast to show, ['error', reason] when the server cannot collect traffic.
     *
     * @return array{0: 'success'|'error', 1: string}
     */
    public function toggle(Server $server): array
    {
        $enable = ! $server->isTrafficAnalyticsEnabled();
        if ($enable && ($reason = $server->trafficAnalyticsUnsupportedReason()) !== null) {
            return ['error', $reason];
        }

        $proxyRestarted = ConfigureTrafficAnalytics::run($server, $enable);
        $server->refresh();
        $message = self::toggleMessage($server, $enable, $proxyRestarted);
        auditLog($enable ? 'ui.server.traffic_analytics.enabled' : 'ui.server.traffic_analytics.disabled', self::auditContext($server));

        return ['success', $message];
    }

    /**
     * Caddy gets its log labels at deploy time, so resources that already run are not logged until a redeploy.
     */
    public static function caddyRedeployNote(Server $server): ?string
    {
        return $server->proxyType() === ProxyTypes::CADDY->value
            ? 'Caddy logs a resource only after you redeploy it.'
            : null;
    }

    private static function toggleMessage(Server $server, bool $enabled, bool $proxyRestarted): string
    {
        $message = self::proxyToggleMessage($server, $enabled, $proxyRestarted);
        $caddyRedeployNote = self::caddyRedeployNote($server);

        return $enabled && $caddyRedeployNote !== null ? "{$message} {$caddyRedeployNote}" : $message;
    }

    private static function proxyToggleMessage(Server $server, bool $enabled, bool $proxyRestarted): string
    {
        $state = $enabled ? 'enabled' : 'disabled';

        if ($proxyRestarted) {
            return "Traffic analytics {$state}. Restarting proxy and Sentinel.";
        }

        if ($server->hasTrafficAnalyticsProxy()) {
            return "Traffic analytics {$state}. The proxy is stopped, so the new configuration applies the next time you start it.";
        }

        return "Traffic analytics {$state}.";
    }

    /**
     * @param  array<string, mixed>  $context
     * @return array<string, mixed>
     */
    private static function auditContext(Server $server, array $context = []): array
    {
        return array_merge([
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ], $context);
    }
}
