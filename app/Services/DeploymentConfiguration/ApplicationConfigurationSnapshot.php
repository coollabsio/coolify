<?php

namespace App\Services\DeploymentConfiguration;

use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Services\DeploymentConfiguration\Concerns\SummarizesDiffText;
use App\Support\DomainPortOverrides;
use Illuminate\Support\Arr;

class ApplicationConfigurationSnapshot
{
    use SummarizesDiffText;

    public const SCHEMA_VERSION = 1;

    public function __construct(protected Application $application) {}

    /**
     * @return array<string, mixed>
     */
    public function toArray(): array
    {
        $this->application->load('settings');

        return [
            'schema_version' => self::SCHEMA_VERSION,
            'resource_type' => Application::class,
            'resource_id' => $this->application->id,
            // Not in a section: a change of the preview variables is no pending change of the application.
            'preview_build_hash' => $this->previewBuildHash(),
            'sections' => [
                'source' => [
                    'label' => 'Source',
                    'items' => $this->sourceItems(),
                ],
                'build' => [
                    'label' => 'Build',
                    'items' => $this->buildItems(),
                ],
                'runtime' => [
                    'label' => 'Runtime',
                    'items' => $this->runtimeItems(),
                ],
                'domains' => [
                    'label' => 'Domains & Proxy',
                    'items' => $this->domainItems(),
                ],
                'environment' => [
                    'label' => 'Environment Variables',
                    'items' => $this->environmentItems(),
                ],
                'shared_variables' => [
                    'label' => 'Shared Variables',
                    'items' => $this->sharedVariableItems(),
                ],
                'storage' => [
                    'label' => 'Storage',
                    'items' => $this->storageItems(),
                ],
            ],
        ];
    }

    public function hash(): string
    {
        return self::hashSnapshot($this->toArray());
    }

    /**
     * The preview variables that can have an effect on the server that builds, with the resolved values of shared variables.
     */
    public function previewBuildHash(): string
    {
        return $this->sensitiveHash($this->application->previewBuildVariables()
            ->sortBy('key', SORT_STRING)
            ->map(fn (EnvironmentVariable $variable): array => [
                $variable->key,
                $this->environmentItem($variable)['compare_value'],
                $variable->getResolvedValueWithServer(),
            ])
            ->values()
            ->all());
    }

    /**
     * @param  array<string, mixed>  $snapshot
     */
    public static function hashSnapshot(array $snapshot): string
    {
        return hash('sha256', json_encode(self::comparableSnapshot($snapshot), JSON_THROW_ON_ERROR));
    }

    /**
     * @param  array<string, mixed>  $snapshot
     * @return array<string, mixed>
     */
    public static function comparableSnapshot(array $snapshot): array
    {
        $sections = collect(data_get($snapshot, 'sections', []))
            ->mapWithKeys(function (array $section, string $sectionKey): array {
                $items = collect(data_get($section, 'items', []))
                    ->mapWithKeys(fn (array $item): array => [
                        $item['key'] => [
                            'compare_value' => $item['compare_value'] ?? null,
                            'impact' => $item['impact'] ?? 'redeploy',
                        ],
                    ])
                    ->sortKeys()
                    ->all();

                return [$sectionKey => $items];
            })
            ->sortKeys()
            ->all();

        return [
            'schema_version' => data_get($snapshot, 'schema_version'),
            'sections' => $sections,
        ];
    }

    /**
     * The impact of each setting, with the keys of the changes of a ConfigurationDiff.
     *
     * @param  array<string, mixed>  $snapshot
     * @return array<string, string>
     */
    public static function impacts(array $snapshot): array
    {
        return collect(self::comparableSnapshot($snapshot)['sections'])
            ->flatMap(fn (array $items, string $section): array => collect($items)
                ->mapWithKeys(fn (array $item, string $key): array => ["{$section}.{$key}" => $item['impact']])
                ->all())
            ->all();
    }

    /**
     * Removes the volumes of Docker Compose preview deployments from a snapshot. Older snapshots
     * can contain them, because the parser stores preview volumes on the application.
     *
     * @param  array<string, mixed>  $snapshot
     * @return array<string, mixed>
     */
    public static function withoutPreviewVolumes(array $snapshot, Application $application): array
    {
        if (! is_array(data_get($snapshot, 'sections.storage.items'))) {
            return $snapshot;
        }

        $snapshot['sections']['storage']['items'] = collect($snapshot['sections']['storage']['items'])
            ->reject(fn (array $item): bool => str_starts_with((string) data_get($item, 'key'), 'volume_')
                && self::isPreviewVolumeName((string) data_get($item, 'compare_value.source'), $application))
            ->values()
            ->all();

        return $snapshot;
    }

    /**
     * The compose parser names preview volumes "{uuid}_{volume}-pr-{id}" ("{uuid}-{volume}-pr-{id}" before parser version 3).
     */
    private static function isPreviewVolumeName(string $name, Application $application): bool
    {
        return preg_match('/^'.preg_quote($application->uuid, '/').'[_-].+-pr-\d+$/', $name) === 1;
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function sourceItems(): array
    {
        return [
            $this->item('git_repository', 'Repository', $this->application->git_repository, 'build'),
            $this->item('git_branch', 'Branch', $this->application->git_branch, 'build'),
            $this->item('git_commit_sha', 'Commit SHA', $this->application->git_commit_sha, 'build'),
            $this->item('source_id', 'Source ID', $this->application->source_id, 'build'),
            $this->item('source_type', 'Source type', $this->application->source_type, 'build'),
            $this->item('private_key_id', 'Private key', $this->application->private_key_id, 'build'),
        ];
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function buildItems(): array
    {
        return [
            $this->item('build_pack', 'Build pack', $this->application->build_pack, 'build'),
            $this->item('is_static', 'Static site', data_get($this->application, 'settings.is_static'), 'build'),
            $this->item('is_spa', 'Single-page application', data_get($this->application, 'settings.is_spa'), 'build'),
            $this->item('static_image', 'Static image', $this->application->static_image, 'build'),
            $this->item('base_directory', 'Base directory', $this->application->base_directory, 'build'),
            $this->item('publish_directory', 'Publish directory', $this->application->publish_directory, 'build'),
            $this->item('install_command', 'Install command', $this->application->install_command, 'build'),
            $this->item('build_command', 'Build command', $this->application->build_command, 'build'),
            $this->item('dockerfile', 'Dockerfile', $this->application->dockerfile, 'build', displayValue: $this->summarizeText($this->application->dockerfile), displayFull: $this->application->dockerfile),
            $this->item('dockerfile_location', 'Dockerfile location', $this->application->dockerfile_location, 'build'),
            $this->item('dockerfile_target_build', 'Dockerfile target', $this->application->dockerfile_target_build, 'build'),
            $this->item('docker_compose_location', 'Docker Compose location', $this->application->docker_compose_location, 'build'),
            // The generated docker_compose is intentionally excluded: it is re-rendered
            // from git on every parse (resolved env, generated labels, deployment context),
            // so comparing it would flag a permanent change for git-based compose apps.
            $this->item('docker_compose_raw', 'Docker Compose', $this->application->docker_compose_raw, 'build', displayValue: $this->summarizeText($this->application->docker_compose_raw), displayFull: $this->application->docker_compose_raw, diffMode: 'lines'),
            $this->item('docker_compose_custom_build_command', 'Docker Compose custom build command', $this->application->docker_compose_custom_build_command, 'build'),
            $this->item('is_git_submodules_enabled', 'Git submodules', data_get($this->application, 'settings.is_git_submodules_enabled'), 'build'),
            $this->item('is_git_lfs_enabled', 'Git LFS', data_get($this->application, 'settings.is_git_lfs_enabled'), 'build'),
            $this->item('is_git_shallow_clone_enabled', 'Shallow clone', data_get($this->application, 'settings.is_git_shallow_clone_enabled'), 'build'),
            $this->item('is_env_sorting_enabled', 'Sort environment variables', data_get($this->application, 'settings.is_env_sorting_enabled'), 'build'),
            $this->item('custom_docker_run_options', 'Custom Docker run options', $this->application->custom_docker_run_options, 'redeploy'),
            $this->item('custom_docker_build_options', 'Custom Docker build options', $this->application->custom_docker_build_options, 'build'),
            $this->item('use_build_secrets', 'Use build secrets', data_get($this->application, 'settings.use_build_secrets'), 'build'),
            $this->item('inject_build_args_to_dockerfile', 'Inject build args to Dockerfile', data_get($this->application, 'settings.inject_build_args_to_dockerfile'), 'build'),
            $this->item('include_source_commit_in_build', 'Include source commit in build', data_get($this->application, 'settings.include_source_commit_in_build'), 'build'),
            $this->item('include_network_hosts_in_build', 'Include network hosts in build', data_get($this->application, 'settings.include_network_hosts_in_build'), 'build'),
            $this->item('disable_build_cache', 'Disable build cache', data_get($this->application, 'settings.disable_build_cache'), 'build'),
            $this->item('is_build_server_enabled', 'Build server', data_get($this->application, 'settings.is_build_server_enabled'), 'build'),
        ];
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function runtimeItems(): array
    {
        return [
            $this->item('docker_registry_image_name', 'Docker image', $this->application->docker_registry_image_name, 'redeploy'),
            $this->item('docker_registry_image_tag', 'Docker image tag or hash', $this->application->docker_registry_image_tag, 'redeploy'),
            $this->item('start_command', 'Start command', $this->application->start_command, $this->usesGeneratedBuildPlan() ? 'build' : 'redeploy'),
            $this->item('pre_deployment_command', 'Pre-deployment command', $this->application->pre_deployment_command, 'redeploy'),
            $this->item('pre_deployment_command_container', 'Pre-deployment command container', $this->application->pre_deployment_command_container, 'redeploy'),
            $this->item('post_deployment_command', 'Post-deployment command', $this->application->post_deployment_command, 'redeploy'),
            $this->item('post_deployment_command_container', 'Post-deployment command container', $this->application->post_deployment_command_container, 'redeploy'),
            $this->item('docker_compose_custom_start_command', 'Docker Compose custom start command', $this->application->docker_compose_custom_start_command, 'redeploy'),
            $this->item('ports_exposes', 'Exposed ports', $this->application->ports_exposes, 'redeploy'),
            $this->item('ports_mappings', 'Port mappings', $this->application->ports_mappings, 'redeploy'),
            $this->item('custom_network_aliases', 'Network aliases', $this->application->custom_network_aliases, 'redeploy'),
            $this->item('connect_to_docker_network', 'Connect to Docker network', data_get($this->application, 'settings.connect_to_docker_network'), 'redeploy'),
            $this->item('custom_internal_name', 'Custom container name', data_get($this->application, 'settings.custom_internal_name'), 'redeploy'),
            $this->item('custom_container_name_prefix', 'Container name prefix', data_get($this->application, 'settings.custom_container_name_prefix'), 'redeploy'),
            $this->item('is_consistent_container_name_enabled', 'Consistent container name', data_get($this->application, 'settings.is_consistent_container_name_enabled'), 'redeploy'),
            $this->item('is_container_label_escape_enabled', 'Escape container labels', data_get($this->application, 'settings.is_container_label_escape_enabled'), 'redeploy'),
            $this->item('is_container_label_readonly_enabled', 'Read-only container labels', data_get($this->application, 'settings.is_container_label_readonly_enabled'), 'redeploy'),
            $this->item('is_log_drain_enabled', 'Log drain', data_get($this->application, 'settings.is_log_drain_enabled'), 'redeploy'),
            $this->item('is_swarm_only_worker_nodes', 'Swarm worker nodes only', data_get($this->application, 'settings.is_swarm_only_worker_nodes'), 'redeploy'),
            $this->item('stop_grace_period', 'Stop grace period', $this->normalizedStopGracePeriod(), 'redeploy'),
            $this->item('is_preserve_repository_enabled', 'Preserve repository', data_get($this->application, 'settings.is_preserve_repository_enabled'), 'redeploy'),
            $this->item('is_raw_compose_deployment_enabled', 'Raw Compose deployment', data_get($this->application, 'settings.is_raw_compose_deployment_enabled'), 'redeploy'),
            $this->item('is_gpu_enabled', 'GPU enabled', data_get($this->application, 'settings.is_gpu_enabled'), 'redeploy'),
            $this->item('gpu_driver', 'GPU driver', data_get($this->application, 'settings.gpu_driver'), 'redeploy'),
            $this->item('gpu_count', 'GPU count', data_get($this->application, 'settings.gpu_count'), 'redeploy'),
            $this->item('gpu_device_ids', 'GPU device IDs', data_get($this->application, 'settings.gpu_device_ids'), 'redeploy'),
            $this->item('gpu_options', 'GPU options', data_get($this->application, 'settings.gpu_options'), 'redeploy'),
            ...$this->healthCheckItems(),
            ...$this->limitItems(),
        ];
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function domainItems(): array
    {
        return [
            $this->item('fqdn', 'Domains', $this->application->fqdn, 'redeploy'),
            $this->item('domain_port_overrides', 'Domain port overrides', DomainPortOverrides::sorted($this->application->domain_port_overrides), 'redeploy'),
            $this->item('noindex_domains', 'Search engine indexing', $this->application->noindexDomains()->all(), 'redeploy'),
            $this->item('docker_compose_domains', 'Service domains', $this->decodedComposeDomains(), 'redeploy', displayValue: $this->summarizeText($this->composeDomainsText()), displayFull: $this->composeDomainsText(), diffMode: 'lines'),
            $this->item('redirect', 'Redirect', $this->application->redirect, 'redeploy'),
            $this->item('custom_labels', 'Container labels', $this->application->custom_labels, 'redeploy', displayValue: $this->summarizeText($this->decodeCustomLabels($this->application->custom_labels)), displayFull: $this->decodeCustomLabels($this->application->custom_labels), diffMode: 'lines'),
            $this->item('custom_nginx_configuration', 'Custom Nginx configuration', $this->application->custom_nginx_configuration, 'build', displayValue: $this->summarizeText($this->application->custom_nginx_configuration), displayFull: $this->application->custom_nginx_configuration),
            $this->item('is_force_https_enabled', 'Force HTTPS', data_get($this->application, 'settings.is_force_https_enabled'), 'redeploy'),
            $this->item('is_gzip_enabled', 'Gzip', data_get($this->application, 'settings.is_gzip_enabled'), 'redeploy'),
            $this->item('is_stripprefix_enabled', 'Strip prefix', data_get($this->application, 'settings.is_stripprefix_enabled'), 'redeploy'),
            $this->item('traefik_certificate_resolver', 'Certificate resolver', data_get($this->application, 'settings.traefik_certificate_resolver'), 'redeploy'),
            $this->item('is_http_basic_auth_enabled', 'HTTP basic auth', $this->application->is_http_basic_auth_enabled, 'redeploy'),
            $this->item('http_basic_auth_username', 'HTTP basic auth username', $this->application->http_basic_auth_username, 'redeploy'),
            $this->item('http_basic_auth_password', 'HTTP basic auth password', $this->application->http_basic_auth_password, 'redeploy', sensitive: true),
            $this->item('http_basic_auth_hash_algorithm', 'HTTP basic auth hash algorithm', $this->application->http_basic_auth_hash_algorithm?->value, 'redeploy'),
            $this->item('http_basic_auth_bcrypt_cost', 'HTTP basic auth bcrypt cost factor', $this->application->http_basic_auth_bcrypt_cost, 'redeploy'),
            $this->item('http_basic_auth_argon2id_memory_cost', 'HTTP basic auth Argon2id memory (KiB)', $this->application->http_basic_auth_argon2id_memory_cost, 'redeploy'),
            $this->item('http_basic_auth_argon2id_time_cost', 'HTTP basic auth Argon2id iterations', $this->application->http_basic_auth_argon2id_time_cost, 'redeploy'),
            $this->item('ip_allowlist', 'IP allowlist', $this->application->ip_allowlist, 'redeploy'),
            $this->item('load_balancer_strategy', 'Load balancer', $this->application->load_balancer_strategy?->label(), 'redeploy'),
            $this->item('is_sticky_session_enabled', 'Sticky sessions', $this->application->is_sticky_session_enabled, 'redeploy'),
            $this->item('sticky_session_cookie_name', 'Sticky session cookie', $this->application->sticky_session_cookie_name, 'redeploy'),
            $this->item('sticky_session_max_age', 'Sticky session cookie lifetime (seconds)', $this->application->sticky_session_max_age, 'redeploy'),
        ];
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function environmentItems(): array
    {
        return $this->application->environment_variables()
            ->get()
            ->sortBy('key', SORT_NATURAL | SORT_FLAG_CASE)
            ->values()
            // The uuid is not compared or hashed. It tells the differ whether a key still belongs to the same variable.
            ->map(fn (EnvironmentVariable $environmentVariable): array => [
                ...$this->environmentItem($environmentVariable),
                'variable_uuid' => $environmentVariable->uuid,
            ])
            ->all();
    }

    /**
     * The resolved value of each variable that references shared variables ({{team.KEY}} and others).
     * A shared variable can change without a change of the variable that references it.
     *
     * @return array<int, array<string, mixed>>
     */
    private function sharedVariableItems(): array
    {
        return $this->application->environment_variables()
            ->get()
            ->filter(fn (EnvironmentVariable $environmentVariable): bool => preg_match(SHARED_VARIABLE_REFERENCE_PATTERN, (string) $environmentVariable->value) === 1)
            ->sortBy('key', SORT_NATURAL | SORT_FLAG_CASE)
            ->map(fn (EnvironmentVariable $environmentVariable): array => $this->item(
                key: "shared:{$environmentVariable->key}",
                label: (string) $environmentVariable->key,
                value: $environmentVariable->getResolvedValueWithServer(),
                impact: $this->environmentVariableImpact($environmentVariable),
                sensitive: true,
                displayValue: 'Hidden',
            ))
            ->values()
            ->all();
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function storageItems(): array
    {
        $volumes = $this->application->persistentStorages()
            ->orderBy('id')
            ->get(['id', 'name', 'mount_path', 'host_path'])
            ->reject(fn (LocalPersistentVolume $volume): bool => blank($volume->host_path) && self::isPreviewVolumeName($volume->name, $this->application))
            ->map(function (LocalPersistentVolume $volume): array {
                $source = $volume->host_path ?: $volume->name;

                return $this->item(
                    key: 'volume_'.$volume->id,
                    label: filled($volume->host_path) ? 'Directory mount' : 'Volume mount',
                    value: ['source' => $source, 'destination' => $volume->mount_path],
                    impact: 'redeploy',
                    displayValue: "{$source} → {$volume->mount_path}",
                );
            });

        $fileMounts = $this->application->fileStorages()
            ->orderBy('id')
            ->get(['id', 'fs_path', 'mount_path', 'is_directory'])
            ->map(fn (LocalFileVolume $file): array => $this->item(
                key: 'file_'.$file->id,
                label: $file->is_directory ? 'Directory mount' : 'File mount',
                value: ['source' => $file->fs_path, 'destination' => $file->mount_path],
                impact: 'redeploy',
                displayValue: "{$file->fs_path} → {$file->mount_path}",
            ));

        return collect($volumes->all())->merge($fileMounts->all())->values()->all();
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function healthCheckItems(): array
    {
        return collect([
            'health_check_enabled' => 'Health check enabled',
            'health_check_path' => 'Health check path',
            'health_check_port' => 'Health check port',
            'health_check_host' => 'Health check host',
            'health_check_method' => 'Health check method',
            'health_check_return_code' => 'Health check return code',
            'health_check_scheme' => 'Health check scheme',
            'health_check_response_text' => 'Health check response text',
            'health_check_interval' => 'Health check interval',
            'health_check_timeout' => 'Health check timeout',
            'health_check_retries' => 'Health check retries',
            'health_check_start_period' => 'Health check start period',
            'health_check_type' => 'Health check type',
            'health_check_command' => 'Health check command',
        ])->map(fn (string $label, string $key): array => $this->item($key, $label, data_get($this->application, $key), 'redeploy'))->values()->all();
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function limitItems(): array
    {
        return collect([
            'limits_memory' => 'Memory limit',
            'limits_memory_swap' => 'Memory swap limit',
            'limits_memory_swappiness' => 'Memory swappiness',
            'limits_memory_reservation' => 'Memory reservation',
            'limits_cpus' => 'CPU limit',
            'limits_cpuset' => 'CPU set',
            'limits_cpu_shares' => 'CPU shares',
            'replicas' => 'Replicas',
            'swarm_replicas' => 'Swarm replicas',
            'swarm_placement_constraints' => 'Swarm placement constraints',
        ])->map(fn (string $label, string $key): array => $this->item($key, $label, data_get($this->application, $key), 'redeploy'))->values()->all();
    }

    /**
     * Nixpacks and Railpack write the start command into the image.
     */
    private function usesGeneratedBuildPlan(): bool
    {
        return in_array($this->application->build_pack, ['nixpacks', 'railpack'], true);
    }

    /**
     * Nixpacks reads every NIXPACKS_* variable during the build, and Railpack every RAILPACK_* variable, also when the
     * variable is not a build-time variable.
     */
    private function environmentVariableImpact(EnvironmentVariable $environmentVariable): string
    {
        $isReadByBuildPack = $this->usesGeneratedBuildPlan()
            && str_starts_with((string) $environmentVariable->key, strtoupper($this->application->build_pack).'_');

        return $environmentVariable->is_buildtime || $isReadByBuildPack ? 'build' : 'redeploy';
    }

    /**
     * @return array<string, mixed>
     */
    private function environmentItem(EnvironmentVariable $environmentVariable): array
    {
        $impact = $this->environmentVariableImpact($environmentVariable);
        $locked = (bool) $environmentVariable->is_shown_once;
        $compareValue = [
            'value_hash' => $this->sensitiveHash($environmentVariable->value),
            'is_multiline' => $environmentVariable->is_multiline,
            'is_literal' => $environmentVariable->is_literal,
            'is_buildtime' => $environmentVariable->is_buildtime,
            'is_runtime' => $environmentVariable->is_runtime,
        ];
        // Only set when scoped, so the snapshots of earlier deployments stay equal.
        if ($environmentVariable->compose_services !== null) {
            $compareValue['compose_services'] = $environmentVariable->compose_services;
        }

        // Locked (is_shown_once) variables are always redacted and never store a value.
        if ($locked) {
            return $this->item(
                key: (string) $environmentVariable->key,
                label: (string) $environmentVariable->key,
                value: $compareValue,
                impact: $impact,
                sensitive: true,
                displayValue: $this->environmentDisplayValue($environmentVariable),
            );
        }

        // Unlocked variables expose their value so owners/admins can see the change.
        // The compare value is pre-hashed (identical formula to the locked branch) so
        // change detection stays stable and never carries the raw value; members are
        // redacted at render time in ConfigurationChecker; the column is encrypted at rest.
        // The value and each scope flag are rendered as their own line and diffed by line,
        // so a change to one or more attributes shows exactly what changed (one line each).
        $value = (string) $environmentVariable->value;

        return $this->item(
            key: (string) $environmentVariable->key,
            label: (string) $environmentVariable->key,
            value: $this->sensitiveHash($this->normalizeValue($compareValue)),
            impact: $impact,
            sensitive: false,
            displayValue: $this->summarizeText($value),
            displayFull: $this->environmentLines($environmentVariable),
            diffMode: 'lines',
        );
    }

    /**
     * One line per attribute so the line diff surfaces exactly which value/flags changed.
     */
    private function environmentLines(EnvironmentVariable $environmentVariable): string
    {
        $lines = collect();

        $value = (string) $environmentVariable->value;
        if (filled($value)) {
            $lines->push($value);
        }

        $lines->push('Available at build: '.($environmentVariable->is_buildtime ? 'enabled' : 'disabled'));
        $lines->push('Available at runtime: '.($environmentVariable->is_runtime ? 'enabled' : 'disabled'));
        $lines->push('Multiline: '.($environmentVariable->is_multiline ? 'enabled' : 'disabled'));
        $lines->push('Literal: '.($environmentVariable->is_literal ? 'enabled' : 'disabled'));
        if ($environmentVariable->compose_services !== null) {
            $lines->push('Compose services: '.implode(', ', $environmentVariable->compose_services));
        }

        return $lines->implode("\n");
    }

    /**
     * @return array<string, mixed>
     */
    private function item(string $key, string $label, mixed $value, string $impact, bool $sensitive = false, mixed $displayValue = null, ?string $displayFull = null, string $diffMode = 'default'): array
    {
        $normalizedValue = $this->normalizeValue($value);

        return [
            'key' => $key,
            'label' => $label,
            'impact' => $impact,
            'sensitive' => $sensitive,
            'diff_mode' => $diffMode,
            'compare_value' => $sensitive ? $this->sensitiveHash($normalizedValue) : $normalizedValue,
            'display_value' => $displayValue ?? ($sensitive && filled($normalizedValue) ? 'Hidden' : $this->displayValue($normalizedValue)),
            'display_full' => $sensitive ? null : $this->expandableText($displayFull ?? $this->stringifyValue($normalizedValue)),
        ];
    }

    private function environmentDisplayValue(EnvironmentVariable $environmentVariable): string
    {
        $flags = $this->environmentFlags($environmentVariable);

        return $flags ? "Hidden ({$flags})" : 'Hidden';
    }

    private function normalizedStopGracePeriod(): ?int
    {
        $stopGracePeriod = data_get($this->application, 'settings.stop_grace_period');

        if ($stopGracePeriod === null || (int) $stopGracePeriod === DEFAULT_STOP_GRACE_PERIOD_SECONDS) {
            return null;
        }

        return (int) $stopGracePeriod;
    }

    private function environmentFlags(EnvironmentVariable $environmentVariable): string
    {
        return collect([
            $environmentVariable->is_buildtime ? 'build-time' : null,
            $environmentVariable->is_runtime ? 'runtime' : null,
            $environmentVariable->is_multiline ? 'multiline' : null,
            $environmentVariable->is_literal ? 'literal' : null,
        ])->filter()->implode(', ');
    }

    private function sensitiveHash(mixed $value): string
    {
        return hash_hmac('sha256', json_encode($value, JSON_THROW_ON_ERROR), (string) config('app.key', 'coolify'));
    }

    private function normalizeValue(mixed $value): mixed
    {
        if ($value === '') {
            return null;
        }

        if (is_bool($value) || is_numeric($value) || $value === null || is_string($value)) {
            return $value;
        }

        if (is_array($value)) {
            return Arr::sortRecursive($value);
        }

        return (string) $value;
    }

    private function displayValue(mixed $value): string
    {
        if ($value === null) {
            return '-';
        }

        if (is_bool($value)) {
            return $value ? 'Enabled' : 'Disabled';
        }

        if (is_array($value)) {
            return $this->summarizeText(json_encode($value, JSON_THROW_ON_ERROR));
        }

        return $this->summarizeText((string) $value);
    }

    private function stringifyValue(mixed $value): ?string
    {
        if ($value === null || is_bool($value)) {
            return null;
        }

        if (is_array($value)) {
            return json_encode($value, JSON_THROW_ON_ERROR);
        }

        return (string) $value;
    }

    /**
     * @return array<string, mixed>|null
     */
    private function decodedComposeDomains(): ?array
    {
        if (blank($this->application->docker_compose_domains)) {
            return null;
        }

        $decoded = json_decode((string) $this->application->docker_compose_domains, true);

        return is_array($decoded) ? $decoded : null;
    }

    private function composeDomainsText(): ?string
    {
        $decoded = $this->decodedComposeDomains();

        if (blank($decoded)) {
            return null;
        }

        return collect($decoded)
            ->map(fn ($value, $service): string => $service.': '.(filled(data_get($value, 'domain')) ? data_get($value, 'domain') : '-'))
            ->sort()
            ->implode("\n");
    }

    private function decodeCustomLabels(?string $value): ?string
    {
        if (blank($value)) {
            return null;
        }

        $decoded = base64_decode($value, true);

        return $decoded === false ? $value : $decoded;
    }

    private function summarizeText(?string $value): string
    {
        if (blank($value)) {
            return '-';
        }

        $value = trim((string) $value);
        $lines = substr_count($value, "\n") + 1;

        if ($lines > 1) {
            return str($value)->limit(80)." ({$lines} lines)";
        }

        return str($value)->limit(self::SINGLE_LINE_LIMIT)->value();
    }
}
