<?php

namespace App\Actions\Server;

use App\Models\Server;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the "Docker Cleanup" settings of a server. The Livewire page (Livewire\Server\DockerCleanup) and its Svelte
 * version (Web\Server\ServerDockerCleanupController) use this action. The caller authorizes `update` on the server.
 */
class UpdateDockerCleanupSettings
{
    use AsAction;

    /** Field name => validation rules. The field names are the properties of the Livewire page. */
    public const RULES = [
        'dockerCleanupFrequency' => ['string', 'required'],
        'dockerCleanupThreshold' => ['integer', 'min:1', 'max:99'],
        'forceDockerCleanup' => ['boolean'],
        'deleteUnusedVolumes' => ['boolean'],
        'deleteUnusedNetworks' => ['boolean'],
        'disableApplicationImageRetention' => ['boolean'],
    ];

    /** Field name => column of ServerSetting. */
    public const COLUMNS = [
        'forceDockerCleanup' => 'force_docker_cleanup',
        'dockerCleanupFrequency' => 'docker_cleanup_frequency',
        'dockerCleanupThreshold' => 'docker_cleanup_threshold',
        'deleteUnusedVolumes' => 'delete_unused_volumes',
        'deleteUnusedNetworks' => 'delete_unused_networks',
        'disableApplicationImageRetention' => 'disable_application_image_retention',
    ];

    public const INVALID_CRON_MESSAGE = 'Invalid Cron / Human expression for Docker Cleanup Frequency.';

    /**
     * @param  array<string, mixed>  $values  the field names of RULES
     *
     * @throws ValidationException
     * @throws \InvalidArgumentException with INVALID_CRON_MESSAGE when the frequency is no cron expression
     */
    public function handle(Server $server, array $values): void
    {
        $validated = Validator::make($values, self::RULES)->validate();
        if (! validate_cron_expression($validated['dockerCleanupFrequency'])) {
            throw new \InvalidArgumentException(self::INVALID_CRON_MESSAGE);
        }

        $settings = $server->settings;
        foreach (self::COLUMNS as $field => $column) {
            $settings->{$column} = $validated[$field];
        }
        $changedFields = auditChangedFields($settings);
        $settings->save();

        if ($changedFields !== []) {
            auditLog('ui.server.docker_cleanup.updated', [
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
     * @return array{forceDockerCleanup: bool, dockerCleanupFrequency: string, dockerCleanupThreshold: int, deleteUnusedVolumes: bool, deleteUnusedNetworks: bool, disableApplicationImageRetention: bool}
     */
    public static function values(Server $server): array
    {
        return collect(self::COLUMNS)->map(fn (string $column) => $server->settings->{$column})->all();
    }
}
