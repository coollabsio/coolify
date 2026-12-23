<?php

namespace App\Actions\Settings;

use App\Jobs\CheckForUpdatesJob;
use App\Models\InstanceSettings;
use App\Models\Server;
use Closure;
use Illuminate\Support\Facades\Log;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the update settings of the instance (the Updates settings page). The Livewire page
 * (Livewire\Settings\Updates) and its Svelte version (Web\Settings\UpdatesController) use this action.
 * The caller authorizes the user (`update` on the instance settings) and validates the values with rules().
 */
class SaveUpdateSettings
{
    use AsAction;

    /**
     * The rules of the fields that every save validates. auto_update_frequency is also required while automatic
     * updates are on (see autoUpdateFrequencyRules()).
     *
     * @return array<string, list<string>>
     */
    public static function rules(): array
    {
        return [
            'docker_registry_url' => ['required', 'string', 'in:docker.io,ghcr.io'],
            'update_channel' => ['required', 'string', 'in:stable,preview,nightly,custom'],
            'update_custom_tag' => ['nullable', 'required_if:update_channel,custom', 'string', 'max:128', 'regex:/^[A-Za-z0-9_][A-Za-z0-9_.-]*$/'],
        ];
    }

    /**
     * @return array<string, list<string>>
     */
    public static function autoUpdateFrequencyRules(): array
    {
        return ['auto_update_frequency' => ['required', 'string']];
    }

    /**
     * Saves the values, writes REGISTRY_URL to the .env of the instance, and checks for updates again when the
     * channel changed. Returns whether the channel changed (the caller then refreshes the upgrade button).
     *
     * @param  array{auto_update_frequency: string, update_check_frequency: string, is_auto_update_enabled: bool, docker_registry_url: string, update_channel: string, update_custom_tag: string|null}  $values
     * @param  Closure(string): void|null  $syncRegistryUrl  Writes REGISTRY_URL; default: syncRegistryUrlToEnv() on $server.
     */
    public function handle(InstanceSettings $settings, array $values, ?Server $server = null, ?Closure $syncRegistryUrl = null): bool
    {
        $settings->auto_update_frequency = $values['auto_update_frequency'];
        $settings->update_check_frequency = $values['update_check_frequency'];
        $settings->is_auto_update_enabled = $values['is_auto_update_enabled'];
        $settings->docker_registry_url = $values['docker_registry_url'];
        $settings->switchUpdateChannel($values['update_channel']);
        $settings->update_custom_tag = $values['update_custom_tag'];
        ($syncRegistryUrl ?? fn (string $url) => self::syncRegistryUrlToEnv($url, $server))($values['docker_registry_url']);
        $channelChanged = $settings->isDirty(['update_channel', 'update_custom_tag']);
        $changedFields = auditChangedFields($settings);
        $settings->save();
        if ($channelChanged) {
            invalidate_versions_cache();
            (new CheckForUpdatesJob(cdnTries: 1))->handle();
        }
        if ($changedFields !== []) {
            auditLog('ui.instance.settings.updated', [
                'team_id' => null,
                'resource' => 'instance',
                'section' => 'updates',
                'changed_fields' => $changedFields,
            ]);
        }

        return $channelChanged;
    }

    /**
     * Writes REGISTRY_URL to /data/coolify/source/.env of the instance server. Nothing on Cloud (no server).
     *
     * @throws \RuntimeException when the command fails; the settings are then not saved.
     */
    public static function syncRegistryUrlToEnv(string $registryUrl, ?Server $server): void
    {
        if (! $server) {
            return;
        }

        try {
            instant_remote_process(self::registryEnvSyncCommand($registryUrl), $server);
        } catch (\Exception $e) {
            Log::warning('Failed to sync REGISTRY_URL to .env', [
                'error' => $e->getMessage(),
            ]);

            throw new \RuntimeException('Failed to sync REGISTRY_URL to .env. Settings were not saved.', previous: $e);
        }
    }

    /**
     * One command per line: the non-root sudo parser adds sudo to line starts, not to `then`/`else` branches,
     * and a `>>` redirect would be opened by the SSH user.
     *
     * @return list<string>
     */
    public static function registryEnvSyncCommand(string $registryUrl): array
    {
        $envFile = '/data/coolify/source/.env';
        $sedExpression = escapeshellarg("s|^REGISTRY_URL=.*|REGISTRY_URL={$registryUrl}|");
        $registryLine = escapeshellarg("REGISTRY_URL={$registryUrl}");

        return [
            "if grep -q '^REGISTRY_URL=' {$envFile}; then",
            "    sed -i {$sedExpression} {$envFile}",
            'else',
            "    printf '%s\\n' {$registryLine} | tee -a {$envFile} > /dev/null",
            'fi',
        ];
    }
}
