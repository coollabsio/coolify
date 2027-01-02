<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\ServerSetting;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the settings of the Advanced page of an application (the listboxes, container naming, GPU). Used by Livewire
 * Project\Application\Advanced (syncData(true)) and the Svelte section (Sections\AdvancedSection). The caller
 * authorizes `update` and validates the values with rules(); this action checks a changed container name prefix and
 * custom container name, and `useBuildServers` when the build server is turned on.
 */
class SaveApplicationAdvancedSettings
{
    use AsAction;

    /** The format that saveCustomNamePrefix() produces with str()->slug(). */
    public const CONTAINER_NAME_PREFIX_PATTERN = '/\A[a-z0-9]+(?:-[a-z0-9]+)*\z/';

    /**
     * The form fields and their settings columns.
     */
    public const SETTINGS_COLUMNS = [
        'isForceHttpsEnabled' => 'is_force_https_enabled',
        'isGitSubmodulesEnabled' => 'is_git_submodules_enabled',
        'isGitLfsEnabled' => 'is_git_lfs_enabled',
        'isGitShallowCloneEnabled' => 'is_git_shallow_clone_enabled',
        'isAutoDeployEnabled' => 'is_auto_deploy_enabled',
        'isAutoCancelQueuedDeploymentsEnabled' => 'is_auto_cancel_queued_deployments_enabled',
        'isAutoCancelBuildingDeploymentsEnabled' => 'is_auto_cancel_building_deployments_enabled',
        'isLogDrainEnabled' => 'is_log_drain_enabled',
        'isGpuEnabled' => 'is_gpu_enabled',
        'gpuDriver' => 'gpu_driver',
        'gpuCount' => 'gpu_count',
        'gpuDeviceIds' => 'gpu_device_ids',
        'gpuOptions' => 'gpu_options',
        'isBuildServerEnabled' => 'is_build_server_enabled',
        'isConsistentContainerNameEnabled' => 'is_consistent_container_name_enabled',
        'customInternalName' => 'custom_internal_name',
        'customContainerNamePrefix' => 'custom_container_name_prefix',
        'isGzipEnabled' => 'is_gzip_enabled',
        'isStripprefixEnabled' => 'is_stripprefix_enabled',
        'isRawComposeDeploymentEnabled' => 'is_raw_compose_deployment_enabled',
        'isConnectToDockerNetworkEnabled' => 'connect_to_docker_network',
        'disableBuildCache' => 'disable_build_cache',
        'injectBuildArgsToDockerfile' => 'inject_build_args_to_dockerfile',
        'includeSourceCommitInBuild' => 'include_source_commit_in_build',
        'includeNetworkHostsInBuild' => 'include_network_hosts_in_build',
    ];

    /**
     * The #[Validate] rules of the Livewire properties that syncData(true) validates, plus `required` for the typed
     * properties that cannot be null.
     *
     * @return array<string, list<string>>
     */
    public static function rules(): array
    {
        $rules = [];
        foreach (array_keys(self::SETTINGS_COLUMNS) as $field) {
            $rules[$field] = ['required', 'boolean'];
        }

        return [
            ...$rules,
            'gpuDriver' => ['present', 'string'],
            'gpuCount' => ['string', 'nullable'],
            'gpuDeviceIds' => ['string', 'nullable'],
            'gpuOptions' => ['string', 'nullable'],
            'stopGracePeriod' => ['string', 'nullable'],
            'customInternalName' => ['nullable', 'string', 'max:255', 'regex:'.ValidationPatterns::CONTAINER_NAME_PATTERN],
            'customContainerNamePrefix' => ['string', 'nullable', 'max:'.ApplicationSetting::MAX_CONTAINER_NAME_PREFIX_LENGTH],
            'maxRestartCount' => ['required', 'integer', 'min:0'],
        ];
    }

    /**
     * The values of the form, as Livewire Advanced loads them (syncData(false)).
     *
     * @return array<string, mixed>
     */
    public static function fields(Application $application): array
    {
        $settings = $application->settings;
        $resolver = $settings->traefik_certificate_resolver;
        $certificateResolverMode = match (true) {
            blank($resolver) => 'server',
            $resolver === ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE => 'none',
            default => 'custom',
        };

        return [
            'isForceHttpsEnabled' => $application->isForceHttpsEnabled(),
            'isGzipEnabled' => $application->isGzipEnabled(),
            'isStripprefixEnabled' => $application->isStripprefixEnabled(),
            'certificateResolverMode' => $certificateResolverMode,
            'certificateResolverName' => $certificateResolverMode === 'custom' ? $resolver : null,
            'isLogDrainEnabled' => $application->isLogDrainEnabled(),
            'isGitSubmodulesEnabled' => (bool) $settings->is_git_submodules_enabled,
            'isGitLfsEnabled' => (bool) $settings->is_git_lfs_enabled,
            'isGitShallowCloneEnabled' => (bool) ($settings->is_git_shallow_clone_enabled ?? false),
            'isAutoDeployEnabled' => (bool) $settings->is_auto_deploy_enabled,
            'isAutoCancelQueuedDeploymentsEnabled' => (bool) ($settings->is_auto_cancel_queued_deployments_enabled ?? true),
            'isAutoCancelBuildingDeploymentsEnabled' => (bool) ($settings->is_auto_cancel_building_deployments_enabled ?? false),
            'isGpuEnabled' => (bool) $settings->is_gpu_enabled,
            'gpuDriver' => (string) $settings->gpu_driver,
            'gpuCount' => $settings->gpu_count,
            'gpuDeviceIds' => $settings->gpu_device_ids,
            'gpuOptions' => $settings->gpu_options,
            'isBuildServerEnabled' => (bool) $settings->is_build_server_enabled,
            'isConsistentContainerNameEnabled' => (bool) $settings->is_consistent_container_name_enabled,
            'customInternalName' => $settings->custom_internal_name,
            'customContainerNamePrefix' => $settings->custom_container_name_prefix,
            'isRawComposeDeploymentEnabled' => (bool) $settings->is_raw_compose_deployment_enabled,
            'isConnectToDockerNetworkEnabled' => (bool) $settings->connect_to_docker_network,
            'disableBuildCache' => (bool) $settings->disable_build_cache,
            'injectBuildArgsToDockerfile' => (bool) ($settings->inject_build_args_to_dockerfile ?? true),
            'includeSourceCommitInBuild' => (bool) ($settings->include_source_commit_in_build ?? false),
            'includeNetworkHostsInBuild' => (bool) ($settings->include_network_hosts_in_build ?? true),
            'maxRestartCount' => (int) ($application->max_restart_count ?? 0),
            // Loaded on every sync: they have their own save handlers. Null as '' prevents dirty detection issues.
            'stopGracePeriod' => $settings->stop_grace_period ?? '',
            'rollingUpdateDrainSeconds' => $settings->rollingUpdateDrainSeconds(),
        ];
    }

    /**
     * Livewire Advanced::submit(): the GPU checks before the save. Only changed values are checked, so stored legacy
     * values do not block other settings. Returns the error message, or null.
     *
     * @param  array<string, mixed>  $values
     */
    public static function gpuError(Application $application, array $values): ?string
    {
        $settings = $application->settings;
        $gpuCount = $values['gpuCount'] ?? null;
        $gpuDeviceIds = $values['gpuDeviceIds'] ?? null;
        $gpuOptions = $values['gpuOptions'] ?? null;
        $gpuSelectionChanged = $gpuCount !== $settings->gpu_count || $gpuDeviceIds !== $settings->gpu_device_ids;
        if ($gpuSelectionChanged && filled($gpuCount) && filled($gpuDeviceIds)) {
            return 'You cannot set both GPU count and GPU device IDs.';
        }
        if ($gpuCount !== $settings->gpu_count && filled($gpuCount) && ! preg_match(ApplicationSetting::GPU_COUNT_PATTERN, trim($gpuCount))) {
            return 'GPU count must be a number or "all".';
        }
        if ($gpuOptions !== $settings->gpu_options && ApplicationSetting::parseGpuOptions($gpuOptions) === null) {
            return 'GPU options must be key=value pairs (one per line) or a YAML mapping.';
        }

        return null;
    }

    /**
     * Coolify adds no proxy labels to a raw Compose deployment, so its access settings would stop working. Returns the
     * error message, or null.
     */
    public static function rawComposeError(Application $application, bool $isRawComposeDeploymentEnabled): ?string
    {
        if (! $isRawComposeDeploymentEnabled || $application->settings->is_raw_compose_deployment_enabled
            || (! $application->is_http_basic_auth_enabled && blank($application->ip_allowlist))) {
            return null;
        }

        return 'Raw Compose deployment does not support HTTP basic authentication and the IP allowlist. Remove them on the General page first, and add the proxy labels to the Compose file.';
    }

    /**
     * Writes the settings. Stopping older builds also cancels older queued deployments, so the returned values have
     * isAutoCancelQueuedDeploymentsEnabled turned on with isAutoCancelBuildingDeploymentsEnabled.
     *
     * @param  array<string, mixed>  $values  The fields of SETTINGS_COLUMNS.
     * @return array<string, mixed>
     *
     * @throws ValidationException
     */
    public function handle(Application $application, array $values): array
    {
        self::validateChangedContainerNamePrefix($application, $values['customContainerNamePrefix'] ?? null);
        self::validateChangedCustomInternalName($application, $values['customInternalName'] ?? null);

        $values['isAutoCancelQueuedDeploymentsEnabled'] = $values['isAutoCancelQueuedDeploymentsEnabled'] || $values['isAutoCancelBuildingDeploymentsEnabled'];
        $settings = $application->settings;
        if ($values['isBuildServerEnabled'] && ! $settings->is_build_server_enabled) {
            Gate::authorize('useBuildServers', $application);
        }
        foreach (self::SETTINGS_COLUMNS as $field => $column) {
            $settings->{$column} = $values[$field];
        }
        $changedFields = array_keys($settings->getDirty());
        $settings->save();
        self::audit($application, $changedFields);

        return $values;
    }

    /**
     * Saves one settings column that has its own save handler (stop grace period, rolling update drain time) and
     * records the change.
     */
    public static function saveSetting(Application $application, string $column, ?int $value): void
    {
        $application->settings->{$column} = $value;
        $changedFields = array_keys($application->settings->getDirty());
        $application->settings->save();
        self::audit($application, $changedFields);
    }

    /**
     * Regenerates the container labels when Coolify manages them (Livewire Advanced::resetDefaultLabels()).
     */
    public static function resetDefaultLabels(Application $application): void
    {
        if ($application->settings->is_container_label_readonly_enabled === false) {
            return;
        }
        GenerateApplicationLabels::run($application);
    }

    /**
     * Records `ui.application.settings_updated` with the changed columns (nothing when only updated_at changed).
     *
     * @param  array<int, string>  $changedFields
     */
    public static function audit(Application $application, array $changedFields): void
    {
        $changedFields = array_values(array_diff($changedFields, ['updated_at']));
        if ($changedFields === []) {
            return;
        }

        auditLog('ui.application.settings_updated', [
            'team_id' => $application->team()?->id,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
            'changed_fields' => $changedFields,
        ]);
    }

    /**
     * An unchanged stored prefix is skipped, so older values do not block other settings.
     */
    private static function validateChangedContainerNamePrefix(Application $application, ?string $prefix): void
    {
        if (blank($prefix) || $prefix === $application->settings->custom_container_name_prefix) {
            return;
        }

        if (preg_match(self::CONTAINER_NAME_PREFIX_PATTERN, $prefix) !== 1) {
            throw ValidationException::withMessages([
                'customContainerNamePrefix' => 'The container name prefix may only contain lowercase letters, numbers, and single hyphens between them.',
            ]);
        }

        if (ApplicationSetting::isContainerNamePrefixInUse($prefix, $application->destination->server, $application->id)) {
            throw ValidationException::withMessages([
                'customContainerNamePrefix' => 'This container name prefix is already in use by another application on this Coolify instance.',
            ]);
        }
    }

    /**
     * A deployment removes the container with this name, so it must be free on the server, also among
     * applications that the user cannot see. An unchanged stored name is skipped.
     */
    private static function validateChangedCustomInternalName(Application $application, ?string $name): void
    {
        if (blank($name) || $name === $application->settings->custom_internal_name) {
            return;
        }

        if (ApplicationSetting::isContainerNamePrefixInUse($name, $application->destination->server, $application->id)) {
            throw ValidationException::withMessages([
                'customInternalName' => 'This custom container name is already in use by another application on this server.',
            ]);
        }
    }
}
