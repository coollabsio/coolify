<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Metrics" page of a server: saves the Sentinel collection settings (which restarts Sentinel), and turns
 * metrics on (starts Sentinel) or off (restarts it, or stops it on a build server). The Livewire page
 * (Livewire\Server\Charts) and its Svelte version (Web\Server\ServerMetricsController) use this action. The caller
 * authorizes `update` on the server.
 */
class UpdateServerMetricsSettings
{
    use AsAction;

    /** Field name => validation rules (the #[Validate] attributes of the Livewire properties). */
    public const RULES = [
        'sentinelMetricsRefreshRateSeconds' => ['required', 'integer', 'min:1'],
        'sentinelMetricsHistoryDays' => ['required', 'integer', 'min:1'],
        'sentinelPushIntervalSeconds' => ['required', 'integer', 'min:10'],
    ];

    /**
     * @param  array<string, mixed>  $values  the field names of RULES
     *
     * @throws ValidationException
     */
    public function handle(Server $server, array $values): void
    {
        $validated = Validator::make($values, self::RULES)->validate();

        $server->settings->sentinel_metrics_refresh_rate_seconds = $validated['sentinelMetricsRefreshRateSeconds'];
        $server->settings->sentinel_metrics_history_days = $validated['sentinelMetricsHistoryDays'];
        $server->settings->sentinel_push_interval_seconds = $validated['sentinelPushIntervalSeconds'];
        $changedFields = auditChangedFields($server->settings);
        $server->settings->save();
        self::audit($server, $changedFields);
    }

    /** The success toast of each result of toggle(). */
    public const TOGGLE_MESSAGES = [
        'enabled' => 'Metrics enabled. Starting Sentinel.',
        'restarted' => 'Metrics disabled. Restarting Sentinel.',
        'stopped' => 'Metrics disabled. Sentinel stopped, as Sentinel is off on this build server.',
    ];

    /**
     * Metrics cannot be enabled when Sentinel cannot run on the server.
     */
    public static function assertMetricsCanBeEnabled(Server $server): void
    {
        $reason = $server->sentinelUnavailableReason();
        if ($reason !== null) {
            throw new \RuntimeException($reason);
        }
    }

    /**
     * Livewire Charts::toggleMetrics(). Metrics on: starts Sentinel. Metrics off: restarts Sentinel, or turns it off
     * on a build server (the settings model then stops the container).
     *
     * @return 'enabled'|'restarted'|'stopped' the key of TOGGLE_MESSAGES
     */
    public function toggle(Server $server): string
    {
        if (! $server->settings->is_metrics_enabled) {
            self::assertMetricsCanBeEnabled($server);
        }

        $server->settings->is_metrics_enabled = ! $server->settings->is_metrics_enabled;
        // Saved quietly: Sentinel is started below, so the settings hook must not start it a second time.
        $server->settings->saveQuietly();
        self::audit($server, ['is_metrics_enabled']);
        $server->refresh();

        if ($server->isMetricsEnabled()) {
            StartSentinel::run($server, true);

            return 'enabled';
        }

        if ($server->isBuildServer() && ! $server->isSentinelEnabled()) {
            $server->settings->is_sentinel_enabled = false;
            $server->settings->save();

            return 'stopped';
        }

        $server->restartSentinel();

        return 'restarted';
    }

    /**
     * Metrics settings belong to Sentinel, so they use the same event as the Sentinel page and API.
     *
     * @param  array<int, string>  $changedFields
     */
    private static function audit(Server $server, array $changedFields): void
    {
        if ($changedFields === []) {
            return;
        }

        auditLog('ui.server.sentinel.updated', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'changed_fields' => $changedFields,
        ]);
    }
}
