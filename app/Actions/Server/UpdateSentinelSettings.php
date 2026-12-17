<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the "Sentinel" page of a server (Coolify URL, token, metrics, debug logging). Saving the settings restarts
 * Sentinel (ServerSetting::booted()). The Livewire component (Livewire\Server\Sentinel) and its Svelte version
 * (Web\Server\ServerSentinelController) use this action. The caller authorizes `update` on the server.
 */
class UpdateSentinelSettings
{
    use AsAction;

    /** Field name => validation rules (the #[Validate] attributes of the Livewire properties). */
    public const RULES = [
        'sentinelToken' => ['required', 'string', 'max:500', 'regex:/\A[a-zA-Z0-9._\-+=\/]+\z/'],
        'sentinelCustomUrl' => ['nullable', 'url'],
    ];

    /**
     * @param  array{isMetricsEnabled: bool, sentinelToken: mixed, sentinelCustomUrl: mixed, isSentinelDebugEnabled: bool}  $values
     * @return array<int, string> Names of the settings that changed.
     *
     * @throws ValidationException
     */
    public function handle(Server $server, array $values): array
    {
        Validator::make($values, self::RULES)->validate();

        $settings = $server->settings;
        $settings->is_metrics_enabled = (bool) $values['isMetricsEnabled'];
        $settings->sentinel_token = $values['sentinelToken'];
        $settings->sentinel_custom_url = $values['sentinelCustomUrl'];
        $settings->is_sentinel_debug_enabled = (bool) $values['isSentinelDebugEnabled'];
        $changedFields = auditChangedFields($settings);
        $settings->save();

        return $changedFields;
    }
}
