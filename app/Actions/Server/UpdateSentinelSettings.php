<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the "Sentinel" page of a server (Coolify URL, token, metrics, debug logging, container log archive, pull mode). Saving the settings restarts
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
        'logArchiveMaxFileMb' => ['sometimes', 'required', 'integer', 'min:1', 'max:1024'],
        'logArchiveMaxTotalMb' => ['sometimes', 'required', 'integer', 'min:1', 'max:102400'],
        'logArchiveRetentionDays' => ['sometimes', 'required', 'integer', 'min:1', 'max:365'],
    ];

    /** Optional field name => setting column. A missing field keeps the saved value. */
    private const OPTIONAL_SETTINGS = [
        'isContainerLogArchiveEnabled' => 'is_container_log_archive_enabled',
        'logArchiveMaxFileMb' => 'log_archive_max_file_mb',
        'logArchiveMaxTotalMb' => 'log_archive_max_total_mb',
        'logArchiveRetentionDays' => 'log_archive_retention_days',
        'isSentinelPullEnabled' => 'is_sentinel_pull_enabled',
    ];

    /**
     * @param  array{isMetricsEnabled: bool, sentinelToken: mixed, sentinelCustomUrl: mixed, isSentinelDebugEnabled: bool, isContainerLogArchiveEnabled?: bool, logArchiveMaxFileMb?: int|string, logArchiveMaxTotalMb?: int|string, logArchiveRetentionDays?: int|string, isSentinelPullEnabled?: bool}  $values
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
        foreach (self::OPTIONAL_SETTINGS as $field => $column) {
            if (array_key_exists($field, $values)) {
                $settings->{$column} = $values[$field];
            }
        }
        $changedFields = auditChangedFields($settings);
        $settings->save();

        return $changedFields;
    }
}
