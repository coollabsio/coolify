<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the "Advanced" page of a server (disk usage check, backup compression CPU, build limits). The Livewire
 * page (Livewire\Server\Advanced) and its Svelte version (Web\Server\ServerAdvancedController) use this action.
 * The caller authorizes `update` on the server.
 */
class UpdateServerAdvancedSettings
{
    use AsAction;

    /** Field name => validation rules. The field names are the properties of the Livewire page. */
    public const RULES = [
        'serverDiskUsageCheckFrequency' => ['string'],
        'serverDiskUsageNotificationThreshold' => ['required', 'integer', 'min:1', 'max:99'],
        'serverDiskUsageNotificationIntervalHours' => ['required', 'integer', 'min:1', 'max:720'],
        'concurrentBuilds' => ['required', 'integer', 'min:1'],
        'dynamicTimeout' => ['required', 'integer', 'min:1'],
        'deploymentQueueLimit' => ['required', 'integer', 'min:1'],
        'backupCompressionCpuPercentage' => ['required', 'integer', 'in:25,50,75,100'],
    ];

    /** Field name => column of ServerSetting. */
    public const COLUMNS = [
        'serverDiskUsageCheckFrequency' => 'server_disk_usage_check_frequency',
        'serverDiskUsageNotificationThreshold' => 'server_disk_usage_notification_threshold',
        'serverDiskUsageNotificationIntervalHours' => 'server_disk_usage_notification_interval_hours',
        'concurrentBuilds' => 'concurrent_builds',
        'dynamicTimeout' => 'dynamic_timeout',
        'deploymentQueueLimit' => 'deployment_queue_limit',
        'backupCompressionCpuPercentage' => 'backup_compression_cpu_percentage',
    ];

    public const INVALID_CRON_MESSAGE = 'Invalid Cron / Human expression for Disk Usage Check Frequency.';

    /**
     * @param  array<string, mixed>  $values  the field names of RULES
     *
     * @throws ValidationException
     * @throws \InvalidArgumentException with INVALID_CRON_MESSAGE when the check frequency is no cron expression
     */
    public function handle(Server $server, array $values): void
    {
        $validated = Validator::make($values, self::RULES)->validate();
        if (! validate_cron_expression($validated['serverDiskUsageCheckFrequency'] ?? null)) {
            throw new \InvalidArgumentException(self::INVALID_CRON_MESSAGE);
        }

        $settings = $server->settings;
        foreach (self::COLUMNS as $field => $column) {
            $settings->{$column} = $validated[$field];
        }
        $changedFields = auditChangedFields($settings);
        $settings->save();

        if ($changedFields !== []) {
            auditLog('ui.server.settings_updated', [
                'team_id' => $server->team_id,
                'server_uuid' => $server->uuid,
                'server_name' => $server->name,
                'changed_fields' => $changedFields,
            ]);
        }
    }

    /**
     * The saved values of the fields.
     *
     * @return array<string, mixed>
     */
    public static function values(Server $server): array
    {
        return collect(self::COLUMNS)->map(fn (string $column) => $server->settings->{$column})->all();
    }
}
