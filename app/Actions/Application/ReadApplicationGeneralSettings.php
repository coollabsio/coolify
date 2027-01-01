<?php

namespace App\Actions\Application;

use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The values of the General form of an application, keyed by the form fields (the Livewire property names of
 * Project\Application\General). Used by the Livewire component and by Sections\ApplicationGeneralSection.
 */
class ReadApplicationGeneralSettings
{
    use AsAction;

    /**
     * Commands, configuration, and secrets can embed credentials, so only users who can update the application get them.
     * The coolify.json read-only lock does not hide them.
     *
     * @return array<string, mixed>
     */
    public function handle(Application $application, ?User $user): array
    {
        $canViewSecrets = ManagedResources::canUpdateIgnoringFile($user, $application);
        $buildPack = $application->build_pack;
        $isStatic = $application->settings->is_static;
        $isSpa = $application->settings->is_spa;

        return [
            'name' => $application->name,
            'description' => $application->description,
            'fqdn' => $application->fqdn,
            'gitRepository' => $canViewSecrets ? $application->git_repository : gitUrlWithoutCredentials($application->git_repository),
            'gitBranch' => $application->git_branch,
            'gitCommitSha' => $application->git_commit_sha,
            'installCommand' => $canViewSecrets ? $application->install_command : null,
            'buildCommand' => $canViewSecrets ? $application->build_command : null,
            'startCommand' => $canViewSecrets ? $application->start_command : null,
            'buildPack' => $buildPack,
            'staticImage' => $application->static_image,
            'baseDirectory' => $application->base_directory,
            'publishDirectory' => $application->publish_directory,
            'portsExposes' => $application->ports_exposes,
            'portsMappings' => $application->ports_mappings,
            'customNetworkAliases' => $application->custom_network_aliases,
            'dockerfile' => $canViewSecrets ? $application->dockerfile : null,
            'dockerfileLocation' => $application->dockerfile_location ?? ($buildPack === 'dockerfile' ? '/Dockerfile' : null),
            'dockerfileTargetBuild' => $application->dockerfile_target_build,
            'dockerRegistryImageName' => $application->docker_registry_image_name,
            'dockerRegistryImageTag' => $application->docker_registry_image_tag,
            'dockerComposeLocation' => $application->docker_compose_location,
            'dockerCompose' => $canViewSecrets ? redactLockedValuesInGeneratedCompose($application->docker_compose, $application) : null,
            'dockerComposeRaw' => $canViewSecrets ? $application->docker_compose_raw : null,
            'dockerComposeCustomStartCommand' => $canViewSecrets ? $application->docker_compose_custom_start_command : null,
            'dockerComposeCustomBuildCommand' => $canViewSecrets ? $application->docker_compose_custom_build_command : null,
            'customLabels' => $canViewSecrets ? $application->parseContainerLabels() : null,
            'customDockerRunOptions' => $canViewSecrets ? $application->custom_docker_run_options : null,
            'customDockerBuildOptions' => $canViewSecrets ? $application->custom_docker_build_options : null,
            'preDeploymentCommand' => $canViewSecrets ? $application->pre_deployment_command : null,
            'preDeploymentCommandContainer' => $application->pre_deployment_command_container,
            'postDeploymentCommand' => $canViewSecrets ? $application->post_deployment_command : null,
            'postDeploymentCommandContainer' => $application->post_deployment_command_container,
            'customNginxConfiguration' => $canViewSecrets ? $application->custom_nginx_configuration : null,
            'isHttpBasicAuthEnabled' => $application->is_http_basic_auth_enabled,
            'httpBasicAuthUsername' => $application->http_basic_auth_username,
            'httpBasicAuthPassword' => $canViewSecrets ? $application->http_basic_auth_password : null,
            'httpBasicAuthHashAlgorithm' => ($application->usesArgon2idBasicAuth() ? HttpBasicAuthHashAlgorithm::ARGON2ID : HttpBasicAuthHashAlgorithm::BCRYPT)->value,
            'httpBasicAuthBcryptCost' => $application->http_basic_auth_bcrypt_cost,
            'httpBasicAuthArgon2idMemoryCost' => $application->http_basic_auth_argon2id_memory_cost,
            'httpBasicAuthArgon2idTimeCost' => $application->http_basic_auth_argon2id_time_cost,
            'ipAllowlist' => $application->ip_allowlist,
            'watchPaths' => $application->watch_paths,
            'redirect' => $application->redirect,
            'isStatic' => $isStatic,
            'isSpa' => $isSpa,
            'siteType' => $isStatic ? ($isSpa ? 'spa' : 'static') : 'dynamic',
            'isBuildServerEnabled' => $application->settings->is_build_server_enabled,
            'isPreserveRepositoryEnabled' => $application->settings->is_preserve_repository_enabled,
            'isContainerLabelEscapeEnabled' => $application->settings->is_container_label_escape_enabled,
            'isContainerLabelReadonlyEnabled' => $application->settings->is_container_label_readonly_enabled,
        ];
    }

    /**
     * The PORT environment variable hint of the Networking dialog. With readonly labels disabled, Ports Exposes is
     * read-only and custom labels control proxy routing.
     *
     * @return array{port: mixed, matches: bool, isEmpty: bool}|null
     */
    public static function detectedPortInfo(Application $application): ?array
    {
        if (! $application->settings->is_container_label_readonly_enabled) {
            return null;
        }

        $detectedPort = $application->detectPortFromEnvironment();

        if (! $detectedPort) {
            return null;
        }

        $portsExposesArray = $application->ports_exposes_array;

        return [
            'port' => $detectedPort,
            'matches' => in_array($detectedPort, $portsExposesArray),
            'isEmpty' => empty($portsExposesArray),
        ];
    }

    /**
     * The final Compose build command (preview) with the injected flags.
     */
    public static function composeBuildCommandPreview(Application $application, ?string $command, ?string $baseDirectory, ?string $composeLocation): string
    {
        if (! $command) {
            return '';
        }

        // Normalize baseDirectory to prevent double slashes (e.g., when baseDirectory is '/')
        $normalizedBase = $baseDirectory === '/' ? '' : rtrim((string) $baseDirectory, '/');

        // Use relative path for clarity in preview (e.g., ./backend/docker-compose.yaml)
        // Actual deployment uses absolute path: /artifacts/{deployment_uuid}{base_directory}{docker_compose_location}
        // Build-time env path references ApplicationDeploymentJob::BUILD_TIME_ENV_PATH as source of truth
        $command = injectDockerComposeFlags(
            $command,
            ".{$normalizedBase}{$composeLocation}",
            ApplicationDeploymentJob::BUILD_TIME_ENV_PATH
        );

        // Inject build args if not using build secrets
        if (! $application->settings->use_build_secrets) {
            $buildTimeEnvs = $application->environment_variables()
                ->where('is_buildtime', true)
                ->orderBy('id')
                ->get();

            if ($buildTimeEnvs->isNotEmpty()) {
                $buildArgs = generateDockerBuildArgs($buildTimeEnvs);
                $buildArgsString = $buildArgs->implode(' ');

                $command = injectDockerComposeBuildArgs($command, $buildArgsString);
            }
        }

        return $command;
    }

    /**
     * The final Compose start command (preview) with the injected flags.
     */
    public static function composeStartCommandPreview(?string $command, ?string $baseDirectory, ?string $composeLocation): string
    {
        if (! $command) {
            return '';
        }

        // Normalize baseDirectory to prevent double slashes (e.g., when baseDirectory is '/')
        $normalizedBase = $baseDirectory === '/' ? '' : rtrim((string) $baseDirectory, '/');

        // Use relative path for clarity in preview (e.g., ./backend/docker-compose.yaml)
        // Placeholder {workdir}/.env shows it's the workdir .env file (runtime env, not build-time)
        return injectDockerComposeFlags(
            $command,
            ".{$normalizedBase}{$composeLocation}",
            '{workdir}/.env'
        );
    }

    /**
     * The stored Compose domains, keyed by the form keys of the service names (dots and dashes become underscores).
     * When twin keys exist, a filled domain wins over a blank one.
     *
     * @param  array<string, mixed>  $domains
     * @return array<string, mixed>
     */
    public static function composeDomainsForForm(array $domains): array
    {
        $sanitizedDomains = [];

        foreach ($domains as $serviceName => $domain) {
            $sanitizedKey = normalizeComposeServiceName((string) $serviceName);
            if (! array_key_exists($sanitizedKey, $sanitizedDomains)) {
                $sanitizedDomains[$sanitizedKey] = $domain;

                continue;
            }

            $existing = $sanitizedDomains[$sanitizedKey];
            if (is_object($existing)) {
                $existing = (array) $existing;
            }
            if (is_object($domain)) {
                $domain = (array) $domain;
            }
            if (! is_array($existing)) {
                $existing = ['domain' => $existing];
            }
            if (! is_array($domain)) {
                $domain = ['domain' => $domain];
            }

            $merged = array_merge($existing, $domain);
            $merged['domain'] = preferComposeDomainValue(
                $existing['domain'] ?? null,
                false,
                $domain['domain'] ?? null,
                false,
            );
            $sanitizedDomains[$sanitizedKey] = $merged;
        }

        return $sanitizedDomains;
    }

    /**
     * Hosts that only the manual labels route: they stop working when Coolify makes the labels from the domains.
     *
     * @return list<string>
     */
    public static function labelHostsLostOnManagedLabels(Application $application): array
    {
        $domainHosts = collect($application->fqdns)
            ->map(fn (string $url) => strtolower((string) parse_url(trim($url), PHP_URL_HOST)))
            ->all();

        return collect($application->proxyLabelUrls() ?? [])
            ->reject(fn (string $url) => in_array(strtolower((string) parse_url($url, PHP_URL_HOST)), $domainHosts, true))
            ->values()
            ->all();
    }
}
