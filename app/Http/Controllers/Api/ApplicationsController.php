<?php

namespace App\Http\Controllers\Api;

use App\Actions\Application\CleanupPreviewDeployment;
use App\Actions\Application\GetRollbackImages;
use App\Actions\Application\LoadComposeFile;
use App\Actions\Application\LookupGitAppRepository;
use App\Actions\Application\StopApplication;
use App\Actions\Domains\DomainUrls;
use App\Actions\EnvironmentVariable\DeleteEnvironmentVariable;
use App\Actions\EnvironmentVariable\UpdateEnvironmentVariable;
use App\Actions\ResourceStorage\DeletePersistentVolume;
use App\Actions\ResourceStorage\FileStorageMount;
use App\Actions\ResourceStorage\UpdatePersistentVolume;
use App\Actions\Shared\ResourceServerOperations;
use App\Enums\BuildPackTypes;
use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Enums\LoadBalancerStrategy;
use App\Exceptions\GithubAppException;
use App\Http\Controllers\Api\Concerns\HandlesTerminalApi;
use App\Http\Controllers\Controller;
use App\Jobs\DeleteResourceJob;
use App\Jobs\ServerStorageSaveJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\ApplicationSetting;
use App\Models\EnvironmentVariable;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Rules\DockerImageFormat;
use App\Rules\ValidGitBranch;
use App\Rules\ValidGitRepositoryUrl;
use App\Services\Access\BuildServerAccess;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Services\Dns\ResourceDnsRecords;
use App\Services\Dns\ServerDnsAddresses;
use App\Services\DockerImageParser;
use App\Support\DomainPortOverrides;
use App\Support\ValidationPatterns;
use Illuminate\Database\QueryException;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\Exceptions\HttpResponseException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Process\Exceptions\ProcessTimedOutException;
use Illuminate\Support\Arr;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use OpenApi\Attributes as OA;
use Spatie\Url\Url;

class ApplicationsController extends Controller
{
    use Concerns\HandlesTagsApi;
    use Concerns\RequiresDeployAbility;
    use Concerns\RequiresDeployForOutsideHostPaths;
    use HandlesTerminalApi;

    private const APPLICATION_SETTING_FIELDS = [
        'is_git_submodules_enabled',
        'is_git_lfs_enabled',
        'is_git_shallow_clone_enabled',
        'is_auto_cancel_queued_deployments_enabled',
        'is_auto_cancel_building_deployments_enabled',
        'disable_build_cache',
        'inject_build_args_to_dockerfile',
        'include_source_commit_in_build',
        'include_network_hosts_in_build',
        'is_env_sorting_enabled',
        'redact_all_env_values_in_logs',
        'include_coolify_default_variables',
        'is_pr_deployments_public_enabled',
        'is_pr_deployments_public_approval_required',
        'use_production_values_in_previews',
        'stop_grace_period',
        'rolling_update_drain_seconds',
        'docker_images_to_keep',
        'is_gzip_enabled',
        'is_stripprefix_enabled',
        'is_permanent_redirect_enabled',
        'traefik_certificate_resolver',
        'is_container_label_readonly_enabled',
        'is_raw_compose_deployment_enabled',
        'is_log_drain_enabled',
        'is_gpu_enabled',
        'gpu_driver',
        'gpu_count',
        'gpu_device_ids',
        'gpu_options',
        'is_consistent_container_name_enabled',
        'custom_internal_name',
        'custom_container_name_prefix',
        'is_image_scan_enabled',
    ];

    private const BOOLEAN_APPLICATION_SETTING_FIELDS = [
        'is_git_submodules_enabled',
        'is_git_lfs_enabled',
        'is_git_shallow_clone_enabled',
        'is_auto_cancel_queued_deployments_enabled',
        'is_auto_cancel_building_deployments_enabled',
        'disable_build_cache',
        'inject_build_args_to_dockerfile',
        'include_source_commit_in_build',
        'include_network_hosts_in_build',
        'is_env_sorting_enabled',
        'redact_all_env_values_in_logs',
        'include_coolify_default_variables',
        'is_pr_deployments_public_enabled',
        'is_pr_deployments_public_approval_required',
        'use_production_values_in_previews',
        'is_gzip_enabled',
        'is_stripprefix_enabled',
        'is_permanent_redirect_enabled',
        'is_container_label_readonly_enabled',
        'is_raw_compose_deployment_enabled',
        'is_log_drain_enabled',
        'is_gpu_enabled',
        'is_consistent_container_name_enabled',
        'is_image_scan_enabled',
    ];

    protected function findTaggableResource(string $uuid, int|string $teamId): mixed
    {
        return Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $uuid)->first();
    }

    protected function tagResourceNotFoundMessage(): string
    {
        return 'Application not found.';
    }

    private function exposeFileStorageContentIfAllowed(LocalFileVolume|LocalPersistentVolume $storage): LocalFileVolume|LocalPersistentVolume
    {
        if (canReadResourceSecretsFromApi($storage->resource)) {
            $storage->makeVisible(['content']);
        }

        return $storage;
    }

    private function removeSensitiveData($application)
    {
        $application->makeHidden([
            'id',
            'resourceable',
            'resourceable_id',
            'resourceable_type',
        ]);
        if (canReadResourceSecretsFromApi($application)) {
            $application->makeVisible([
                ...Application::COMMAND_AND_CONFIGURATION_ATTRIBUTES,
                'custom_labels',
                'dockerfile',
                'docker_compose',
                'docker_compose_raw',
                'manual_webhook_secret_bitbucket',
                'manual_webhook_secret_gitea',
                'manual_webhook_secret_github',
                'manual_webhook_secret_gitlab',
                'http_basic_auth_password',
                'value',
                'real_value',
            ]);
            if (canReadServerSecretsFromApi()) {
                $this->exposeNestedServerSecrets($application);
            }
        } else {
            $application->makeHidden([
                'private_key_id',
            ]);
        }

        if ($application->is_shown_once ?? false) {
            $application->makeHidden(['value', 'real_value']);
        }

        if ($application->relationLoaded('settings')) {
            $application->settings?->makeHidden(['id', 'application_id', 'created_at', 'updated_at']);
        }

        return redactLockedApiResourceValues($application, serializeApiResponse($application));
    }

    private function applicationSettingsFromRequest(Request $request): array
    {
        $settings = [];

        foreach (self::APPLICATION_SETTING_FIELDS as $field) {
            if (! array_key_exists($field, $request->all())) {
                continue;
            }

            $settings[$field] = in_array($field, self::BOOLEAN_APPLICATION_SETTING_FIELDS, true)
                ? $request->boolean($field)
                : $request->input($field);
        }

        if (array_key_exists('custom_container_name_prefix', $settings) && is_scalar($settings['custom_container_name_prefix'] ?? '')) {
            $settings['custom_container_name_prefix'] = str($settings['custom_container_name_prefix'])->slug()->value() ?: null;
        }

        // Container names use custom_internal_name only with consistent container naming, so a name sent alone turns it on.
        if (filled($settings['custom_internal_name'] ?? null) && ! array_key_exists('is_consistent_container_name_enabled', $settings)) {
            $settings['is_consistent_container_name_enabled'] = true;
        }

        return $settings;
    }

    private function containerNamePrefixValidationResponse(array $settings, Server $server, ?Application $application = null): ?JsonResponse
    {
        $prefix = $settings['custom_container_name_prefix'] ?? null;
        if (! is_null($prefix) && ! is_string($prefix)) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['custom_container_name_prefix' => ['The custom container name prefix field must be a string.']],
            ], 422);
        }
        if (! filled($prefix) || ! ApplicationSetting::isContainerNamePrefixInUse($prefix, $server, $application?->id)) {
            return null;
        }

        return response()->json([
            'message' => 'Validation failed.',
            'errors' => ['custom_container_name_prefix' => ['This container name prefix is already in use by another application.']],
        ], 422);
    }

    /**
     * Container names honor custom_internal_name only with consistent container naming, so reject a name sent while the request turns it off.
     */
    private function customInternalNameValidationResponse(array $settings, Server $server, ?Application $application = null): ?JsonResponse
    {
        $name = $settings['custom_internal_name'] ?? null;
        if (! filled($name)) {
            return null;
        }
        if (! ($settings['is_consistent_container_name_enabled'] ?? true)) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['custom_internal_name' => ['Set is_consistent_container_name_enabled to true to use custom_internal_name. Coolify ignores the custom internal name while consistent container naming is turned off.']],
            ], 422);
        }
        // A deployment removes the container with this name, so it must be free on the server.
        if (is_string($name) && $name !== $application?->settings->custom_internal_name && ApplicationSetting::isContainerNamePrefixInUse($name, $server, $application?->id)) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['custom_internal_name' => ['This custom container name is already in use by another application on this server.']],
            ], 422);
        }

        return null;
    }

    /**
     * A site from uploaded archives builds only from the archive, so the build and Git fields do not apply.
     */
    private function archiveSiteFieldsResponse(Application $application, Request $request): ?JsonResponse
    {
        if (! $application->is_archive_source) {
            return null;
        }
        $fields = collect(array_keys($request->all()))->filter(fn (string $field): bool => Str::startsWith($field, ['git_', 'dockerfile']) || in_array($field, [
            'build_pack', 'install_command', 'build_command', 'start_command', 'base_directory', 'publish_directory',
            'pre_deployment_command', 'pre_deployment_command_container', 'post_deployment_command', 'post_deployment_command_container',
            'custom_docker_run_options', 'custom_docker_build_options', 'static_image',
        ], true));
        if ($fields->isEmpty()) {
            return null;
        }

        return response()->json([
            'message' => 'Validation failed.',
            'errors' => $fields->mapWithKeys(fn (string $field): array => [$field => ['Archive sites do not use this field.']])->all(),
        ], 422);
    }

    private function archiveSiteEnvironmentVariablesResponse(Application $application): ?JsonResponse
    {
        if (! $application->is_archive_source) {
            return null;
        }

        return response()->json(['message' => 'Archive sites do not use environment variables.'], 422);
    }

    private function replicasValidationResponse(Request $request, Application $application): ?JsonResponse
    {
        if ((int) $request->input('replicas') <= 1 || ! ($reason = $application->replicasUnavailableReason())) {
            return null;
        }

        return response()->json([
            'message' => 'Validation failed.',
            'errors' => ['replicas' => [$reason]],
        ], 422);
    }

    private function loadBalancerValidationResponse(Request $request, Application $application): ?JsonResponse
    {
        $strategy = LoadBalancerStrategy::tryFrom((string) $request->input('load_balancer_strategy'));
        if ($strategy === null || $strategy === $application->load_balancer_strategy || ! ($reason = $application->loadBalancer()->strategyUnavailableReason($strategy))) {
            return null;
        }

        return response()->json([
            'message' => 'Validation failed.',
            'errors' => ['load_balancer_strategy' => [$reason]],
        ], 422);
    }

    private function sharedImageNameValidationResponse(Application $application): ?JsonResponse
    {
        if ($application->resourceUsingSameImageOutsideAccess(auth()->user())) {
            return response()->json(['message' => $application->imageOutsideAccessMessage()], 403);
        }
        $otherApplication = $application->otherApplicationBuildingSameImage();
        if (! $otherApplication) {
            return null;
        }

        return response()->json([
            'message' => 'Validation failed.',
            'errors' => ['docker_registry_image_name' => [$application->sharedImageNameMessage($otherApplication)]],
        ], 422);
    }

    private function applyApplicationSettings(Application $application, array $settings): void
    {
        if ($settings === []) {
            return;
        }

        $wasLabelManagementEnabled = $application->settings->is_container_label_readonly_enabled;

        $application->settings->fill($settings)->save();

        $regenerateLabels = ! $application->wasRecentlyCreated
            && $application->settings->is_container_label_readonly_enabled
            && (! $wasLabelManagementEnabled
                || array_key_exists('is_gzip_enabled', $settings)
                || array_key_exists('is_stripprefix_enabled', $settings)
                || array_key_exists('is_permanent_redirect_enabled', $settings)
                || array_key_exists('traefik_certificate_resolver', $settings));

        if ($regenerateLabels) {
            $application->custom_labels = str(implode('|coolify|', generateLabelsApplication($application)))->replace('|coolify|', "\n");
            $application->save();
        }
    }

    private function extraApplicationFieldMessage(string $field): string
    {
        return $field === 'fqdn' ? 'Use the domains field to set application URLs.' : 'This field is not allowed.';
    }

    /**
     * Finds the running container to run a terminal command in. Each scanned server counts once
     * toward its terminal rate limit, and its `docker ps` runs in a concurrency slot of the server.
     */
    private function resolveApplicationTerminalTarget(Application $application, Request $request, int $teamId): array|JsonResponse
    {
        $requestedServerUuid = $request->string('server_uuid')->value();
        $requestedContainer = $request->string('container')->value();
        $pullRequestId = $request->filled('pull_request_id') ? $request->integer('pull_request_id') : null;

        if ($requestedContainer !== '' && ! ValidationPatterns::isValidContainerName($requestedContainer)) {
            return response()->json(['message' => 'Invalid container name.'], 422);
        }

        $application->loadMissing(['destination.server', 'additional_servers']);
        $servers = collect([$application->destination?->server])
            ->merge($application->additional_servers)
            ->filter(fn ($server) => $server !== null && (int) $server->team_id === $teamId)
            ->unique('id')
            ->values();

        if ($requestedServerUuid !== '') {
            $servers = $servers->filter(fn ($server) => $server->uuid === $requestedServerUuid)->values();
            if ($servers->isEmpty()) {
                return response()->json(['message' => 'Server not found for this application.'], 404);
            }
        }

        if ($servers->isNotEmpty() && $servers->every(fn ($server) => $server->isSwarm())) {
            return response()->json(['message' => 'The terminal API does not support Docker Swarm applications.'], 422);
        }
        $servers = $servers->reject(fn ($server) => $server->isSwarm())->values();

        $runningContainers = collect();
        $disabledServers = collect();
        foreach ($servers as $server) {
            if ($this->isTerminalDisabledOn($server)) {
                $disabledServers->push($server);

                continue;
            }

            $rateLimitResponse = $this->enforceTerminalServerRateLimit($server, $teamId);
            if ($rateLimitResponse instanceof JsonResponse) {
                return $rateLimitResponse;
            }

            $containers = $this->runInTerminalServerSlot($server, $teamId, self::TERMINAL_COMMAND_TIMEOUT, fn () => getCurrentApplicationContainerStatus(
                $server,
                $application,
                $pullRequestId,
                includePullrequests: $pullRequestId === null,
            ));
            if ($containers instanceof JsonResponse) {
                return $containers;
            }

            $containers
                ->filter(fn ($container) => data_get($container, 'State') === 'running')
                ->each(function ($container) use ($runningContainers, $server) {
                    $runningContainers->push([
                        'server' => $server,
                        'container' => data_get($container, 'Names'),
                    ]);
                });
        }

        if ($runningContainers->isEmpty()) {
            if ($servers->count() > 0 && $disabledServers->count() === $servers->count()) {
                return response()->json(['message' => 'Terminal access is disabled on this server.'], 403);
            }

            return response()->json(['message' => 'No running application containers found.'], 404);
        }

        if ($requestedContainer !== '') {
            $matchingTargets = $runningContainers
                ->where('container', $requestedContainer)
                ->values();

            if ($matchingTargets->isEmpty()) {
                return response()->json(['message' => 'Container not found for this application.'], 404);
            }

            if ($matchingTargets->count() > 1) {
                return response()->json([
                    'message' => 'Multiple servers contain this container. Specify a server_uuid.',
                    'containers' => $matchingTargets->map(fn ($target) => [
                        'server_uuid' => $target['server']->uuid,
                        'container' => $target['container'],
                    ]),
                ], 422);
            }

            return $matchingTargets->first();
        }

        if ($runningContainers->count() > 1) {
            return response()->json([
                'message' => 'Multiple running containers found. Specify a container.',
                'containers' => $runningContainers->map(fn ($target) => [
                    'server_uuid' => $target['server']->uuid,
                    'container' => $target['container'],
                ])->values(),
            ], 422);
        }

        return $runningContainers->first();
    }

    private function applicationDockerExecCommand(Server $server, string $container, string $command, int $timeout): string
    {
        $dockerCommand = 'docker exec '.escapeshellarg($container).' '.$this->withRemoteTimeout($command, $timeout);

        if ($server->isNonRoot()) {
            return "sudo {$dockerCommand}";
        }

        return $dockerCommand;
    }

    /**
     * Expose sensitive fields on eager-loaded nested Server + ServerSetting
     * relations for tokens that can read server secrets (`canReadServerSecretsFromApi()`).
     * Models hide these by default via $hidden; this re-exposes them per-request.
     */
    private function exposeNestedServerSecrets($model): void
    {
        $server = $model->destination?->server ?? null;
        if (! $server) {
            return;
        }
        $settings = $server->settings ?? null;
        if ($settings) {
            $settings->makeVisible([
                'sentinel_token',
                'sentinel_custom_url',
                'logdrain_config',
            ]);
        }
    }

    #[OA\Get(
        summary: 'List',
        description: 'List all applications.',
        path: '/applications',
        operationId: 'list-applications',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'tag', in: 'query', description: 'Filter applications by tag name.', required: false, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'project_uuid', in: 'query', description: 'Filter applications by project UUID.', required: false, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'environment_uuid', in: 'query', description: 'Filter applications by environment UUID.', required: false, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'server_uuid', in: 'query', description: 'Filter applications by the UUID of the server they are deployed to.', required: false, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'status', in: 'query', description: 'Filter applications by status (case-insensitive substring, for example running or exited).', required: false, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'name', in: 'query', description: 'Filter applications by name (case-insensitive substring).', required: false, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(ref: '#/components/parameters/Page'),
            new OA\Parameter(ref: '#/components/parameters/PerPage'),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Get all applications. An unknown project, environment, or server UUID gives an empty list.',
                headers: [new OA\Header(header: 'X-Total-Count', ref: '#/components/headers/X-Total-Count')],
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'array',
                            items: new OA\Items(ref: '#/components/schemas/Application')
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function applications(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $validator = Validator::make($request->query(), [
            'tag' => ['nullable', 'string', 'max:255'],
            'project_uuid' => ['nullable', 'string', 'max:255'],
            'environment_uuid' => ['nullable', 'string', 'max:255'],
            'server_uuid' => ['nullable', 'string', 'max:255'],
            'status' => ['nullable', 'string', 'max:255'],
            'name' => ['nullable', 'string', 'max:255'],
        ] + apiPaginationRules());
        if ($validator->fails()) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $validator->errors(),
            ], 422);
        }
        $validated = $validator->validated();

        $applicationRelations = canReadServerSecretsFromApi()
            ? ['destination.server.settings']
            : [];

        $query = Application::ownedByCurrentTeamAPI($teamId)
            ->with($applicationRelations)
            ->applyListFilters($teamId, Arr::only($validated, ['tag', 'project_uuid', 'environment_uuid', 'server_uuid', 'status', 'name']))
            ->orderBy('id');

        [$applications, $headers] = apiPaginate($query, $request);

        return response()->json($applications->map(fn ($application) => $this->removeSensitiveData($application)), 200, $headers);
    }

    #[OA\Post(
        summary: 'Create (Public)',
        description: 'Create new application based on a public git repository.',
        path: '/applications/public',
        operationId: 'create-public-application',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        requestBody: new OA\RequestBody(
            description: 'Application object that needs to be created.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['project_uuid', 'server_uuid', 'git_repository', 'git_branch', 'build_pack'],
                        properties: [
                            'project_uuid' => ['type' => 'string', 'description' => 'The project UUID.'],
                            'server_uuid' => ['type' => 'string', 'description' => 'The server UUID.'],
                            'environment_name' => ['type' => 'string', 'description' => 'The environment name. You need to provide at least one of environment_name or environment_uuid.'],
                            'environment_uuid' => ['type' => 'string', 'description' => 'The environment UUID. You need to provide at least one of environment_name or environment_uuid.'],
                            'git_repository' => ['type' => 'string', 'description' => 'The git repository URL.'],
                            'git_branch' => ['type' => 'string', 'description' => 'The git branch.'],
                            'git_https_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTPS access to a private repository on a custom Git host (not github.com).'],
                            'git_https_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password or access token for HTTPS access to a private repository on a custom Git host (not github.com). It is stored encrypted and never returned.'],
                            'build_pack' => ['type' => 'string', 'enum' => ['nixpacks', 'railpack', 'static', 'dockerfile', 'dockercompose'], 'description' => 'The build pack type.'],
                            'ports_exposes' => ['type' => 'string', 'description' => 'The ports to expose.'],
                            'destination_uuid' => ['type' => 'string', 'description' => 'The destination UUID.'],
                            'name' => ['type' => 'string', 'description' => 'The application name.'],
                            'description' => ['type' => 'string', 'description' => 'The application description.'],
                            'domains' => ['type' => 'string', 'description' => 'The application URLs in a comma-separated list.'],
                            'noindex_domains' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'The subset of the application domains served with an X-Robots-Tag: noindex, nofollow response header, keeping them out of search engines. Entries that are not among the application domains are ignored.'],
                            'git_commit_sha' => ['type' => 'string', 'description' => 'The git commit SHA.'],
                            'docker_registry_image_name' => ['type' => 'string', 'description' => 'The docker registry image name.'],
                            'docker_registry_image_tag' => ['type' => 'string', 'description' => 'The docker registry image tag.'],
                            'is_static' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is static.'],
                            'is_spa' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is a single-page application (SPA). Only relevant when is_static is true.'],
                            'is_auto_deploy_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if auto-deploy is enabled on git push. Defaults to true.'],
                            'is_force_https_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if HTTPS is forced. Defaults to true.'],
                            'is_preview_deployments_enabled' => ['type' => 'boolean', 'description' => 'Enable preview deployments for pull requests.'],
                            'static_image' => ['type' => 'string', 'enum' => ['nginx:alpine'], 'description' => 'The static image.'],
                            'install_command' => ['type' => 'string', 'description' => 'The install command.'],
                            'build_command' => ['type' => 'string', 'description' => 'The build command.'],
                            'start_command' => ['type' => 'string', 'description' => 'The start command.'],
                            'ports_mappings' => ['type' => 'string', 'description' => 'The ports mappings.'],
                            'base_directory' => ['type' => 'string', 'description' => 'The base directory for all commands.'],
                            'publish_directory' => ['type' => 'string', 'description' => 'The publish directory.'],
                            'health_check_enabled' => ['type' => 'boolean', 'description' => 'Health check enabled.'],
                            'health_check_path' => ['type' => 'string', 'description' => 'Health check path.'],
                            'health_check_port' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check port.'],
                            'health_check_host' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check host.'],
                            'health_check_method' => ['type' => 'string', 'description' => 'Health check method.'],
                            'health_check_return_code' => ['type' => 'integer', 'description' => 'Health check return code.'],
                            'health_check_scheme' => ['type' => 'string', 'description' => 'Health check scheme.'],
                            'health_check_response_text' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check response text.'],
                            'health_check_interval' => ['type' => 'integer', 'description' => 'Health check interval in seconds.'],
                            'health_check_timeout' => ['type' => 'integer', 'description' => 'Health check timeout in seconds.'],
                            'health_check_retries' => ['type' => 'integer', 'description' => 'Health check retries count.'],
                            'health_check_start_period' => ['type' => 'integer', 'description' => 'Health check start period in seconds.'],
                            'limits_memory' => ['type' => 'string', 'description' => 'Memory limit.'],
                            'limits_memory_swap' => ['type' => 'string', 'description' => 'Memory swap limit.'],
                            'limits_memory_swappiness' => ['type' => 'integer', 'description' => 'Memory swappiness.'],
                            'limits_memory_reservation' => ['type' => 'string', 'description' => 'Memory reservation.'],
                            'limits_cpus' => ['type' => 'string', 'description' => 'CPU limit.'],
                            'limits_cpuset' => ['type' => 'string', 'nullable' => true, 'description' => 'CPU set.'],
                            'limits_cpu_shares' => ['type' => 'integer', 'description' => 'CPU shares.'],
                            'custom_labels' => ['type' => 'string', 'description' => 'Custom labels.'],
                            'replicas' => ['type' => 'integer', 'minimum' => 1, 'maximum' => Application::MAX_REPLICAS, 'description' => 'Number of containers on one server. Not used by the dockercompose build pack.'],
                            'load_balancer_strategy' => ['type' => 'string', 'enum' => ['round_robin', 'least_connections', 'least_time', 'client_ip'], 'description' => 'How the proxy picks a replica for a request. Not used by the dockercompose build pack.'],
                            'is_sticky_session_enabled' => ['type' => 'boolean', 'description' => 'Keep a visitor on one replica with a cookie.'],
                            'sticky_session_cookie_name' => ['type' => 'string', 'description' => 'Name of the sticky session cookie. Lowercase letters, digits, - and _, starting with a letter.'],
                            'sticky_session_max_age' => ['type' => 'integer', 'nullable' => true, 'minimum' => Application::MIN_STICKY_SESSION_MAX_AGE, 'maximum' => Application::MAX_STICKY_SESSION_MAX_AGE, 'description' => 'Seconds that the sticky session cookie lasts. Null lasts until the browser closes.'],
                            'custom_docker_run_options' => ['type' => 'string', 'description' => 'Custom docker run options.'],
                            'custom_docker_build_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker build options, for example --cache-from and --cache-to. Supports the {{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, and {{SOURCE_COMMIT}} placeholders.'],
                            'post_deployment_command' => ['type' => 'string', 'description' => 'Post deployment command.'],
                            'post_deployment_command_container' => ['type' => 'string', 'description' => 'Post deployment command container.'],
                            'pre_deployment_command' => ['type' => 'string', 'description' => 'Pre deployment command.'],
                            'pre_deployment_command_container' => ['type' => 'string', 'description' => 'Pre deployment command container.'],
                            'manual_webhook_secret_github' => ['type' => 'string', 'description' => 'Manual webhook secret for Github. Needs the deploy ability.'],
                            'manual_webhook_secret_gitlab' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitlab. Needs the deploy ability.'],
                            'manual_webhook_secret_bitbucket' => ['type' => 'string', 'description' => 'Manual webhook secret for Bitbucket. Needs the deploy ability.'],
                            'manual_webhook_secret_gitea' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitea. Needs the deploy ability.'],
                            'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'How to set redirect with Traefik / Caddy. www<->non-www.', 'enum' => ['www', 'non-www', 'both']],
                            // 'github_app_uuid' => ['type' => 'string', 'description' => 'The Github App UUID.'],
                            'instant_deploy' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application should be deployed instantly.'],
                            'dockerfile' => ['type' => 'string', 'description' => 'The Dockerfile content.'],
                            'dockerfile_location' => ['type' => 'string', 'description' => 'The Dockerfile location in the repository.'],
                            'dockerfile_target_build' => ['type' => 'string', 'nullable' => true, 'description' => 'The Docker build target (stage) in the Dockerfile.'],
                            'docker_compose_location' => ['type' => 'string', 'description' => 'The Docker Compose location.'],
                            'docker_compose_custom_start_command' => ['type' => 'string', 'description' => 'The Docker Compose custom start command.'],
                            'docker_compose_custom_build_command' => ['type' => 'string', 'description' => 'The Docker Compose custom build command.'],
                            'docker_compose_domains' => [
                                'type' => 'array',
                                'description' => 'Array of URLs to be applied to containers of a dockercompose application.',
                                'items' => new OA\Schema(
                                    type: 'object',
                                    properties: [
                                        'name' => ['type' => 'string', 'description' => 'The service name as defined in docker-compose.'],
                                        'domain' => ['type' => 'string', 'description' => 'Comma-separated list of URLs (e.g. "https://app.coolify.io,https://app2.coolify.io")'],
                                        'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'Per-service www/non-www redirect for this compose service.', 'enum' => ['www', 'non-www', 'both']],
                                    ],
                                ),
                            ],
                            'watch_paths' => ['type' => 'string', 'description' => 'Watch path patterns, one per line (newline-separated). Commas do not separate patterns.'],
                            'use_build_server' => ['type' => 'boolean', 'nullable' => true, 'description' => 'Use build server.'],
                            'use_build_secrets' => ['type' => 'boolean', 'default' => true, 'description' => 'Use Docker Build Secrets for build-time environment variables.'],
                            'is_git_submodules_enabled' => ['type' => 'boolean', 'description' => 'Clone Git submodules.'],
                            'is_git_lfs_enabled' => ['type' => 'boolean', 'description' => 'Enable Git LFS.'],
                            'is_git_shallow_clone_enabled' => ['type' => 'boolean', 'description' => 'Use a shallow Git clone.'],
                            'is_auto_cancel_queued_deployments_enabled' => ['type' => 'boolean', 'description' => 'Cancel older queued webhook deployments when a newer push arrives. Default: true.'],
                            'is_auto_cancel_building_deployments_enabled' => ['type' => 'boolean', 'description' => 'Also stop an older webhook deployment that is still building when a newer push arrives. A deployment that already started to replace containers always finishes. This also cancels queued webhook deployments. Default: false.'],
                            'disable_build_cache' => ['type' => 'boolean', 'description' => 'Disable the build cache.'],
                            'inject_build_args_to_dockerfile' => ['type' => 'boolean', 'description' => 'Inject build arguments into the Dockerfile build.'],
                            'include_source_commit_in_build' => ['type' => 'boolean', 'description' => 'Include the source commit in the build.'],
                            'include_network_hosts_in_build' => ['type' => 'boolean', 'description' => 'Add the containers of the destination network as build hosts.'],
                            'is_env_sorting_enabled' => ['type' => 'boolean', 'description' => 'Sort environment variables.'],
                            'redact_all_env_values_in_logs' => ['type' => 'boolean', 'description' => 'Redact all environment variable values in logs. When false, only locked (shown once) values are redacted. Requires team admin permissions.'],
                            'include_coolify_default_variables' => ['type' => 'boolean', 'default' => true, 'description' => 'Add the predefined COOLIFY_* variables (COOLIFY_URL, COOLIFY_FQDN, ...) to the environment. Requires team admin permissions. Redeploy to apply it.'],
                            'is_pr_deployments_public_enabled' => ['type' => 'boolean', 'description' => 'Make pull request deployments public.'],
                            'is_pr_deployments_public_approval_required' => ['type' => 'boolean', 'default' => true, 'description' => 'With public pull request deployments, each commit of a pull request from a fork waits for an admin to approve it. Set to false to deploy fork pull requests without approval.'],
                            'use_production_values_in_previews' => ['type' => 'boolean', 'description' => 'Copy the value of a new production environment variable to its preview copy. When false, the preview copy is empty and previews do not get preview variables that still have the production value. Default: true.'],
                            'stop_grace_period' => ['type' => 'integer', 'nullable' => true, 'minimum' => 1, 'maximum' => 3600, 'description' => 'Container stop grace period in seconds.'],
                            'rolling_update_drain_seconds' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 300, 'description' => 'Seconds to wait after the new container is healthy before old containers stop during a rolling update. 0 turns the wait off. Default: 5.'],
                            'docker_images_to_keep' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 100, 'description' => 'Number of Docker images to retain.'],
                            'is_gzip_enabled' => ['type' => 'boolean', 'description' => 'Enable gzip compression.'],
                            'is_stripprefix_enabled' => ['type' => 'boolean', 'description' => 'Enable path prefix stripping.'],
                            'is_permanent_redirect_enabled' => ['type' => 'boolean', 'description' => 'Use permanent redirects (301/308) instead of temporary (302/307) for the HTTP to HTTPS and www redirects. Defaults to false.'],
                            'traefik_certificate_resolver' => ['type' => 'string', 'nullable' => true, 'description' => 'Traefik certificate resolver for this application. Null uses the server setting, "none" uses no resolver.'],
                            'is_container_label_readonly_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Let Coolify manage the container labels. True regenerates custom_labels from domains, redirect, and proxy settings. False keeps custom_labels as you set them: domains, redirect, and basic auth changes then do not change the labels.'],
                            'is_raw_compose_deployment_enabled' => ['type' => 'boolean', 'description' => 'Deploy the raw Docker Compose definition.'],
                            'is_log_drain_enabled' => ['type' => 'boolean', 'description' => 'Enable log drain for the application.'],
                            'is_gpu_enabled' => ['type' => 'boolean', 'description' => 'Enable GPU support.'],
                            'gpu_driver' => ['type' => 'string', 'description' => 'GPU driver name.'],
                            'gpu_count' => ['type' => 'string', 'nullable' => true, 'description' => 'Number of GPUs to allocate.'],
                            'gpu_device_ids' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated GPU device IDs.'],
                            'gpu_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Additional GPU options.'],
                            'is_consistent_container_name_enabled' => ['type' => 'boolean', 'description' => 'Use a consistent container name across deployments.'],
                            'is_image_scan_enabled' => ['type' => 'boolean', 'description' => 'Scan the images of the application for vulnerabilities. Needs image scanning on the server. Default true.'],
                            'custom_internal_name' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom internal container name. Turns is_consistent_container_name_enabled on when that field is not sent; sending it as false together with a name returns 422.'],
                            'custom_container_name_prefix' => ['type' => 'string', 'nullable' => true, 'description' => 'Prefix for generated container names (prefix-20260908T141530). Slugified and unique across the instance.'],
                            'preview_url_template' => ['type' => 'string', 'description' => 'Preview URL template.'],
                            'max_restart_count' => ['type' => 'integer', 'minimum' => 0, 'description' => 'Maximum container restart count before stopping.'],
                            'is_http_basic_auth_enabled' => ['type' => 'boolean', 'description' => 'HTTP Basic Authentication enabled.'],
                            'http_basic_auth_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTP Basic Authentication'],
                            'http_basic_auth_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password for HTTP Basic Authentication'],
                            'http_basic_auth_hash_algorithm' => ['type' => 'string', 'enum' => ['bcrypt', 'argon2id'], 'default' => 'bcrypt', 'description' => 'Hash algorithm for the HTTP Basic Authentication password. Argon2id needs the Caddy proxy, version 2.11 or newer.'],
                            'http_basic_auth_bcrypt_cost' => ['type' => 'integer', 'minimum' => 4, 'maximum' => 14, 'default' => 10, 'description' => 'Bcrypt cost for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_memory_cost' => ['type' => 'integer', 'minimum' => 8192, 'maximum' => 262144, 'default' => 65536, 'description' => 'Argon2id memory cost in KiB for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_time_cost' => ['type' => 'integer', 'minimum' => 1, 'maximum' => 12, 'default' => 4, 'description' => 'Argon2id time cost (iterations) for the HTTP Basic Authentication password.'],
                            'ip_allowlist' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated IP addresses or CIDR ranges allowed to reach the application through the proxy. Empty allows everyone.'],
                            'connect_to_docker_network' => ['type' => 'boolean', 'description' => 'The flag to connect the service to the predefined Docker network.'],
                            'force_domain_override' => ['type' => 'boolean', 'description' => 'Force domain usage even if conflicts are detected. Default is false.'],
                            'autogenerate_domain' => ['type' => 'boolean', 'default' => true, 'description' => 'If true and domains is empty, auto-generate a domain using the server\'s wildcard domain or sslip.io fallback. Ignored for the dockercompose build pack, which uses docker_compose_domains. Default: true.'],
                            'is_container_label_escape_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Escape special characters in labels. By default, $ (and other chars) is escaped. So if you write $ in the labels, it will be saved as $$. If you want to use env variables inside the labels, turn this off.'],
                            'tags' => ['type' => 'array', 'items' => new OA\Items(type: 'string'), 'description' => 'Tags to assign to the application.'],
                            'is_preserve_repository_enabled' => ['type' => 'boolean', 'default' => false, 'description' => 'Preserve repository during deployment.'],
                        ],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Application created successfully.',
                content: new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'uuid' => ['type' => 'string'],
                        ]
                    )
                )
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 403,
                description: 'The token needs the deploy ability to set a manual webhook secret.',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 409,
                description: 'Domain conflicts detected.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Domain conflicts detected. Use force_domain_override=true to proceed.'],
                                'warning' => ['type' => 'string', 'example' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.'],
                                'conflicts' => [
                                    'type' => 'array',
                                    'items' => new OA\Schema(
                                        type: 'object',
                                        properties: [
                                            'domain' => ['type' => 'string', 'example' => 'example.com'],
                                            'resource_name' => ['type' => 'string', 'example' => 'My Application'],
                                            'resource_uuid' => ['type' => 'string', 'nullable' => true, 'example' => 'abc123-def456'],
                                            'resource_type' => ['type' => 'string', 'enum' => ['application', 'service', 'instance'], 'example' => 'application'],
                                            'message' => ['type' => 'string', 'example' => 'Domain example.com is already in use by application \'My Application\''],
                                        ]
                                    ),
                                ],
                            ]
                        )
                    ),
                ]
            ),
        ]
    )]
    public function create_public_application(Request $request)
    {
        return $this->create_application($request, 'public');
    }

    #[OA\Post(
        summary: 'Create (Private - GH App)',
        description: 'Create new application based on a private repository through a Github App.',
        path: '/applications/private-github-app',
        operationId: 'create-private-github-app-application',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        requestBody: new OA\RequestBody(
            description: 'Application object that needs to be created.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['project_uuid', 'server_uuid', 'github_app_uuid', 'git_repository', 'git_branch', 'build_pack'],
                        properties: [
                            'project_uuid' => ['type' => 'string', 'description' => 'The project UUID.'],
                            'server_uuid' => ['type' => 'string', 'description' => 'The server UUID.'],
                            'environment_name' => ['type' => 'string', 'description' => 'The environment name. You need to provide at least one of environment_name or environment_uuid.'],
                            'environment_uuid' => ['type' => 'string', 'description' => 'The environment UUID. You need to provide at least one of environment_name or environment_uuid.'],
                            'github_app_uuid' => ['type' => 'string', 'description' => 'The Github App UUID.'],
                            'git_repository' => ['type' => 'string', 'description' => 'The git repository URL.'],
                            'git_branch' => ['type' => 'string', 'description' => 'The git branch.'],
                            'ports_exposes' => ['type' => 'string', 'description' => 'The ports to expose.'],
                            'destination_uuid' => ['type' => 'string', 'description' => 'The destination UUID.'],
                            'build_pack' => ['type' => 'string', 'enum' => ['nixpacks', 'railpack', 'static', 'dockerfile', 'dockercompose'], 'description' => 'The build pack type.'],
                            'name' => ['type' => 'string', 'description' => 'The application name.'],
                            'description' => ['type' => 'string', 'description' => 'The application description.'],
                            'domains' => ['type' => 'string', 'description' => 'The application URLs in a comma-separated list.'],
                            'noindex_domains' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'The subset of the application domains served with an X-Robots-Tag: noindex, nofollow response header, keeping them out of search engines. Entries that are not among the application domains are ignored.'],
                            'git_commit_sha' => ['type' => 'string', 'description' => 'The git commit SHA.'],
                            'docker_registry_image_name' => ['type' => 'string', 'description' => 'The docker registry image name.'],
                            'docker_registry_image_tag' => ['type' => 'string', 'description' => 'The docker registry image tag.'],
                            'is_static' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is static.'],
                            'is_spa' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is a single-page application (SPA). Only relevant when is_static is true.'],
                            'is_auto_deploy_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if auto-deploy is enabled on git push. Defaults to true.'],
                            'is_force_https_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if HTTPS is forced. Defaults to true.'],
                            'is_preview_deployments_enabled' => ['type' => 'boolean', 'description' => 'Enable preview deployments for pull requests.'],
                            'static_image' => ['type' => 'string', 'enum' => ['nginx:alpine'], 'description' => 'The static image.'],
                            'install_command' => ['type' => 'string', 'description' => 'The install command.'],
                            'build_command' => ['type' => 'string', 'description' => 'The build command.'],
                            'start_command' => ['type' => 'string', 'description' => 'The start command.'],
                            'ports_mappings' => ['type' => 'string', 'description' => 'The ports mappings.'],
                            'base_directory' => ['type' => 'string', 'description' => 'The base directory for all commands.'],
                            'publish_directory' => ['type' => 'string', 'description' => 'The publish directory.'],
                            'health_check_enabled' => ['type' => 'boolean', 'description' => 'Health check enabled.'],
                            'health_check_path' => ['type' => 'string', 'description' => 'Health check path.'],
                            'health_check_port' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check port.'],
                            'health_check_host' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check host.'],
                            'health_check_method' => ['type' => 'string', 'description' => 'Health check method.'],
                            'health_check_return_code' => ['type' => 'integer', 'description' => 'Health check return code.'],
                            'health_check_scheme' => ['type' => 'string', 'description' => 'Health check scheme.'],
                            'health_check_response_text' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check response text.'],
                            'health_check_interval' => ['type' => 'integer', 'description' => 'Health check interval in seconds.'],
                            'health_check_timeout' => ['type' => 'integer', 'description' => 'Health check timeout in seconds.'],
                            'health_check_retries' => ['type' => 'integer', 'description' => 'Health check retries count.'],
                            'health_check_start_period' => ['type' => 'integer', 'description' => 'Health check start period in seconds.'],
                            'limits_memory' => ['type' => 'string', 'description' => 'Memory limit.'],
                            'limits_memory_swap' => ['type' => 'string', 'description' => 'Memory swap limit.'],
                            'limits_memory_swappiness' => ['type' => 'integer', 'description' => 'Memory swappiness.'],
                            'limits_memory_reservation' => ['type' => 'string', 'description' => 'Memory reservation.'],
                            'limits_cpus' => ['type' => 'string', 'description' => 'CPU limit.'],
                            'limits_cpuset' => ['type' => 'string', 'nullable' => true, 'description' => 'CPU set.'],
                            'limits_cpu_shares' => ['type' => 'integer', 'description' => 'CPU shares.'],
                            'custom_labels' => ['type' => 'string', 'description' => 'Custom labels.'],
                            'replicas' => ['type' => 'integer', 'minimum' => 1, 'maximum' => Application::MAX_REPLICAS, 'description' => 'Number of containers on one server. Not used by the dockercompose build pack.'],
                            'load_balancer_strategy' => ['type' => 'string', 'enum' => ['round_robin', 'least_connections', 'least_time', 'client_ip'], 'description' => 'How the proxy picks a replica for a request. Not used by the dockercompose build pack.'],
                            'is_sticky_session_enabled' => ['type' => 'boolean', 'description' => 'Keep a visitor on one replica with a cookie.'],
                            'sticky_session_cookie_name' => ['type' => 'string', 'description' => 'Name of the sticky session cookie. Lowercase letters, digits, - and _, starting with a letter.'],
                            'sticky_session_max_age' => ['type' => 'integer', 'nullable' => true, 'minimum' => Application::MIN_STICKY_SESSION_MAX_AGE, 'maximum' => Application::MAX_STICKY_SESSION_MAX_AGE, 'description' => 'Seconds that the sticky session cookie lasts. Null lasts until the browser closes.'],
                            'custom_docker_run_options' => ['type' => 'string', 'description' => 'Custom docker run options.'],
                            'custom_docker_build_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker build options, for example --cache-from and --cache-to. Supports the {{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, and {{SOURCE_COMMIT}} placeholders.'],
                            'post_deployment_command' => ['type' => 'string', 'description' => 'Post deployment command.'],
                            'post_deployment_command_container' => ['type' => 'string', 'description' => 'Post deployment command container.'],
                            'pre_deployment_command' => ['type' => 'string', 'description' => 'Pre deployment command.'],
                            'pre_deployment_command_container' => ['type' => 'string', 'description' => 'Pre deployment command container.'],
                            'manual_webhook_secret_github' => ['type' => 'string', 'description' => 'Manual webhook secret for Github. Needs the deploy ability.'],
                            'manual_webhook_secret_gitlab' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitlab. Needs the deploy ability.'],
                            'manual_webhook_secret_bitbucket' => ['type' => 'string', 'description' => 'Manual webhook secret for Bitbucket. Needs the deploy ability.'],
                            'manual_webhook_secret_gitea' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitea. Needs the deploy ability.'],
                            'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'How to set redirect with Traefik / Caddy. www<->non-www.', 'enum' => ['www', 'non-www', 'both']],
                            'instant_deploy' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application should be deployed instantly.'],
                            'dockerfile' => ['type' => 'string', 'description' => 'The Dockerfile content.'],
                            'dockerfile_location' => ['type' => 'string', 'description' => 'The Dockerfile location in the repository'],
                            'dockerfile_target_build' => ['type' => 'string', 'nullable' => true, 'description' => 'The Docker build target (stage) in the Dockerfile.'],
                            'docker_compose_location' => ['type' => 'string', 'description' => 'The Docker Compose location.'],
                            'docker_compose_custom_start_command' => ['type' => 'string', 'description' => 'The Docker Compose custom start command.'],
                            'docker_compose_custom_build_command' => ['type' => 'string', 'description' => 'The Docker Compose custom build command.'],
                            'docker_compose_domains' => [
                                'type' => 'array',
                                'description' => 'Array of URLs to be applied to containers of a dockercompose application.',
                                'items' => new OA\Schema(
                                    type: 'object',
                                    properties: [
                                        'name' => ['type' => 'string', 'description' => 'The service name as defined in docker-compose.'],
                                        'domain' => ['type' => 'string', 'description' => 'Comma-separated list of URLs (e.g. "https://app.coolify.io,https://app2.coolify.io")'],
                                        'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'Per-service www/non-www redirect for this compose service.', 'enum' => ['www', 'non-www', 'both']],
                                    ],
                                ),
                            ],
                            'watch_paths' => ['type' => 'string', 'description' => 'Watch path patterns, one per line (newline-separated). Commas do not separate patterns.'],
                            'use_build_server' => ['type' => 'boolean', 'nullable' => true, 'description' => 'Use build server.'],
                            'use_build_secrets' => ['type' => 'boolean', 'default' => true, 'description' => 'Use Docker Build Secrets for build-time environment variables.'],
                            'is_git_submodules_enabled' => ['type' => 'boolean', 'description' => 'Clone Git submodules.'],
                            'is_git_lfs_enabled' => ['type' => 'boolean', 'description' => 'Enable Git LFS.'],
                            'is_git_shallow_clone_enabled' => ['type' => 'boolean', 'description' => 'Use a shallow Git clone.'],
                            'is_auto_cancel_queued_deployments_enabled' => ['type' => 'boolean', 'description' => 'Cancel older queued webhook deployments when a newer push arrives. Default: true.'],
                            'is_auto_cancel_building_deployments_enabled' => ['type' => 'boolean', 'description' => 'Also stop an older webhook deployment that is still building when a newer push arrives. A deployment that already started to replace containers always finishes. This also cancels queued webhook deployments. Default: false.'],
                            'disable_build_cache' => ['type' => 'boolean', 'description' => 'Disable the build cache.'],
                            'inject_build_args_to_dockerfile' => ['type' => 'boolean', 'description' => 'Inject build arguments into the Dockerfile build.'],
                            'include_source_commit_in_build' => ['type' => 'boolean', 'description' => 'Include the source commit in the build.'],
                            'include_network_hosts_in_build' => ['type' => 'boolean', 'description' => 'Add the containers of the destination network as build hosts.'],
                            'is_env_sorting_enabled' => ['type' => 'boolean', 'description' => 'Sort environment variables.'],
                            'redact_all_env_values_in_logs' => ['type' => 'boolean', 'description' => 'Redact all environment variable values in logs. When false, only locked (shown once) values are redacted. Requires team admin permissions.'],
                            'include_coolify_default_variables' => ['type' => 'boolean', 'default' => true, 'description' => 'Add the predefined COOLIFY_* variables (COOLIFY_URL, COOLIFY_FQDN, ...) to the environment. Requires team admin permissions. Redeploy to apply it.'],
                            'is_pr_deployments_public_enabled' => ['type' => 'boolean', 'description' => 'Make pull request deployments public.'],
                            'is_pr_deployments_public_approval_required' => ['type' => 'boolean', 'default' => true, 'description' => 'With public pull request deployments, each commit of a pull request from a fork waits for an admin to approve it. Set to false to deploy fork pull requests without approval.'],
                            'use_production_values_in_previews' => ['type' => 'boolean', 'description' => 'Copy the value of a new production environment variable to its preview copy. When false, the preview copy is empty and previews do not get preview variables that still have the production value. Default: true.'],
                            'stop_grace_period' => ['type' => 'integer', 'nullable' => true, 'minimum' => 1, 'maximum' => 3600, 'description' => 'Container stop grace period in seconds.'],
                            'rolling_update_drain_seconds' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 300, 'description' => 'Seconds to wait after the new container is healthy before old containers stop during a rolling update. 0 turns the wait off. Default: 5.'],
                            'docker_images_to_keep' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 100, 'description' => 'Number of Docker images to retain.'],
                            'is_gzip_enabled' => ['type' => 'boolean', 'description' => 'Enable gzip compression.'],
                            'is_stripprefix_enabled' => ['type' => 'boolean', 'description' => 'Enable path prefix stripping.'],
                            'is_permanent_redirect_enabled' => ['type' => 'boolean', 'description' => 'Use permanent redirects (301/308) instead of temporary (302/307) for the HTTP to HTTPS and www redirects. Defaults to false.'],
                            'traefik_certificate_resolver' => ['type' => 'string', 'nullable' => true, 'description' => 'Traefik certificate resolver for this application. Null uses the server setting, "none" uses no resolver.'],
                            'is_container_label_readonly_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Let Coolify manage the container labels. True regenerates custom_labels from domains, redirect, and proxy settings. False keeps custom_labels as you set them: domains, redirect, and basic auth changes then do not change the labels.'],
                            'is_raw_compose_deployment_enabled' => ['type' => 'boolean', 'description' => 'Deploy the raw Docker Compose definition.'],
                            'is_log_drain_enabled' => ['type' => 'boolean', 'description' => 'Enable log drain for the application.'],
                            'is_gpu_enabled' => ['type' => 'boolean', 'description' => 'Enable GPU support.'],
                            'gpu_driver' => ['type' => 'string', 'description' => 'GPU driver name.'],
                            'gpu_count' => ['type' => 'string', 'nullable' => true, 'description' => 'Number of GPUs to allocate.'],
                            'gpu_device_ids' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated GPU device IDs.'],
                            'gpu_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Additional GPU options.'],
                            'is_consistent_container_name_enabled' => ['type' => 'boolean', 'description' => 'Use a consistent container name across deployments.'],
                            'is_image_scan_enabled' => ['type' => 'boolean', 'description' => 'Scan the images of the application for vulnerabilities. Needs image scanning on the server. Default true.'],
                            'custom_internal_name' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom internal container name. Turns is_consistent_container_name_enabled on when that field is not sent; sending it as false together with a name returns 422.'],
                            'custom_container_name_prefix' => ['type' => 'string', 'nullable' => true, 'description' => 'Prefix for generated container names (prefix-20260908T141530). Slugified and unique across the instance.'],
                            'preview_url_template' => ['type' => 'string', 'description' => 'Preview URL template.'],
                            'max_restart_count' => ['type' => 'integer', 'minimum' => 0, 'description' => 'Maximum container restart count before stopping.'],
                            'is_http_basic_auth_enabled' => ['type' => 'boolean', 'description' => 'HTTP Basic Authentication enabled.'],
                            'http_basic_auth_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTP Basic Authentication'],
                            'http_basic_auth_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password for HTTP Basic Authentication'],
                            'http_basic_auth_hash_algorithm' => ['type' => 'string', 'enum' => ['bcrypt', 'argon2id'], 'default' => 'bcrypt', 'description' => 'Hash algorithm for the HTTP Basic Authentication password. Argon2id needs the Caddy proxy, version 2.11 or newer.'],
                            'http_basic_auth_bcrypt_cost' => ['type' => 'integer', 'minimum' => 4, 'maximum' => 14, 'default' => 10, 'description' => 'Bcrypt cost for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_memory_cost' => ['type' => 'integer', 'minimum' => 8192, 'maximum' => 262144, 'default' => 65536, 'description' => 'Argon2id memory cost in KiB for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_time_cost' => ['type' => 'integer', 'minimum' => 1, 'maximum' => 12, 'default' => 4, 'description' => 'Argon2id time cost (iterations) for the HTTP Basic Authentication password.'],
                            'ip_allowlist' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated IP addresses or CIDR ranges allowed to reach the application through the proxy. Empty allows everyone.'],
                            'connect_to_docker_network' => ['type' => 'boolean', 'description' => 'The flag to connect the service to the predefined Docker network.'],
                            'force_domain_override' => ['type' => 'boolean', 'description' => 'Force domain usage even if conflicts are detected. Default is false.'],
                            'autogenerate_domain' => ['type' => 'boolean', 'default' => true, 'description' => 'If true and domains is empty, auto-generate a domain using the server\'s wildcard domain or sslip.io fallback. Ignored for the dockercompose build pack, which uses docker_compose_domains. Default: true.'],
                            'is_container_label_escape_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Escape special characters in labels. By default, $ (and other chars) is escaped. So if you write $ in the labels, it will be saved as $$. If you want to use env variables inside the labels, turn this off.'],
                            'tags' => ['type' => 'array', 'items' => new OA\Items(type: 'string'), 'description' => 'Tags to assign to the application.'],
                            'is_preserve_repository_enabled' => ['type' => 'boolean', 'default' => false, 'description' => 'Preserve repository during deployment.'],
                        ],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Application created successfully.',
                content: new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'uuid' => ['type' => 'string'],
                        ]
                    )
                )
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 403,
                description: 'The token needs the deploy ability to set a manual webhook secret.',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 429,
                description: 'GitHub API rate limit exceeded. The message tells when to try again.',
            ),
            new OA\Response(
                response: 409,
                description: 'Domain conflicts detected.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Domain conflicts detected. Use force_domain_override=true to proceed.'],
                                'warning' => ['type' => 'string', 'example' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.'],
                                'conflicts' => [
                                    'type' => 'array',
                                    'items' => new OA\Schema(
                                        type: 'object',
                                        properties: [
                                            'domain' => ['type' => 'string', 'example' => 'example.com'],
                                            'resource_name' => ['type' => 'string', 'example' => 'My Application'],
                                            'resource_uuid' => ['type' => 'string', 'nullable' => true, 'example' => 'abc123-def456'],
                                            'resource_type' => ['type' => 'string', 'enum' => ['application', 'service', 'instance'], 'example' => 'application'],
                                            'message' => ['type' => 'string', 'example' => 'Domain example.com is already in use by application \'My Application\''],
                                        ]
                                    ),
                                ],
                            ]
                        )
                    ),
                ]
            ),
        ]
    )]
    public function create_private_gh_app_application(Request $request)
    {
        return $this->create_application($request, 'private-gh-app');
    }

    #[OA\Post(
        summary: 'Create (Private - Gitea App)',
        description: 'Create new application based on a private repository through a Gitea App.',
        path: '/applications/private-gitea-app',
        operationId: 'create-private-gitea-app-application',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        requestBody: new OA\RequestBody(
            description: 'Application object that needs to be created.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['project_uuid', 'server_uuid', 'gitea_app_uuid', 'git_repository', 'git_branch', 'build_pack'],
                        properties: [
                            'project_uuid' => ['type' => 'string', 'description' => 'The project UUID.'],
                            'server_uuid' => ['type' => 'string', 'description' => 'The server UUID.'],
                            'environment_name' => ['type' => 'string', 'description' => 'The environment name. You need to provide at least one of environment_name or environment_uuid.'],
                            'environment_uuid' => ['type' => 'string', 'description' => 'The environment UUID. You need to provide at least one of environment_name or environment_uuid.'],
                            'gitea_app_uuid' => ['type' => 'string', 'description' => 'The Gitea App UUID. The source must be connected.'],
                            'git_repository' => ['type' => 'string', 'description' => 'The repository as owner/name, or its URL on the Gitea instance.'],
                            'git_branch' => ['type' => 'string', 'description' => 'The git branch.'],
                            'ports_exposes' => ['type' => 'string', 'description' => 'The ports to expose.'],
                            'destination_uuid' => ['type' => 'string', 'description' => 'The destination UUID.'],
                            'build_pack' => ['type' => 'string', 'enum' => ['nixpacks', 'railpack', 'static', 'dockerfile', 'dockercompose'], 'description' => 'The build pack type.'],
                            'name' => ['type' => 'string', 'description' => 'The application name.'],
                            'description' => ['type' => 'string', 'description' => 'The application description.'],
                            'domains' => ['type' => 'string', 'description' => 'The application URLs in a comma-separated list.'],
                            'noindex_domains' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'The subset of the application domains served with an X-Robots-Tag: noindex, nofollow response header, keeping them out of search engines. Entries that are not among the application domains are ignored.'],
                            'git_commit_sha' => ['type' => 'string', 'description' => 'The git commit SHA.'],
                            'docker_registry_image_name' => ['type' => 'string', 'description' => 'The docker registry image name.'],
                            'docker_registry_image_tag' => ['type' => 'string', 'description' => 'The docker registry image tag.'],
                            'is_static' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is static.'],
                            'is_spa' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is a single-page application (SPA). Only relevant when is_static is true.'],
                            'is_auto_deploy_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if auto-deploy is enabled on git push. Defaults to true.'],
                            'is_force_https_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if HTTPS is forced. Defaults to true.'],
                            'is_preview_deployments_enabled' => ['type' => 'boolean', 'description' => 'Enable preview deployments for pull requests.'],
                            'static_image' => ['type' => 'string', 'enum' => ['nginx:alpine'], 'description' => 'The static image.'],
                            'install_command' => ['type' => 'string', 'description' => 'The install command.'],
                            'build_command' => ['type' => 'string', 'description' => 'The build command.'],
                            'start_command' => ['type' => 'string', 'description' => 'The start command.'],
                            'ports_mappings' => ['type' => 'string', 'description' => 'The ports mappings.'],
                            'base_directory' => ['type' => 'string', 'description' => 'The base directory for all commands.'],
                            'publish_directory' => ['type' => 'string', 'description' => 'The publish directory.'],
                            'health_check_enabled' => ['type' => 'boolean', 'description' => 'Health check enabled.'],
                            'health_check_path' => ['type' => 'string', 'description' => 'Health check path.'],
                            'health_check_port' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check port.'],
                            'health_check_host' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check host.'],
                            'health_check_method' => ['type' => 'string', 'description' => 'Health check method.'],
                            'health_check_return_code' => ['type' => 'integer', 'description' => 'Health check return code.'],
                            'health_check_scheme' => ['type' => 'string', 'description' => 'Health check scheme.'],
                            'health_check_response_text' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check response text.'],
                            'health_check_interval' => ['type' => 'integer', 'description' => 'Health check interval in seconds.'],
                            'health_check_timeout' => ['type' => 'integer', 'description' => 'Health check timeout in seconds.'],
                            'health_check_retries' => ['type' => 'integer', 'description' => 'Health check retries count.'],
                            'health_check_start_period' => ['type' => 'integer', 'description' => 'Health check start period in seconds.'],
                            'limits_memory' => ['type' => 'string', 'description' => 'Memory limit.'],
                            'limits_memory_swap' => ['type' => 'string', 'description' => 'Memory swap limit.'],
                            'limits_memory_swappiness' => ['type' => 'integer', 'description' => 'Memory swappiness.'],
                            'limits_memory_reservation' => ['type' => 'string', 'description' => 'Memory reservation.'],
                            'limits_cpus' => ['type' => 'string', 'description' => 'CPU limit.'],
                            'limits_cpuset' => ['type' => 'string', 'nullable' => true, 'description' => 'CPU set.'],
                            'limits_cpu_shares' => ['type' => 'integer', 'description' => 'CPU shares.'],
                            'custom_labels' => ['type' => 'string', 'description' => 'Custom labels.'],
                            'replicas' => ['type' => 'integer', 'minimum' => 1, 'maximum' => Application::MAX_REPLICAS, 'description' => 'Number of containers on one server. Not used by the dockercompose build pack.'],
                            'load_balancer_strategy' => ['type' => 'string', 'enum' => ['round_robin', 'least_connections', 'least_time', 'client_ip'], 'description' => 'How the proxy picks a replica for a request. Not used by the dockercompose build pack.'],
                            'is_sticky_session_enabled' => ['type' => 'boolean', 'description' => 'Keep a visitor on one replica with a cookie.'],
                            'sticky_session_cookie_name' => ['type' => 'string', 'description' => 'Name of the sticky session cookie. Lowercase letters, digits, - and _, starting with a letter.'],
                            'sticky_session_max_age' => ['type' => 'integer', 'nullable' => true, 'minimum' => Application::MIN_STICKY_SESSION_MAX_AGE, 'maximum' => Application::MAX_STICKY_SESSION_MAX_AGE, 'description' => 'Seconds that the sticky session cookie lasts. Null lasts until the browser closes.'],
                            'custom_docker_run_options' => ['type' => 'string', 'description' => 'Custom docker run options.'],
                            'custom_docker_build_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker build options, for example --cache-from and --cache-to. Supports the {{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, and {{SOURCE_COMMIT}} placeholders.'],
                            'post_deployment_command' => ['type' => 'string', 'description' => 'Post deployment command.'],
                            'post_deployment_command_container' => ['type' => 'string', 'description' => 'Post deployment command container.'],
                            'pre_deployment_command' => ['type' => 'string', 'description' => 'Pre deployment command.'],
                            'pre_deployment_command_container' => ['type' => 'string', 'description' => 'Pre deployment command container.'],
                            'manual_webhook_secret_github' => ['type' => 'string', 'description' => 'Manual webhook secret for Github. Needs the deploy ability.'],
                            'manual_webhook_secret_gitlab' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitlab. Needs the deploy ability.'],
                            'manual_webhook_secret_bitbucket' => ['type' => 'string', 'description' => 'Manual webhook secret for Bitbucket. Needs the deploy ability.'],
                            'manual_webhook_secret_gitea' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitea. Needs the deploy ability.'],
                            'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'How to set redirect with Traefik / Caddy. www<->non-www.', 'enum' => ['www', 'non-www', 'both']],
                            'instant_deploy' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application should be deployed instantly.'],
                            'dockerfile' => ['type' => 'string', 'description' => 'The Dockerfile content.'],
                            'dockerfile_location' => ['type' => 'string', 'description' => 'The Dockerfile location in the repository'],
                            'dockerfile_target_build' => ['type' => 'string', 'nullable' => true, 'description' => 'The Docker build target (stage) in the Dockerfile.'],
                            'docker_compose_location' => ['type' => 'string', 'description' => 'The Docker Compose location.'],
                            'docker_compose_custom_start_command' => ['type' => 'string', 'description' => 'The Docker Compose custom start command.'],
                            'docker_compose_custom_build_command' => ['type' => 'string', 'description' => 'The Docker Compose custom build command.'],
                            'docker_compose_domains' => [
                                'type' => 'array',
                                'description' => 'Array of URLs to be applied to containers of a dockercompose application.',
                                'items' => new OA\Schema(
                                    type: 'object',
                                    properties: [
                                        'name' => ['type' => 'string', 'description' => 'The service name as defined in docker-compose.'],
                                        'domain' => ['type' => 'string', 'description' => 'Comma-separated list of URLs (e.g. "https://app.coolify.io,https://app2.coolify.io")'],
                                        'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'Per-service www/non-www redirect for this compose service.', 'enum' => ['www', 'non-www', 'both']],
                                    ],
                                ),
                            ],
                            'watch_paths' => ['type' => 'string', 'description' => 'Watch path patterns, one per line (newline-separated). Commas do not separate patterns.'],
                            'use_build_server' => ['type' => 'boolean', 'nullable' => true, 'description' => 'Use build server.'],
                            'use_build_secrets' => ['type' => 'boolean', 'default' => false, 'description' => 'Use Docker Build Secrets for build-time environment variables.'],
                            'is_git_submodules_enabled' => ['type' => 'boolean', 'description' => 'Clone Git submodules.'],
                            'is_git_lfs_enabled' => ['type' => 'boolean', 'description' => 'Enable Git LFS.'],
                            'is_git_shallow_clone_enabled' => ['type' => 'boolean', 'description' => 'Use a shallow Git clone.'],
                            'is_auto_cancel_queued_deployments_enabled' => ['type' => 'boolean', 'description' => 'Cancel older queued webhook deployments when a newer push arrives. Default: true.'],
                            'is_auto_cancel_building_deployments_enabled' => ['type' => 'boolean', 'description' => 'Also stop an older webhook deployment that is still building when a newer push arrives. A deployment that already started to replace containers always finishes. This also cancels queued webhook deployments. Default: false.'],
                            'disable_build_cache' => ['type' => 'boolean', 'description' => 'Disable the build cache.'],
                            'inject_build_args_to_dockerfile' => ['type' => 'boolean', 'description' => 'Inject build arguments into the Dockerfile build.'],
                            'include_source_commit_in_build' => ['type' => 'boolean', 'description' => 'Include the source commit in the build.'],
                            'include_network_hosts_in_build' => ['type' => 'boolean', 'description' => 'Add the containers of the destination network as build hosts.'],
                            'is_env_sorting_enabled' => ['type' => 'boolean', 'description' => 'Sort environment variables.'],
                            'redact_all_env_values_in_logs' => ['type' => 'boolean', 'description' => 'Redact all environment variable values in logs. When false, only locked (shown once) values are redacted. Requires team admin permissions.'],
                            'include_coolify_default_variables' => ['type' => 'boolean', 'default' => true, 'description' => 'Add the predefined COOLIFY_* variables (COOLIFY_URL, COOLIFY_FQDN, ...) to the environment. Requires team admin permissions. Redeploy to apply it.'],
                            'is_pr_deployments_public_enabled' => ['type' => 'boolean', 'description' => 'Make pull request deployments public.'],
                            'is_pr_deployments_public_approval_required' => ['type' => 'boolean', 'default' => true, 'description' => 'With public pull request deployments, each commit of a pull request from a fork waits for an admin to approve it. Set to false to deploy fork pull requests without approval.'],
                            'stop_grace_period' => ['type' => 'integer', 'nullable' => true, 'minimum' => 1, 'maximum' => 3600, 'description' => 'Container stop grace period in seconds.'],
                            'rolling_update_drain_seconds' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 300, 'description' => 'Seconds to wait after the new container is healthy before old containers stop during a rolling update. 0 turns the wait off. Default: 5.'],
                            'docker_images_to_keep' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 100, 'description' => 'Number of Docker images to retain.'],
                            'is_gzip_enabled' => ['type' => 'boolean', 'description' => 'Enable gzip compression.'],
                            'is_stripprefix_enabled' => ['type' => 'boolean', 'description' => 'Enable path prefix stripping.'],
                            'is_permanent_redirect_enabled' => ['type' => 'boolean', 'description' => 'Use permanent redirects (301/308) instead of temporary (302/307) for the HTTP to HTTPS and www redirects. Defaults to false.'],
                            'traefik_certificate_resolver' => ['type' => 'string', 'nullable' => true, 'description' => 'Traefik certificate resolver for this application. Null uses the server setting, "none" uses no resolver.'],
                            'is_container_label_readonly_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Let Coolify manage the container labels. True regenerates custom_labels from domains, redirect, and proxy settings. False keeps custom_labels as you set them: domains, redirect, and basic auth changes then do not change the labels.'],
                            'is_raw_compose_deployment_enabled' => ['type' => 'boolean', 'description' => 'Deploy the raw Docker Compose definition.'],
                            'is_log_drain_enabled' => ['type' => 'boolean', 'description' => 'Enable log drain for the application.'],
                            'is_gpu_enabled' => ['type' => 'boolean', 'description' => 'Enable GPU support.'],
                            'gpu_driver' => ['type' => 'string', 'description' => 'GPU driver name.'],
                            'gpu_count' => ['type' => 'string', 'nullable' => true, 'description' => 'Number of GPUs to allocate.'],
                            'gpu_device_ids' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated GPU device IDs.'],
                            'gpu_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Additional GPU options.'],
                            'is_consistent_container_name_enabled' => ['type' => 'boolean', 'description' => 'Use a consistent container name across deployments.'],
                            'is_image_scan_enabled' => ['type' => 'boolean', 'description' => 'Scan the images of the application for vulnerabilities. Needs image scanning on the server. Default true.'],
                            'custom_internal_name' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom internal container name. Turns is_consistent_container_name_enabled on when that field is not sent; sending it as false together with a name returns 422.'],
                            'custom_container_name_prefix' => ['type' => 'string', 'nullable' => true, 'description' => 'Prefix for generated container names (prefix-20260908T141530). Slugified and unique across the instance.'],
                            'preview_url_template' => ['type' => 'string', 'description' => 'Preview URL template.'],
                            'max_restart_count' => ['type' => 'integer', 'minimum' => 0, 'description' => 'Maximum container restart count before stopping.'],
                            'is_http_basic_auth_enabled' => ['type' => 'boolean', 'description' => 'HTTP Basic Authentication enabled.'],
                            'http_basic_auth_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTP Basic Authentication'],
                            'http_basic_auth_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password for HTTP Basic Authentication'],
                            'http_basic_auth_hash_algorithm' => ['type' => 'string', 'enum' => ['bcrypt', 'argon2id'], 'default' => 'bcrypt', 'description' => 'Hash algorithm for the HTTP Basic Authentication password. Argon2id needs the Caddy proxy, version 2.11 or newer.'],
                            'http_basic_auth_bcrypt_cost' => ['type' => 'integer', 'minimum' => 4, 'maximum' => 14, 'default' => 10, 'description' => 'Bcrypt cost for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_memory_cost' => ['type' => 'integer', 'minimum' => 8192, 'maximum' => 262144, 'default' => 65536, 'description' => 'Argon2id memory cost in KiB for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_time_cost' => ['type' => 'integer', 'minimum' => 1, 'maximum' => 12, 'default' => 4, 'description' => 'Argon2id time cost (iterations) for the HTTP Basic Authentication password.'],
                            'ip_allowlist' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated IP addresses or CIDR ranges allowed to reach the application through the proxy. Empty allows everyone.'],
                            'connect_to_docker_network' => ['type' => 'boolean', 'description' => 'The flag to connect the service to the predefined Docker network.'],
                            'force_domain_override' => ['type' => 'boolean', 'description' => 'Force domain usage even if conflicts are detected. Default is false.'],
                            'autogenerate_domain' => ['type' => 'boolean', 'default' => true, 'description' => 'If true and domains is empty, auto-generate a domain using the server\'s wildcard domain or sslip.io fallback. Ignored for the dockercompose build pack, which uses docker_compose_domains. Default: true.'],
                            'is_container_label_escape_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Escape special characters in labels. By default, $ (and other chars) is escaped. So if you write $ in the labels, it will be saved as $$. If you want to use env variables inside the labels, turn this off.'],
                            'tags' => ['type' => 'array', 'items' => new OA\Items(type: 'string'), 'description' => 'Tags to assign to the application.'],
                            'is_preserve_repository_enabled' => ['type' => 'boolean', 'default' => false, 'description' => 'Preserve repository during deployment.'],
                        ],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Application created successfully.',
                content: new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'uuid' => ['type' => 'string'],
                        ]
                    )
                )
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 403,
                description: 'The token needs the deploy ability to set a manual webhook secret.',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 409,
                description: 'Domain conflicts detected.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Domain conflicts detected. Use force_domain_override=true to proceed.'],
                                'warning' => ['type' => 'string', 'example' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.'],
                                'conflicts' => [
                                    'type' => 'array',
                                    'items' => new OA\Schema(
                                        type: 'object',
                                        properties: [
                                            'domain' => ['type' => 'string', 'example' => 'example.com'],
                                            'resource_name' => ['type' => 'string', 'example' => 'My Application'],
                                            'resource_uuid' => ['type' => 'string', 'nullable' => true, 'example' => 'abc123-def456'],
                                            'resource_type' => ['type' => 'string', 'enum' => ['application', 'service', 'instance'], 'example' => 'application'],
                                            'message' => ['type' => 'string', 'example' => 'Domain example.com is already in use by application \'My Application\''],
                                        ]
                                    ),
                                ],
                            ]
                        )
                    ),
                ]
            ),
        ]
    )]
    public function create_private_gitea_app_application(Request $request)
    {
        return $this->create_application($request, 'private-gitea-app');
    }

    #[OA\Post(
        summary: 'Create (Private - Deploy Key)',
        description: 'Create new application based on a private repository through a Deploy Key.',
        path: '/applications/private-deploy-key',
        operationId: 'create-private-deploy-key-application',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        requestBody: new OA\RequestBody(
            description: 'Application object that needs to be created.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['project_uuid', 'server_uuid', 'private_key_uuid', 'git_repository', 'git_branch', 'build_pack'],
                        properties: [
                            'project_uuid' => ['type' => 'string', 'description' => 'The project UUID.'],
                            'server_uuid' => ['type' => 'string', 'description' => 'The server UUID.'],
                            'environment_name' => ['type' => 'string', 'description' => 'The environment name. You need to provide at least one of environment_name or environment_uuid.'],
                            'environment_uuid' => ['type' => 'string', 'description' => 'The environment UUID. You need to provide at least one of environment_name or environment_uuid.'],
                            'private_key_uuid' => ['type' => 'string', 'description' => 'The private key UUID.'],
                            'git_repository' => ['type' => 'string', 'description' => 'The git repository URL.'],
                            'git_branch' => ['type' => 'string', 'description' => 'The git branch.'],
                            'ports_exposes' => ['type' => 'string', 'description' => 'The ports to expose.'],
                            'destination_uuid' => ['type' => 'string', 'description' => 'The destination UUID.'],
                            'build_pack' => ['type' => 'string', 'enum' => ['nixpacks', 'railpack', 'static', 'dockerfile', 'dockercompose'], 'description' => 'The build pack type.'],
                            'name' => ['type' => 'string', 'description' => 'The application name.'],
                            'description' => ['type' => 'string', 'description' => 'The application description.'],
                            'domains' => ['type' => 'string', 'description' => 'The application URLs in a comma-separated list.'],
                            'noindex_domains' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'The subset of the application domains served with an X-Robots-Tag: noindex, nofollow response header, keeping them out of search engines. Entries that are not among the application domains are ignored.'],
                            'git_commit_sha' => ['type' => 'string', 'description' => 'The git commit SHA.'],
                            'docker_registry_image_name' => ['type' => 'string', 'description' => 'The docker registry image name.'],
                            'docker_registry_image_tag' => ['type' => 'string', 'description' => 'The docker registry image tag.'],
                            'is_static' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is static.'],
                            'is_spa' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is a single-page application (SPA). Only relevant when is_static is true.'],
                            'is_auto_deploy_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if auto-deploy is enabled on git push. Defaults to true.'],
                            'is_force_https_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if HTTPS is forced. Defaults to true.'],
                            'is_preview_deployments_enabled' => ['type' => 'boolean', 'description' => 'Enable preview deployments for pull requests.'],
                            'static_image' => ['type' => 'string', 'enum' => ['nginx:alpine'], 'description' => 'The static image.'],
                            'install_command' => ['type' => 'string', 'description' => 'The install command.'],
                            'build_command' => ['type' => 'string', 'description' => 'The build command.'],
                            'start_command' => ['type' => 'string', 'description' => 'The start command.'],
                            'ports_mappings' => ['type' => 'string', 'description' => 'The ports mappings.'],
                            'base_directory' => ['type' => 'string', 'description' => 'The base directory for all commands.'],
                            'publish_directory' => ['type' => 'string', 'description' => 'The publish directory.'],
                            'health_check_enabled' => ['type' => 'boolean', 'description' => 'Health check enabled.'],
                            'health_check_path' => ['type' => 'string', 'description' => 'Health check path.'],
                            'health_check_port' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check port.'],
                            'health_check_host' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check host.'],
                            'health_check_method' => ['type' => 'string', 'description' => 'Health check method.'],
                            'health_check_return_code' => ['type' => 'integer', 'description' => 'Health check return code.'],
                            'health_check_scheme' => ['type' => 'string', 'description' => 'Health check scheme.'],
                            'health_check_response_text' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check response text.'],
                            'health_check_interval' => ['type' => 'integer', 'description' => 'Health check interval in seconds.'],
                            'health_check_timeout' => ['type' => 'integer', 'description' => 'Health check timeout in seconds.'],
                            'health_check_retries' => ['type' => 'integer', 'description' => 'Health check retries count.'],
                            'health_check_start_period' => ['type' => 'integer', 'description' => 'Health check start period in seconds.'],
                            'limits_memory' => ['type' => 'string', 'description' => 'Memory limit.'],
                            'limits_memory_swap' => ['type' => 'string', 'description' => 'Memory swap limit.'],
                            'limits_memory_swappiness' => ['type' => 'integer', 'description' => 'Memory swappiness.'],
                            'limits_memory_reservation' => ['type' => 'string', 'description' => 'Memory reservation.'],
                            'limits_cpus' => ['type' => 'string', 'description' => 'CPU limit.'],
                            'limits_cpuset' => ['type' => 'string', 'nullable' => true, 'description' => 'CPU set.'],
                            'limits_cpu_shares' => ['type' => 'integer', 'description' => 'CPU shares.'],
                            'custom_labels' => ['type' => 'string', 'description' => 'Custom labels.'],
                            'replicas' => ['type' => 'integer', 'minimum' => 1, 'maximum' => Application::MAX_REPLICAS, 'description' => 'Number of containers on one server. Not used by the dockercompose build pack.'],
                            'load_balancer_strategy' => ['type' => 'string', 'enum' => ['round_robin', 'least_connections', 'least_time', 'client_ip'], 'description' => 'How the proxy picks a replica for a request. Not used by the dockercompose build pack.'],
                            'is_sticky_session_enabled' => ['type' => 'boolean', 'description' => 'Keep a visitor on one replica with a cookie.'],
                            'sticky_session_cookie_name' => ['type' => 'string', 'description' => 'Name of the sticky session cookie. Lowercase letters, digits, - and _, starting with a letter.'],
                            'sticky_session_max_age' => ['type' => 'integer', 'nullable' => true, 'minimum' => Application::MIN_STICKY_SESSION_MAX_AGE, 'maximum' => Application::MAX_STICKY_SESSION_MAX_AGE, 'description' => 'Seconds that the sticky session cookie lasts. Null lasts until the browser closes.'],
                            'custom_docker_run_options' => ['type' => 'string', 'description' => 'Custom docker run options.'],
                            'custom_docker_build_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker build options, for example --cache-from and --cache-to. Supports the {{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, and {{SOURCE_COMMIT}} placeholders.'],
                            'post_deployment_command' => ['type' => 'string', 'description' => 'Post deployment command.'],
                            'post_deployment_command_container' => ['type' => 'string', 'description' => 'Post deployment command container.'],
                            'pre_deployment_command' => ['type' => 'string', 'description' => 'Pre deployment command.'],
                            'pre_deployment_command_container' => ['type' => 'string', 'description' => 'Pre deployment command container.'],
                            'manual_webhook_secret_github' => ['type' => 'string', 'description' => 'Manual webhook secret for Github. Needs the deploy ability.'],
                            'manual_webhook_secret_gitlab' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitlab. Needs the deploy ability.'],
                            'manual_webhook_secret_bitbucket' => ['type' => 'string', 'description' => 'Manual webhook secret for Bitbucket. Needs the deploy ability.'],
                            'manual_webhook_secret_gitea' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitea. Needs the deploy ability.'],
                            'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'How to set redirect with Traefik / Caddy. www<->non-www.', 'enum' => ['www', 'non-www', 'both']],
                            'instant_deploy' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application should be deployed instantly.'],
                            'dockerfile' => ['type' => 'string', 'description' => 'The Dockerfile content.'],
                            'dockerfile_location' => ['type' => 'string', 'description' => 'The Dockerfile location in the repository.'],
                            'dockerfile_target_build' => ['type' => 'string', 'nullable' => true, 'description' => 'The Docker build target (stage) in the Dockerfile.'],
                            'docker_compose_location' => ['type' => 'string', 'description' => 'The Docker Compose location.'],
                            'docker_compose_custom_start_command' => ['type' => 'string', 'description' => 'The Docker Compose custom start command.'],
                            'docker_compose_custom_build_command' => ['type' => 'string', 'description' => 'The Docker Compose custom build command.'],
                            'docker_compose_domains' => [
                                'type' => 'array',
                                'description' => 'Array of URLs to be applied to containers of a dockercompose application.',
                                'items' => new OA\Schema(
                                    type: 'object',
                                    properties: [
                                        'name' => ['type' => 'string', 'description' => 'The service name as defined in docker-compose.'],
                                        'domain' => ['type' => 'string', 'description' => 'Comma-separated list of URLs (e.g. "https://app.coolify.io,https://app2.coolify.io")'],
                                        'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'Per-service www/non-www redirect for this compose service.', 'enum' => ['www', 'non-www', 'both']],
                                    ],
                                ),
                            ],
                            'watch_paths' => ['type' => 'string', 'description' => 'Watch path patterns, one per line (newline-separated). Commas do not separate patterns.'],
                            'use_build_server' => ['type' => 'boolean', 'nullable' => true, 'description' => 'Use build server.'],
                            'use_build_secrets' => ['type' => 'boolean', 'default' => true, 'description' => 'Use Docker Build Secrets for build-time environment variables.'],
                            'is_git_submodules_enabled' => ['type' => 'boolean', 'description' => 'Clone Git submodules.'],
                            'is_git_lfs_enabled' => ['type' => 'boolean', 'description' => 'Enable Git LFS.'],
                            'is_git_shallow_clone_enabled' => ['type' => 'boolean', 'description' => 'Use a shallow Git clone.'],
                            'is_auto_cancel_queued_deployments_enabled' => ['type' => 'boolean', 'description' => 'Cancel older queued webhook deployments when a newer push arrives. Default: true.'],
                            'is_auto_cancel_building_deployments_enabled' => ['type' => 'boolean', 'description' => 'Also stop an older webhook deployment that is still building when a newer push arrives. A deployment that already started to replace containers always finishes. This also cancels queued webhook deployments. Default: false.'],
                            'disable_build_cache' => ['type' => 'boolean', 'description' => 'Disable the build cache.'],
                            'inject_build_args_to_dockerfile' => ['type' => 'boolean', 'description' => 'Inject build arguments into the Dockerfile build.'],
                            'include_source_commit_in_build' => ['type' => 'boolean', 'description' => 'Include the source commit in the build.'],
                            'include_network_hosts_in_build' => ['type' => 'boolean', 'description' => 'Add the containers of the destination network as build hosts.'],
                            'is_env_sorting_enabled' => ['type' => 'boolean', 'description' => 'Sort environment variables.'],
                            'redact_all_env_values_in_logs' => ['type' => 'boolean', 'description' => 'Redact all environment variable values in logs. When false, only locked (shown once) values are redacted. Requires team admin permissions.'],
                            'include_coolify_default_variables' => ['type' => 'boolean', 'default' => true, 'description' => 'Add the predefined COOLIFY_* variables (COOLIFY_URL, COOLIFY_FQDN, ...) to the environment. Requires team admin permissions. Redeploy to apply it.'],
                            'is_pr_deployments_public_enabled' => ['type' => 'boolean', 'description' => 'Make pull request deployments public.'],
                            'is_pr_deployments_public_approval_required' => ['type' => 'boolean', 'default' => true, 'description' => 'With public pull request deployments, each commit of a pull request from a fork waits for an admin to approve it. Set to false to deploy fork pull requests without approval.'],
                            'use_production_values_in_previews' => ['type' => 'boolean', 'description' => 'Copy the value of a new production environment variable to its preview copy. When false, the preview copy is empty and previews do not get preview variables that still have the production value. Default: true.'],
                            'stop_grace_period' => ['type' => 'integer', 'nullable' => true, 'minimum' => 1, 'maximum' => 3600, 'description' => 'Container stop grace period in seconds.'],
                            'rolling_update_drain_seconds' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 300, 'description' => 'Seconds to wait after the new container is healthy before old containers stop during a rolling update. 0 turns the wait off. Default: 5.'],
                            'docker_images_to_keep' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 100, 'description' => 'Number of Docker images to retain.'],
                            'is_gzip_enabled' => ['type' => 'boolean', 'description' => 'Enable gzip compression.'],
                            'is_stripprefix_enabled' => ['type' => 'boolean', 'description' => 'Enable path prefix stripping.'],
                            'is_permanent_redirect_enabled' => ['type' => 'boolean', 'description' => 'Use permanent redirects (301/308) instead of temporary (302/307) for the HTTP to HTTPS and www redirects. Defaults to false.'],
                            'traefik_certificate_resolver' => ['type' => 'string', 'nullable' => true, 'description' => 'Traefik certificate resolver for this application. Null uses the server setting, "none" uses no resolver.'],
                            'is_container_label_readonly_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Let Coolify manage the container labels. True regenerates custom_labels from domains, redirect, and proxy settings. False keeps custom_labels as you set them: domains, redirect, and basic auth changes then do not change the labels.'],
                            'is_raw_compose_deployment_enabled' => ['type' => 'boolean', 'description' => 'Deploy the raw Docker Compose definition.'],
                            'is_log_drain_enabled' => ['type' => 'boolean', 'description' => 'Enable log drain for the application.'],
                            'is_gpu_enabled' => ['type' => 'boolean', 'description' => 'Enable GPU support.'],
                            'gpu_driver' => ['type' => 'string', 'description' => 'GPU driver name.'],
                            'gpu_count' => ['type' => 'string', 'nullable' => true, 'description' => 'Number of GPUs to allocate.'],
                            'gpu_device_ids' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated GPU device IDs.'],
                            'gpu_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Additional GPU options.'],
                            'is_consistent_container_name_enabled' => ['type' => 'boolean', 'description' => 'Use a consistent container name across deployments.'],
                            'is_image_scan_enabled' => ['type' => 'boolean', 'description' => 'Scan the images of the application for vulnerabilities. Needs image scanning on the server. Default true.'],
                            'custom_internal_name' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom internal container name. Turns is_consistent_container_name_enabled on when that field is not sent; sending it as false together with a name returns 422.'],
                            'custom_container_name_prefix' => ['type' => 'string', 'nullable' => true, 'description' => 'Prefix for generated container names (prefix-20260908T141530). Slugified and unique across the instance.'],
                            'preview_url_template' => ['type' => 'string', 'description' => 'Preview URL template.'],
                            'max_restart_count' => ['type' => 'integer', 'minimum' => 0, 'description' => 'Maximum container restart count before stopping.'],
                            'is_http_basic_auth_enabled' => ['type' => 'boolean', 'description' => 'HTTP Basic Authentication enabled.'],
                            'http_basic_auth_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTP Basic Authentication'],
                            'http_basic_auth_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password for HTTP Basic Authentication'],
                            'http_basic_auth_hash_algorithm' => ['type' => 'string', 'enum' => ['bcrypt', 'argon2id'], 'default' => 'bcrypt', 'description' => 'Hash algorithm for the HTTP Basic Authentication password. Argon2id needs the Caddy proxy, version 2.11 or newer.'],
                            'http_basic_auth_bcrypt_cost' => ['type' => 'integer', 'minimum' => 4, 'maximum' => 14, 'default' => 10, 'description' => 'Bcrypt cost for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_memory_cost' => ['type' => 'integer', 'minimum' => 8192, 'maximum' => 262144, 'default' => 65536, 'description' => 'Argon2id memory cost in KiB for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_time_cost' => ['type' => 'integer', 'minimum' => 1, 'maximum' => 12, 'default' => 4, 'description' => 'Argon2id time cost (iterations) for the HTTP Basic Authentication password.'],
                            'ip_allowlist' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated IP addresses or CIDR ranges allowed to reach the application through the proxy. Empty allows everyone.'],
                            'connect_to_docker_network' => ['type' => 'boolean', 'description' => 'The flag to connect the service to the predefined Docker network.'],
                            'force_domain_override' => ['type' => 'boolean', 'description' => 'Force domain usage even if conflicts are detected. Default is false.'],
                            'autogenerate_domain' => ['type' => 'boolean', 'default' => true, 'description' => 'If true and domains is empty, auto-generate a domain using the server\'s wildcard domain or sslip.io fallback. Ignored for the dockercompose build pack, which uses docker_compose_domains. Default: true.'],
                            'is_container_label_escape_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Escape special characters in labels. By default, $ (and other chars) is escaped. So if you write $ in the labels, it will be saved as $$. If you want to use env variables inside the labels, turn this off.'],
                            'tags' => ['type' => 'array', 'items' => new OA\Items(type: 'string'), 'description' => 'Tags to assign to the application.'],
                            'is_preserve_repository_enabled' => ['type' => 'boolean', 'default' => false, 'description' => 'Preserve repository during deployment.'],
                        ],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Application created successfully.',
                content: new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'uuid' => ['type' => 'string'],
                        ]
                    )
                )
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 403,
                description: 'The token needs the deploy ability to set a manual webhook secret.',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 409,
                description: 'Domain conflicts detected.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Domain conflicts detected. Use force_domain_override=true to proceed.'],
                                'warning' => ['type' => 'string', 'example' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.'],
                                'conflicts' => [
                                    'type' => 'array',
                                    'items' => new OA\Schema(
                                        type: 'object',
                                        properties: [
                                            'domain' => ['type' => 'string', 'example' => 'example.com'],
                                            'resource_name' => ['type' => 'string', 'example' => 'My Application'],
                                            'resource_uuid' => ['type' => 'string', 'nullable' => true, 'example' => 'abc123-def456'],
                                            'resource_type' => ['type' => 'string', 'enum' => ['application', 'service', 'instance'], 'example' => 'application'],
                                            'message' => ['type' => 'string', 'example' => 'Domain example.com is already in use by application \'My Application\''],
                                        ]
                                    ),
                                ],
                            ]
                        )
                    ),
                ]
            ),
        ]
    )]
    public function create_private_deploy_key_application(Request $request)
    {
        return $this->create_application($request, 'private-deploy-key');
    }

    #[OA\Post(
        summary: 'Create (Dockerfile without git)',
        description: 'Create new application based on a simple Dockerfile (without git).',
        path: '/applications/dockerfile',
        operationId: 'create-dockerfile-application',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        requestBody: new OA\RequestBody(
            description: 'Application object that needs to be created.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['project_uuid', 'server_uuid', 'dockerfile'],
                        properties: [
                            'project_uuid' => ['type' => 'string', 'description' => 'The project UUID.'],
                            'server_uuid' => ['type' => 'string', 'description' => 'The server UUID.'],
                            'environment_name' => ['type' => 'string', 'description' => 'The environment name. You need to provide at least one of environment_name or environment_uuid.'],
                            'environment_uuid' => ['type' => 'string', 'description' => 'The environment UUID. You need to provide at least one of environment_name or environment_uuid.'],
                            'dockerfile' => ['type' => 'string', 'description' => 'The Dockerfile content.'],
                            'build_pack' => ['type' => 'string', 'enum' => ['dockerfile'], 'description' => 'The build pack type.'],
                            'ports_exposes' => ['type' => 'string', 'description' => 'The ports to expose.'],
                            'destination_uuid' => ['type' => 'string', 'description' => 'The destination UUID.'],
                            'name' => ['type' => 'string', 'description' => 'The application name.'],
                            'description' => ['type' => 'string', 'description' => 'The application description.'],
                            'domains' => ['type' => 'string', 'description' => 'The application URLs in a comma-separated list.'],
                            'noindex_domains' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'The subset of the application domains served with an X-Robots-Tag: noindex, nofollow response header, keeping them out of search engines. Entries that are not among the application domains are ignored.'],
                            'docker_registry_image_name' => ['type' => 'string', 'description' => 'The docker registry image name.'],
                            'docker_registry_image_tag' => ['type' => 'string', 'description' => 'The docker registry image tag.'],
                            'ports_mappings' => ['type' => 'string', 'description' => 'The ports mappings.'],
                            'base_directory' => ['type' => 'string', 'description' => 'The base directory for all commands.'],
                            'health_check_enabled' => ['type' => 'boolean', 'description' => 'Health check enabled.'],
                            'health_check_path' => ['type' => 'string', 'description' => 'Health check path.'],
                            'health_check_port' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check port.'],
                            'health_check_host' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check host.'],
                            'health_check_method' => ['type' => 'string', 'description' => 'Health check method.'],
                            'health_check_return_code' => ['type' => 'integer', 'description' => 'Health check return code.'],
                            'health_check_scheme' => ['type' => 'string', 'description' => 'Health check scheme.'],
                            'health_check_response_text' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check response text.'],
                            'health_check_interval' => ['type' => 'integer', 'description' => 'Health check interval in seconds.'],
                            'health_check_timeout' => ['type' => 'integer', 'description' => 'Health check timeout in seconds.'],
                            'health_check_retries' => ['type' => 'integer', 'description' => 'Health check retries count.'],
                            'health_check_start_period' => ['type' => 'integer', 'description' => 'Health check start period in seconds.'],
                            'limits_memory' => ['type' => 'string', 'description' => 'Memory limit.'],
                            'limits_memory_swap' => ['type' => 'string', 'description' => 'Memory swap limit.'],
                            'limits_memory_swappiness' => ['type' => 'integer', 'description' => 'Memory swappiness.'],
                            'limits_memory_reservation' => ['type' => 'string', 'description' => 'Memory reservation.'],
                            'limits_cpus' => ['type' => 'string', 'description' => 'CPU limit.'],
                            'limits_cpuset' => ['type' => 'string', 'nullable' => true, 'description' => 'CPU set.'],
                            'limits_cpu_shares' => ['type' => 'integer', 'description' => 'CPU shares.'],
                            'custom_labels' => ['type' => 'string', 'description' => 'Custom labels.'],
                            'replicas' => ['type' => 'integer', 'minimum' => 1, 'maximum' => Application::MAX_REPLICAS, 'description' => 'Number of containers on one server. Not used by the dockercompose build pack.'],
                            'load_balancer_strategy' => ['type' => 'string', 'enum' => ['round_robin', 'least_connections', 'least_time', 'client_ip'], 'description' => 'How the proxy picks a replica for a request. Not used by the dockercompose build pack.'],
                            'is_sticky_session_enabled' => ['type' => 'boolean', 'description' => 'Keep a visitor on one replica with a cookie.'],
                            'sticky_session_cookie_name' => ['type' => 'string', 'description' => 'Name of the sticky session cookie. Lowercase letters, digits, - and _, starting with a letter.'],
                            'sticky_session_max_age' => ['type' => 'integer', 'nullable' => true, 'minimum' => Application::MIN_STICKY_SESSION_MAX_AGE, 'maximum' => Application::MAX_STICKY_SESSION_MAX_AGE, 'description' => 'Seconds that the sticky session cookie lasts. Null lasts until the browser closes.'],
                            'custom_docker_run_options' => ['type' => 'string', 'description' => 'Custom docker run options.'],
                            'custom_docker_build_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker build options, for example --cache-from and --cache-to. Supports the {{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, and {{SOURCE_COMMIT}} placeholders.'],
                            'post_deployment_command' => ['type' => 'string', 'description' => 'Post deployment command.'],
                            'post_deployment_command_container' => ['type' => 'string', 'description' => 'Post deployment command container.'],
                            'pre_deployment_command' => ['type' => 'string', 'description' => 'Pre deployment command.'],
                            'pre_deployment_command_container' => ['type' => 'string', 'description' => 'Pre deployment command container.'],
                            'manual_webhook_secret_github' => ['type' => 'string', 'description' => 'Manual webhook secret for Github. Needs the deploy ability.'],
                            'manual_webhook_secret_gitlab' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitlab. Needs the deploy ability.'],
                            'manual_webhook_secret_bitbucket' => ['type' => 'string', 'description' => 'Manual webhook secret for Bitbucket. Needs the deploy ability.'],
                            'manual_webhook_secret_gitea' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitea. Needs the deploy ability.'],
                            'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'How to set redirect with Traefik / Caddy. www<->non-www.', 'enum' => ['www', 'non-www', 'both']],
                            'instant_deploy' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application should be deployed instantly.'],
                            'is_force_https_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if HTTPS is forced. Defaults to true.'],
                            'is_preview_deployments_enabled' => ['type' => 'boolean', 'description' => 'Enable preview deployments for pull requests.'],
                            'use_build_server' => ['type' => 'boolean', 'nullable' => true, 'description' => 'Use build server.'],
                            'use_build_secrets' => ['type' => 'boolean', 'default' => true, 'description' => 'Use Docker Build Secrets for build-time environment variables.'],
                            'is_git_submodules_enabled' => ['type' => 'boolean', 'description' => 'Clone Git submodules.'],
                            'is_git_lfs_enabled' => ['type' => 'boolean', 'description' => 'Enable Git LFS.'],
                            'is_git_shallow_clone_enabled' => ['type' => 'boolean', 'description' => 'Use a shallow Git clone.'],
                            'is_auto_cancel_queued_deployments_enabled' => ['type' => 'boolean', 'description' => 'Cancel older queued webhook deployments when a newer push arrives. Default: true.'],
                            'is_auto_cancel_building_deployments_enabled' => ['type' => 'boolean', 'description' => 'Also stop an older webhook deployment that is still building when a newer push arrives. A deployment that already started to replace containers always finishes. This also cancels queued webhook deployments. Default: false.'],
                            'disable_build_cache' => ['type' => 'boolean', 'description' => 'Disable the build cache.'],
                            'inject_build_args_to_dockerfile' => ['type' => 'boolean', 'description' => 'Inject build arguments into the Dockerfile build.'],
                            'include_source_commit_in_build' => ['type' => 'boolean', 'description' => 'Include the source commit in the build.'],
                            'include_network_hosts_in_build' => ['type' => 'boolean', 'description' => 'Add the containers of the destination network as build hosts.'],
                            'is_env_sorting_enabled' => ['type' => 'boolean', 'description' => 'Sort environment variables.'],
                            'redact_all_env_values_in_logs' => ['type' => 'boolean', 'description' => 'Redact all environment variable values in logs. When false, only locked (shown once) values are redacted. Requires team admin permissions.'],
                            'include_coolify_default_variables' => ['type' => 'boolean', 'default' => true, 'description' => 'Add the predefined COOLIFY_* variables (COOLIFY_URL, COOLIFY_FQDN, ...) to the environment. Requires team admin permissions. Redeploy to apply it.'],
                            'is_pr_deployments_public_enabled' => ['type' => 'boolean', 'description' => 'Make pull request deployments public.'],
                            'is_pr_deployments_public_approval_required' => ['type' => 'boolean', 'default' => true, 'description' => 'With public pull request deployments, each commit of a pull request from a fork waits for an admin to approve it. Set to false to deploy fork pull requests without approval.'],
                            'use_production_values_in_previews' => ['type' => 'boolean', 'description' => 'Copy the value of a new production environment variable to its preview copy. When false, the preview copy is empty and previews do not get preview variables that still have the production value. Default: true.'],
                            'stop_grace_period' => ['type' => 'integer', 'nullable' => true, 'minimum' => 1, 'maximum' => 3600, 'description' => 'Container stop grace period in seconds.'],
                            'rolling_update_drain_seconds' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 300, 'description' => 'Seconds to wait after the new container is healthy before old containers stop during a rolling update. 0 turns the wait off. Default: 5.'],
                            'docker_images_to_keep' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 100, 'description' => 'Number of Docker images to retain.'],
                            'is_gzip_enabled' => ['type' => 'boolean', 'description' => 'Enable gzip compression.'],
                            'is_stripprefix_enabled' => ['type' => 'boolean', 'description' => 'Enable path prefix stripping.'],
                            'is_permanent_redirect_enabled' => ['type' => 'boolean', 'description' => 'Use permanent redirects (301/308) instead of temporary (302/307) for the HTTP to HTTPS and www redirects. Defaults to false.'],
                            'traefik_certificate_resolver' => ['type' => 'string', 'nullable' => true, 'description' => 'Traefik certificate resolver for this application. Null uses the server setting, "none" uses no resolver.'],
                            'is_container_label_readonly_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Let Coolify manage the container labels. True regenerates custom_labels from domains, redirect, and proxy settings. False keeps custom_labels as you set them: domains, redirect, and basic auth changes then do not change the labels.'],
                            'is_raw_compose_deployment_enabled' => ['type' => 'boolean', 'description' => 'Deploy the raw Docker Compose definition.'],
                            'is_log_drain_enabled' => ['type' => 'boolean', 'description' => 'Enable log drain for the application.'],
                            'is_gpu_enabled' => ['type' => 'boolean', 'description' => 'Enable GPU support.'],
                            'gpu_driver' => ['type' => 'string', 'description' => 'GPU driver name.'],
                            'gpu_count' => ['type' => 'string', 'nullable' => true, 'description' => 'Number of GPUs to allocate.'],
                            'gpu_device_ids' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated GPU device IDs.'],
                            'gpu_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Additional GPU options.'],
                            'is_consistent_container_name_enabled' => ['type' => 'boolean', 'description' => 'Use a consistent container name across deployments.'],
                            'is_image_scan_enabled' => ['type' => 'boolean', 'description' => 'Scan the images of the application for vulnerabilities. Needs image scanning on the server. Default true.'],
                            'custom_internal_name' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom internal container name. Turns is_consistent_container_name_enabled on when that field is not sent; sending it as false together with a name returns 422.'],
                            'custom_container_name_prefix' => ['type' => 'string', 'nullable' => true, 'description' => 'Prefix for generated container names (prefix-20260908T141530). Slugified and unique across the instance.'],
                            'preview_url_template' => ['type' => 'string', 'description' => 'Preview URL template.'],
                            'max_restart_count' => ['type' => 'integer', 'minimum' => 0, 'description' => 'Maximum container restart count before stopping.'],
                            'is_http_basic_auth_enabled' => ['type' => 'boolean', 'description' => 'HTTP Basic Authentication enabled.'],
                            'http_basic_auth_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTP Basic Authentication'],
                            'http_basic_auth_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password for HTTP Basic Authentication'],
                            'http_basic_auth_hash_algorithm' => ['type' => 'string', 'enum' => ['bcrypt', 'argon2id'], 'default' => 'bcrypt', 'description' => 'Hash algorithm for the HTTP Basic Authentication password. Argon2id needs the Caddy proxy, version 2.11 or newer.'],
                            'http_basic_auth_bcrypt_cost' => ['type' => 'integer', 'minimum' => 4, 'maximum' => 14, 'default' => 10, 'description' => 'Bcrypt cost for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_memory_cost' => ['type' => 'integer', 'minimum' => 8192, 'maximum' => 262144, 'default' => 65536, 'description' => 'Argon2id memory cost in KiB for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_time_cost' => ['type' => 'integer', 'minimum' => 1, 'maximum' => 12, 'default' => 4, 'description' => 'Argon2id time cost (iterations) for the HTTP Basic Authentication password.'],
                            'ip_allowlist' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated IP addresses or CIDR ranges allowed to reach the application through the proxy. Empty allows everyone.'],
                            'connect_to_docker_network' => ['type' => 'boolean', 'description' => 'The flag to connect the service to the predefined Docker network.'],
                            'force_domain_override' => ['type' => 'boolean', 'description' => 'Force domain usage even if conflicts are detected. Default is false.'],
                            'autogenerate_domain' => ['type' => 'boolean', 'default' => true, 'description' => 'If true and domains is empty, auto-generate a domain using the server\'s wildcard domain or sslip.io fallback. Ignored for the dockercompose build pack, which uses docker_compose_domains. Default: true.'],
                            'is_container_label_escape_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Escape special characters in labels. By default, $ (and other chars) is escaped. So if you write $ in the labels, it will be saved as $$. If you want to use env variables inside the labels, turn this off.'],
                            'tags' => ['type' => 'array', 'items' => new OA\Items(type: 'string'), 'description' => 'Tags to assign to the application.'],
                        ],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Application created successfully.',
                content: new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'uuid' => ['type' => 'string'],
                        ]
                    )
                )
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 403,
                description: 'The token needs the deploy ability to set a manual webhook secret.',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 409,
                description: 'Domain conflicts detected.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Domain conflicts detected. Use force_domain_override=true to proceed.'],
                                'warning' => ['type' => 'string', 'example' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.'],
                                'conflicts' => [
                                    'type' => 'array',
                                    'items' => new OA\Schema(
                                        type: 'object',
                                        properties: [
                                            'domain' => ['type' => 'string', 'example' => 'example.com'],
                                            'resource_name' => ['type' => 'string', 'example' => 'My Application'],
                                            'resource_uuid' => ['type' => 'string', 'nullable' => true, 'example' => 'abc123-def456'],
                                            'resource_type' => ['type' => 'string', 'enum' => ['application', 'service', 'instance'], 'example' => 'application'],
                                            'message' => ['type' => 'string', 'example' => 'Domain example.com is already in use by application \'My Application\''],
                                        ]
                                    ),
                                ],
                            ]
                        )
                    ),
                ]
            ),
        ]
    )]
    public function create_dockerfile_application(Request $request)
    {
        return $this->create_application($request, 'dockerfile');
    }

    #[OA\Post(
        summary: 'Create (Docker Image without git)',
        description: 'Create new application based on a prebuilt docker image (without git).',
        path: '/applications/dockerimage',
        operationId: 'create-dockerimage-application',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        requestBody: new OA\RequestBody(
            description: 'Application object that needs to be created.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['project_uuid', 'server_uuid', 'docker_registry_image_name'],
                        properties: [
                            'project_uuid' => ['type' => 'string', 'description' => 'The project UUID.'],
                            'server_uuid' => ['type' => 'string', 'description' => 'The server UUID.'],
                            'environment_name' => ['type' => 'string', 'description' => 'The environment name. You need to provide at least one of environment_name or environment_uuid.'],
                            'environment_uuid' => ['type' => 'string', 'description' => 'The environment UUID. You need to provide at least one of environment_name or environment_uuid.'],
                            'docker_registry_image_name' => ['type' => 'string', 'description' => 'The docker registry image name.'],
                            'docker_registry_image_tag' => ['type' => 'string', 'description' => 'The docker registry image tag.'],
                            'ports_exposes' => ['type' => 'string', 'description' => 'The ports to expose.'],
                            'destination_uuid' => ['type' => 'string', 'description' => 'The destination UUID.'],
                            'name' => ['type' => 'string', 'description' => 'The application name.'],
                            'description' => ['type' => 'string', 'description' => 'The application description.'],
                            'domains' => ['type' => 'string', 'description' => 'The application URLs in a comma-separated list.'],
                            'noindex_domains' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'The subset of the application domains served with an X-Robots-Tag: noindex, nofollow response header, keeping them out of search engines. Entries that are not among the application domains are ignored.'],
                            'ports_mappings' => ['type' => 'string', 'description' => 'The ports mappings.'],
                            'health_check_enabled' => ['type' => 'boolean', 'description' => 'Health check enabled.'],
                            'health_check_path' => ['type' => 'string', 'description' => 'Health check path.'],
                            'health_check_port' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check port.'],
                            'health_check_host' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check host.'],
                            'health_check_method' => ['type' => 'string', 'description' => 'Health check method.'],
                            'health_check_return_code' => ['type' => 'integer', 'description' => 'Health check return code.'],
                            'health_check_scheme' => ['type' => 'string', 'description' => 'Health check scheme.'],
                            'health_check_response_text' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check response text.'],
                            'health_check_interval' => ['type' => 'integer', 'description' => 'Health check interval in seconds.'],
                            'health_check_timeout' => ['type' => 'integer', 'description' => 'Health check timeout in seconds.'],
                            'health_check_retries' => ['type' => 'integer', 'description' => 'Health check retries count.'],
                            'health_check_start_period' => ['type' => 'integer', 'description' => 'Health check start period in seconds.'],
                            'limits_memory' => ['type' => 'string', 'description' => 'Memory limit.'],
                            'limits_memory_swap' => ['type' => 'string', 'description' => 'Memory swap limit.'],
                            'limits_memory_swappiness' => ['type' => 'integer', 'description' => 'Memory swappiness.'],
                            'limits_memory_reservation' => ['type' => 'string', 'description' => 'Memory reservation.'],
                            'limits_cpus' => ['type' => 'string', 'description' => 'CPU limit.'],
                            'limits_cpuset' => ['type' => 'string', 'nullable' => true, 'description' => 'CPU set.'],
                            'limits_cpu_shares' => ['type' => 'integer', 'description' => 'CPU shares.'],
                            'custom_labels' => ['type' => 'string', 'description' => 'Custom labels.'],
                            'replicas' => ['type' => 'integer', 'minimum' => 1, 'maximum' => Application::MAX_REPLICAS, 'description' => 'Number of containers on one server. Not used by the dockercompose build pack.'],
                            'load_balancer_strategy' => ['type' => 'string', 'enum' => ['round_robin', 'least_connections', 'least_time', 'client_ip'], 'description' => 'How the proxy picks a replica for a request. Not used by the dockercompose build pack.'],
                            'is_sticky_session_enabled' => ['type' => 'boolean', 'description' => 'Keep a visitor on one replica with a cookie.'],
                            'sticky_session_cookie_name' => ['type' => 'string', 'description' => 'Name of the sticky session cookie. Lowercase letters, digits, - and _, starting with a letter.'],
                            'sticky_session_max_age' => ['type' => 'integer', 'nullable' => true, 'minimum' => Application::MIN_STICKY_SESSION_MAX_AGE, 'maximum' => Application::MAX_STICKY_SESSION_MAX_AGE, 'description' => 'Seconds that the sticky session cookie lasts. Null lasts until the browser closes.'],
                            'custom_docker_run_options' => ['type' => 'string', 'description' => 'Custom docker run options.'],
                            'custom_docker_build_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker build options, for example --cache-from and --cache-to. Supports the {{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, and {{SOURCE_COMMIT}} placeholders.'],
                            'post_deployment_command' => ['type' => 'string', 'description' => 'Post deployment command.'],
                            'post_deployment_command_container' => ['type' => 'string', 'description' => 'Post deployment command container.'],
                            'pre_deployment_command' => ['type' => 'string', 'description' => 'Pre deployment command.'],
                            'pre_deployment_command_container' => ['type' => 'string', 'description' => 'Pre deployment command container.'],
                            'manual_webhook_secret_github' => ['type' => 'string', 'description' => 'Manual webhook secret for Github. Needs the deploy ability.'],
                            'manual_webhook_secret_gitlab' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitlab. Needs the deploy ability.'],
                            'manual_webhook_secret_bitbucket' => ['type' => 'string', 'description' => 'Manual webhook secret for Bitbucket. Needs the deploy ability.'],
                            'manual_webhook_secret_gitea' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitea. Needs the deploy ability.'],
                            'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'How to set redirect with Traefik / Caddy. www<->non-www.', 'enum' => ['www', 'non-www', 'both']],
                            'instant_deploy' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application should be deployed instantly.'],
                            'is_force_https_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if HTTPS is forced. Defaults to true.'],
                            'is_preview_deployments_enabled' => ['type' => 'boolean', 'description' => 'Enable preview deployments for pull requests.'],
                            'use_build_server' => ['type' => 'boolean', 'nullable' => true, 'description' => 'Use build server.'],
                            'use_build_secrets' => ['type' => 'boolean', 'default' => true, 'description' => 'Use Docker Build Secrets for build-time environment variables.'],
                            'is_git_submodules_enabled' => ['type' => 'boolean', 'description' => 'Clone Git submodules.'],
                            'is_git_lfs_enabled' => ['type' => 'boolean', 'description' => 'Enable Git LFS.'],
                            'is_git_shallow_clone_enabled' => ['type' => 'boolean', 'description' => 'Use a shallow Git clone.'],
                            'is_auto_cancel_queued_deployments_enabled' => ['type' => 'boolean', 'description' => 'Cancel older queued webhook deployments when a newer push arrives. Default: true.'],
                            'is_auto_cancel_building_deployments_enabled' => ['type' => 'boolean', 'description' => 'Also stop an older webhook deployment that is still building when a newer push arrives. A deployment that already started to replace containers always finishes. This also cancels queued webhook deployments. Default: false.'],
                            'disable_build_cache' => ['type' => 'boolean', 'description' => 'Disable the build cache.'],
                            'inject_build_args_to_dockerfile' => ['type' => 'boolean', 'description' => 'Inject build arguments into the Dockerfile build.'],
                            'include_source_commit_in_build' => ['type' => 'boolean', 'description' => 'Include the source commit in the build.'],
                            'include_network_hosts_in_build' => ['type' => 'boolean', 'description' => 'Add the containers of the destination network as build hosts.'],
                            'is_env_sorting_enabled' => ['type' => 'boolean', 'description' => 'Sort environment variables.'],
                            'redact_all_env_values_in_logs' => ['type' => 'boolean', 'description' => 'Redact all environment variable values in logs. When false, only locked (shown once) values are redacted. Requires team admin permissions.'],
                            'include_coolify_default_variables' => ['type' => 'boolean', 'default' => true, 'description' => 'Add the predefined COOLIFY_* variables (COOLIFY_URL, COOLIFY_FQDN, ...) to the environment. Requires team admin permissions. Redeploy to apply it.'],
                            'is_pr_deployments_public_enabled' => ['type' => 'boolean', 'description' => 'Make pull request deployments public.'],
                            'is_pr_deployments_public_approval_required' => ['type' => 'boolean', 'default' => true, 'description' => 'With public pull request deployments, each commit of a pull request from a fork waits for an admin to approve it. Set to false to deploy fork pull requests without approval.'],
                            'use_production_values_in_previews' => ['type' => 'boolean', 'description' => 'Copy the value of a new production environment variable to its preview copy. When false, the preview copy is empty and previews do not get preview variables that still have the production value. Default: true.'],
                            'stop_grace_period' => ['type' => 'integer', 'nullable' => true, 'minimum' => 1, 'maximum' => 3600, 'description' => 'Container stop grace period in seconds.'],
                            'rolling_update_drain_seconds' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 300, 'description' => 'Seconds to wait after the new container is healthy before old containers stop during a rolling update. 0 turns the wait off. Default: 5.'],
                            'docker_images_to_keep' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 100, 'description' => 'Number of Docker images to retain.'],
                            'is_gzip_enabled' => ['type' => 'boolean', 'description' => 'Enable gzip compression.'],
                            'is_stripprefix_enabled' => ['type' => 'boolean', 'description' => 'Enable path prefix stripping.'],
                            'is_permanent_redirect_enabled' => ['type' => 'boolean', 'description' => 'Use permanent redirects (301/308) instead of temporary (302/307) for the HTTP to HTTPS and www redirects. Defaults to false.'],
                            'traefik_certificate_resolver' => ['type' => 'string', 'nullable' => true, 'description' => 'Traefik certificate resolver for this application. Null uses the server setting, "none" uses no resolver.'],
                            'is_container_label_readonly_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Let Coolify manage the container labels. True regenerates custom_labels from domains, redirect, and proxy settings. False keeps custom_labels as you set them: domains, redirect, and basic auth changes then do not change the labels.'],
                            'is_raw_compose_deployment_enabled' => ['type' => 'boolean', 'description' => 'Deploy the raw Docker Compose definition.'],
                            'is_log_drain_enabled' => ['type' => 'boolean', 'description' => 'Enable log drain for the application.'],
                            'is_gpu_enabled' => ['type' => 'boolean', 'description' => 'Enable GPU support.'],
                            'gpu_driver' => ['type' => 'string', 'description' => 'GPU driver name.'],
                            'gpu_count' => ['type' => 'string', 'nullable' => true, 'description' => 'Number of GPUs to allocate.'],
                            'gpu_device_ids' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated GPU device IDs.'],
                            'gpu_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Additional GPU options.'],
                            'is_consistent_container_name_enabled' => ['type' => 'boolean', 'description' => 'Use a consistent container name across deployments.'],
                            'is_image_scan_enabled' => ['type' => 'boolean', 'description' => 'Scan the images of the application for vulnerabilities. Needs image scanning on the server. Default true.'],
                            'custom_internal_name' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom internal container name. Turns is_consistent_container_name_enabled on when that field is not sent; sending it as false together with a name returns 422.'],
                            'custom_container_name_prefix' => ['type' => 'string', 'nullable' => true, 'description' => 'Prefix for generated container names (prefix-20260908T141530). Slugified and unique across the instance.'],
                            'preview_url_template' => ['type' => 'string', 'description' => 'Preview URL template.'],
                            'max_restart_count' => ['type' => 'integer', 'minimum' => 0, 'description' => 'Maximum container restart count before stopping.'],
                            'is_http_basic_auth_enabled' => ['type' => 'boolean', 'description' => 'HTTP Basic Authentication enabled.'],
                            'http_basic_auth_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTP Basic Authentication'],
                            'http_basic_auth_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password for HTTP Basic Authentication'],
                            'http_basic_auth_hash_algorithm' => ['type' => 'string', 'enum' => ['bcrypt', 'argon2id'], 'default' => 'bcrypt', 'description' => 'Hash algorithm for the HTTP Basic Authentication password. Argon2id needs the Caddy proxy, version 2.11 or newer.'],
                            'http_basic_auth_bcrypt_cost' => ['type' => 'integer', 'minimum' => 4, 'maximum' => 14, 'default' => 10, 'description' => 'Bcrypt cost for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_memory_cost' => ['type' => 'integer', 'minimum' => 8192, 'maximum' => 262144, 'default' => 65536, 'description' => 'Argon2id memory cost in KiB for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_time_cost' => ['type' => 'integer', 'minimum' => 1, 'maximum' => 12, 'default' => 4, 'description' => 'Argon2id time cost (iterations) for the HTTP Basic Authentication password.'],
                            'ip_allowlist' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated IP addresses or CIDR ranges allowed to reach the application through the proxy. Empty allows everyone.'],
                            'connect_to_docker_network' => ['type' => 'boolean', 'description' => 'The flag to connect the service to the predefined Docker network.'],
                            'force_domain_override' => ['type' => 'boolean', 'description' => 'Force domain usage even if conflicts are detected. Default is false.'],
                            'autogenerate_domain' => ['type' => 'boolean', 'default' => true, 'description' => 'If true and domains is empty, auto-generate a domain using the server\'s wildcard domain or sslip.io fallback. Ignored for the dockercompose build pack, which uses docker_compose_domains. Default: true.'],
                            'is_container_label_escape_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Escape special characters in labels. By default, $ (and other chars) is escaped. So if you write $ in the labels, it will be saved as $$. If you want to use env variables inside the labels, turn this off.'],
                            'tags' => ['type' => 'array', 'items' => new OA\Items(type: 'string'), 'description' => 'Tags to assign to the application.'],
                        ],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Application created successfully.',
                content: new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'uuid' => ['type' => 'string'],
                        ]
                    )
                )
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 403,
                description: 'The token needs the deploy ability to set a manual webhook secret.',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 409,
                description: 'Domain conflicts detected.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Domain conflicts detected. Use force_domain_override=true to proceed.'],
                                'warning' => ['type' => 'string', 'example' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.'],
                                'conflicts' => [
                                    'type' => 'array',
                                    'items' => new OA\Schema(
                                        type: 'object',
                                        properties: [
                                            'domain' => ['type' => 'string', 'example' => 'example.com'],
                                            'resource_name' => ['type' => 'string', 'example' => 'My Application'],
                                            'resource_uuid' => ['type' => 'string', 'nullable' => true, 'example' => 'abc123-def456'],
                                            'resource_type' => ['type' => 'string', 'enum' => ['application', 'service', 'instance'], 'example' => 'application'],
                                            'message' => ['type' => 'string', 'example' => 'Domain example.com is already in use by application \'My Application\''],
                                        ]
                                    ),
                                ],
                            ]
                        )
                    ),
                ]
            ),
        ]
    )]
    public function create_dockerimage_application(Request $request)
    {
        return $this->create_application($request, 'dockerimage');
    }

    private function create_application(Request $request, $type)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        // removeUnnecessaryFieldsFromRequest() strips force_domain_override before the docker_compose_domains checks run.
        $forceDomainOverride = $request->boolean('force_domain_override');

        if ($request->instant_deploy) {
            abort_unless($request->user()->tokenCan('deploy') || $request->user()->tokenCan('root'), 403, 'Missing required permissions: deploy');
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }
        $allowedFields = ['project_uuid', 'environment_name', 'environment_uuid', 'server_uuid', 'destination_uuid', 'type', 'name', 'description', 'is_static', 'is_spa', 'is_auto_deploy_enabled', 'is_force_https_enabled', 'is_preview_deployments_enabled', 'domains', 'noindex_domains', 'git_repository', 'git_branch', 'git_commit_sha', 'git_https_username', 'git_https_password', 'private_key_uuid', 'docker_registry_image_name', 'docker_registry_image_tag', 'build_pack', 'install_command', 'build_command', 'start_command', 'ports_exposes', 'ports_mappings', 'custom_network_aliases', 'replicas', 'base_directory', 'publish_directory', 'health_check_enabled', 'health_check_type', 'health_check_command', 'health_check_path', 'health_check_port', 'health_check_host', 'health_check_method', 'health_check_return_code', 'health_check_scheme', 'health_check_response_text', 'health_check_interval', 'health_check_timeout', 'health_check_retries', 'health_check_start_period', 'limits_memory', 'limits_memory_swap', 'limits_memory_swappiness', 'limits_memory_reservation', 'limits_cpus', 'limits_cpuset', 'limits_cpu_shares', 'custom_labels', 'custom_docker_run_options', 'custom_docker_build_options', 'post_deployment_command', 'post_deployment_command_container', 'pre_deployment_command', 'pre_deployment_command_container',  'manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea', 'redirect', 'github_app_uuid', 'gitea_app_uuid', 'instant_deploy', 'dockerfile', 'dockerfile_location', 'dockerfile_target_build', 'docker_compose_location', 'docker_compose_raw', 'docker_compose_custom_start_command', 'docker_compose_custom_build_command', 'docker_compose_domains', 'watch_paths', 'use_build_server', 'use_build_secrets', 'static_image', 'custom_nginx_configuration', 'is_http_basic_auth_enabled', 'http_basic_auth_username', 'http_basic_auth_password', 'http_basic_auth_hash_algorithm', 'http_basic_auth_bcrypt_cost', 'http_basic_auth_argon2id_memory_cost', 'http_basic_auth_argon2id_time_cost', 'ip_allowlist', 'load_balancer_strategy', 'is_sticky_session_enabled', 'sticky_session_cookie_name', 'sticky_session_max_age', 'connect_to_docker_network', 'force_domain_override', 'autogenerate_domain', 'is_container_label_escape_enabled', 'tags', 'is_preserve_repository_enabled', 'preview_url_template', 'max_restart_count', ...self::APPLICATION_SETTING_FIELDS];

        $validator = customApiValidator($request->all(), [
            'name' => ValidationPatterns::nameRules(required: false, nullable: false),
            'description' => ValidationPatterns::descriptionRules(),
            'project_uuid' => 'string|required',
            'environment_name' => 'string|nullable',
            'environment_uuid' => 'string|nullable',
            'server_uuid' => 'string|required',
            'destination_uuid' => 'string',
            'is_http_basic_auth_enabled' => 'boolean',
            'http_basic_auth_username' => 'required_if:is_http_basic_auth_enabled,true|string|nullable',
            // bcrypt ignores everything after 72 bytes. Labels for Traefik always use bcrypt and are also generated on
            // Caddy servers when "Labels for all supported proxies" is selected, so that the proxy can be switched easily.
            'http_basic_auth_password' => 'required_if:is_http_basic_auth_enabled,true|string|nullable|max:72',
            'autogenerate_domain' => 'boolean',
            'tags' => 'array|nullable',
            'tags.*' => 'string|min:2',
        ], ValidationPatterns::combinedMessages());

        $extraFields = array_diff(array_keys($request->all()), $allowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            if (! empty($extraFields)) {
                foreach ($extraFields as $field) {
                    $errors->add($field, $this->extraApplicationFieldMessage($field));
                }
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        if ($type !== 'public' && $request->hasAny(['git_https_username', 'git_https_password'])) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['git_https_password' => ['HTTPS credentials can only be used with a public or custom Git host repository (POST /applications/public).']],
            ], 422);
        }

        if ($request->filled('docker_compose_raw')) {
            try {
                if (! is_string($request->input('docker_compose_raw'))) {
                    throw new \Exception('The docker_compose_raw field must be a string.');
                }
                validateDockerComposeForInjection($request->input('docker_compose_raw'));
            } catch (\Exception $e) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'docker_compose_raw' => [$e->getMessage()],
                    ],
                ], 422);
            }
        }

        $tags = $this->resolveTags($request->input('tags') ?? [], $teamId, 'tags');
        if ($tags instanceof JsonResponse) {
            return $tags;
        }

        $environmentUuid = $request->environment_uuid;
        $environmentName = $request->environment_name;
        if (blank($environmentUuid) && blank($environmentName)) {
            return response()->json(['message' => 'You need to provide at least one of environment_name or environment_uuid.'], 422);
        }
        $serverUuid = $request->server_uuid;
        $fqdn = $request->domains;
        if ($request->has('domains') && is_string($request->domains)) {
            $fqdn = ValidationPatterns::normalizeApplicationDomains($request->domains);
            $request->offsetSet('domains', $fqdn);
        }
        // A Docker Compose application uses per-service domains; a top-level domain is never routed.
        $autogenerateDomain = $request->boolean('autogenerate_domain', true) && $request->build_pack !== 'dockercompose';
        $forceDomainOverride = $request->boolean('force_domain_override');
        $instantDeploy = $request->instant_deploy;
        $useBuildServer = $request->use_build_server;
        $useBuildSecrets = $request->use_build_secrets;
        $isStatic = $request->is_static;
        $isSpa = $request->is_spa;
        $isAutoDeployEnabled = $request->is_auto_deploy_enabled;
        $isForceHttpsEnabled = $request->is_force_https_enabled;
        $isPreviewDeploymentsEnabled = $request->is_preview_deployments_enabled;
        $connectToDockerNetwork = $request->connect_to_docker_network;
        $customNginxConfiguration = $request->custom_nginx_configuration;
        $isContainerLabelEscapeEnabled = $request->boolean('is_container_label_escape_enabled', true);
        $isPreserveRepositoryEnabled = $request->boolean('is_preserve_repository_enabled', false);
        $applicationSettings = $this->applicationSettingsFromRequest($request);

        $requestedBuildPack = in_array($type, ['public', 'private-gh-app', 'private-gitea-app', 'private-deploy-key'], true)
            ? $request->input('build_pack')
            : $type;
        if (($applicationSettings['is_raw_compose_deployment_enabled'] ?? false) && $requestedBuildPack !== 'dockercompose') {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => [
                    'is_raw_compose_deployment_enabled' => ['Raw compose deployment can only be enabled for Docker Compose applications.'],
                ],
            ], 422);
        }
        $accessErrors = ($applicationSettings['is_raw_compose_deployment_enabled'] ?? false)
            ? Application::unsupportedProxyAccessErrors($request->boolean('is_http_basic_auth_enabled'), $request->input('ip_allowlist'))
            : [];
        if ($accessErrors !== []) {
            return $this->unsupportedProxyAccessResponse($accessErrors);
        }

        if (! is_null($customNginxConfiguration)) {
            if (! isBase64Encoded($customNginxConfiguration)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'custom_nginx_configuration' => ['The custom_nginx_configuration should be base64 encoded.'],
                    ],
                ], 422);
            }
            $customNginxConfiguration = base64_decode($customNginxConfiguration);
            if (mb_detect_encoding($customNginxConfiguration, 'UTF-8', true) === false) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'custom_nginx_configuration' => ['The custom_nginx_configuration should be base64 encoded.'],
                    ],
                ], 422);
            }
            $request->merge([
                'custom_nginx_configuration' => $customNginxConfiguration,
            ]);
        }

        $project = Project::whereTeamId($teamId)->whereUuid($request->project_uuid)->first();
        if (! $project) {
            return response()->json(['message' => 'Project not found.'], 404);
        }
        $environment = $project->environments()->where('name', $environmentName)->first();
        if (! $environment) {
            $environment = $project->environments()->where('uuid', $environmentUuid)->first();
        }
        if (! $environment) {
            return response()->json(['message' => 'Environment not found.'], 404);
        }
        $this->authorize('create', [Application::class, $environment]);
        $server = Server::whereTeamId($teamId)->whereUuid($serverUuid)->first();
        if (! $server) {
            return response()->json(['message' => 'Server not found.'], 404);
        }
        $this->authorize('placeResource', $server);
        if ($request->boolean('use_build_server')) {
            $this->authorize('useBuildServers', $environment);
        }
        if (! $server->canHostResources()) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['server_uuid' => ['The specified server is configured as a build server and cannot host resources.']],
            ], 422);
        }
        $destinations = $server->destinations();
        if ($destinations->count() == 0) {
            return response()->json(['message' => 'Server has no destinations.'], 400);
        }
        if ($destinations->count() > 1 && ! $request->has('destination_uuid')) {
            return response()->json(['message' => 'Server has multiple destinations and you do not set destination_uuid.'], 400);
        }
        $destination = $destinations->first();
        if ($destinations->count() > 1 && $request->has('destination_uuid')) {
            $destination = $destinations->where('uuid', $request->destination_uuid)->first();
            if (! $destination) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'destination_uuid' => ['Provided destination_uuid does not belong to the specified server.'],
                    ],
                ], 422);
            }
        }
        if ($prefixValidation = $this->containerNamePrefixValidationResponse($applicationSettings, $destination->server)) {
            return $prefixValidation;
        }
        if ($internalNameValidation = $this->customInternalNameValidationResponse($applicationSettings, $destination->server)) {
            return $internalNameValidation;
        }
        $requestedApplication = (new Application)->forceFill(['build_pack' => $requestedBuildPack, ...$request->only(['ports_mappings', 'custom_docker_run_options'])])
            ->setRelation('destination', $destination)
            ->setRelation('settings', (new ApplicationSetting)->forceFill($applicationSettings));
        if ($replicasValidation = $this->replicasValidationResponse($request, $requestedApplication)) {
            return $replicasValidation;
        }
        if ($loadBalancerValidation = $this->loadBalancerValidationResponse($request, $requestedApplication)) {
            return $loadBalancerValidation;
        }
        if ($type === 'public') {
            $validationRules = [
                'git_repository' => ['string', 'required', new ValidGitRepositoryUrl],
                'git_branch' => ['string', 'required', new ValidGitBranch],
                'build_pack' => ['required', Rule::enum(BuildPackTypes::class)],
                'ports_exposes' => ['nullable', ...ValidationPatterns::exposedPortsRules()],
                'docker_compose_domains' => 'array|nullable',
                'docker_compose_domains.*' => 'array:name,domain,redirect',
                'docker_compose_domains.*.name' => 'string|required',
                'docker_compose_domains.*.domain' => ValidationPatterns::applicationDomainRules(),
                'docker_compose_domains.*.redirect' => 'nullable|string|in:www,non-www,both',
            ];
            // ports_exposes is not required for dockercompose
            if ($request->build_pack === 'dockercompose') {
                $validationRules['ports_exposes'] = 'string';
                $request->offsetSet('ports_exposes', '80');
            }
            $validationRules = array_merge(sharedDataApplications(), $validationRules);
            $validationMessages = [
                'docker_compose_domains.*.array' => 'An item in the docker_compose_domains array has invalid fields. Only name, domain, and redirect fields are supported.',
            ];
            $validator = Validator::make($request->all(), $validationRules, $validationMessages);
            if ($validator->fails()) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => $validator->errors(),
                ], 422);
            }
            // For dockercompose applications, domains (fqdn) field should not be used
            // Only docker_compose_domains should be used to set domains for individual services
            if ($request->build_pack === 'dockercompose' && $request->has('domains')) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'domains' => ['The domains field cannot be used for dockercompose applications. Use docker_compose_domains instead to set domains for individual services.'],
                    ],
                ], 422);
            }
            if (! $request->has('name')) {
                $request->offsetSet('name', generate_application_name($request->git_repository, $request->git_branch));
            }
            $return = $this->validateDataApplications($request, $server);
            if ($return instanceof JsonResponse) {
                return $return;
            }

            $application = new Application;
            removeUnnecessaryFieldsFromRequest($request);

            $application->fill($request->only($allowedFields));
            $dockerComposeDomainsJson = collect();
            if ($request->has('docker_compose_domains')) {
                $dockerComposeDomains = collect($request->docker_compose_domains);

                // Collect all URLs from all docker_compose_domains items
                $urls = $dockerComposeDomains->flatMap(function ($item) {
                    $domainValue = data_get($item, 'domain');
                    if (blank($domainValue)) {
                        return [];
                    }

                    return str($domainValue)->replaceStart(',', '')->replaceEnd(',', '')->trim()->explode(',')->map(fn ($url) => trim($url))->filter();
                });

                $errors = [];
                $urls = $urls->map(function ($url) use (&$errors) {
                    if (! isValidDomainUrl($url)) {
                        $errors[] = "Invalid URL: {$url}";

                        return $url;
                    }
                    $scheme = parse_url($url, PHP_URL_SCHEME) ?? '';
                    if (! in_array(strtolower($scheme), ['http', 'https'])) {
                        $errors[] = "Invalid URL scheme: {$scheme} for URL: {$url}. Only http and https are supported.";
                    }

                    return $url;
                });

                $duplicates = $urls->duplicates()->unique()->values();
                if ($duplicates->isNotEmpty() && ! $forceDomainOverride) {
                    $errors[] = 'The current request contains conflicting URLs: '.implode(', ', $duplicates->toArray()).' Use force_domain_override=true to proceed.';
                }

                if (count($errors) > 0) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['docker_compose_domains' => $errors],
                    ], 422);
                }

                // Check for domain conflicts
                if ($urls->isNotEmpty()) {
                    $result = checkIfDomainIsAlreadyUsedViaAPI($urls, $teamId);
                    if (isset($result['error'])) {
                        return response()->json([
                            'message' => 'Validation failed.',
                            'errors' => ['docker_compose_domains' => [$result['error']]],
                        ], 422);
                    }

                    if ($result['hasConflicts'] && ! $forceDomainOverride) {
                        return response()->json([
                            'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                            'conflicts' => $result['conflicts'],
                            'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
                        ], 409);
                    }
                }

                $dockerComposeDomains->each(function ($domain) use ($dockerComposeDomainsJson) {
                    $entry = ['domain' => data_get($domain, 'domain')];
                    $redirect = data_get($domain, 'redirect');
                    if (in_array($redirect, ['www', 'non-www', 'both'], true)) {
                        $entry['redirect'] = $redirect;
                    }
                    $dockerComposeDomainsJson->put(data_get($domain, 'name'), $entry);
                });
                $request->offsetUnset('docker_compose_domains');
            }
            if ($dockerComposeDomainsJson->count() > 0) {
                [$dockerComposeDomainsJson, $domainPortOverrides] = $this->normalizeDockerComposeDomainPorts($dockerComposeDomainsJson);
                $application->docker_compose_domains = json_encode($dockerComposeDomainsJson);
                $application->domain_port_overrides = $domainPortOverrides;
            }
            $gitRepository = $application->git_repository;
            $httpsRepository = sshGitUrlToHttps($gitRepository);
            if (is_string($httpsRepository)) {
                $gitRepository = $httpsRepository;
                $application->git_repository = $httpsRepository;
            }
            try {
                $repository_url_parsed = Url::fromString($gitRepository, ['http', 'https', 'git']);
            } catch (\InvalidArgumentException $e) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['git_repository' => [$e->getMessage()]],
                ], 422);
            }
            $git_host = $repository_url_parsed->getHost();
            if ($request->filled('git_https_password')) {
                if ($git_host === 'github.com') {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['git_https_password' => ['HTTPS credentials are not used for github.com. Use a GitHub App (POST /applications/private-github-app) for a private GitHub repository.']],
                    ], 422);
                }
                $application->git_https_password = $request->input('git_https_password');
            } elseif ($request->filled('git_https_username')) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['git_https_password' => ['The git_https_password is required with git_https_username.']],
                ], 422);
            }
            if ($git_host === 'github.com') {
                $application->source_type = GithubApp::class;
                $application->source_id = GithubApp::find(0)->id;
                $application->git_repository = str($repository_url_parsed->getSegment(1).'/'.$repository_url_parsed->getSegment(2))->trim()->toString();
            }
            $application->fqdn = $fqdn;
            $application->destination_id = $destination->id;
            $application->destination_type = $destination->getMorphClass();
            $application->environment_id = $environment->id;
            if ($imageNameValidation = $this->sharedImageNameValidationResponse($application)) {
                return $imageNameValidation;
            }
            $application->save();
            $this->applyApplicationSettings($application, $applicationSettings);
            if (isset($isStatic)) {
                $application->settings->is_static = $isStatic;
                $application->settings->save();
            }
            if (isset($isSpa)) {
                $application->settings->is_spa = $isSpa;
                $application->settings->save();
            }
            if (isset($isAutoDeployEnabled)) {
                $application->settings->is_auto_deploy_enabled = $isAutoDeployEnabled;
                $application->settings->save();
            }
            if (isset($isForceHttpsEnabled)) {
                $application->settings->is_force_https_enabled = $isForceHttpsEnabled;
                $application->settings->save();
            }
            if (isset($isPreviewDeploymentsEnabled)) {
                $application->settings->is_preview_deployments_enabled = $isPreviewDeploymentsEnabled;
                $application->settings->save();
            }
            if (isset($connectToDockerNetwork)) {
                $application->settings->connect_to_docker_network = $connectToDockerNetwork;
                $application->settings->save();
            }
            if (isset($useBuildServer)) {
                $application->settings->is_build_server_enabled = $useBuildServer;
                $application->settings->save();
            }
            if (isset($useBuildSecrets)) {
                $application->settings->use_build_secrets = $useBuildSecrets;
                $application->settings->save();
            }
            if (isset($isContainerLabelEscapeEnabled)) {
                $application->settings->is_container_label_escape_enabled = $isContainerLabelEscapeEnabled;
                $application->settings->save();
            }
            if (isset($isPreserveRepositoryEnabled)) {
                $application->settings->is_preserve_repository_enabled = $isPreserveRepositoryEnabled;
                $application->settings->save();
            }
            $application->refresh();
            // Auto-generate domain if requested and no custom domain provided
            if ($autogenerateDomain && blank($fqdn)) {
                $application->fqdn = generateUrl(server: $server, random: $application->uuid);
                $application->save();
            }
            if ($application->settings->is_container_label_readonly_enabled) {
                $application->custom_labels = str(implode('|coolify|', generateLabelsApplication($application)))->replace('|coolify|', "\n");
                $application->save();
            }
            if ($tags !== []) {
                $this->attachTagsToResource($application, $tags, $teamId);
            }
            app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);
            $application->isConfigurationChanged(true);

            if ($instantDeploy) {
                $deployment_uuid = new_public_id();

                $result = queue_application_deployment(
                    application: $application,
                    deployment_uuid: $deployment_uuid,
                    no_questions_asked: true,
                    is_api: true,
                );
                if ($result['status'] === 'skipped') {
                    return response()->json([
                        'message' => $result['message'],
                    ], 200);
                }
            } else {
                if ($application->build_pack === 'dockercompose') {
                    LoadComposeFile::dispatch($application);
                }
            }

            auditLog('api.application.created', [
                'team_id' => $teamId,
                'application_uuid' => data_get($application, 'uuid'),
                'application_name' => data_get($application, 'name'),
                'application_type' => $type,
                'build_pack' => data_get($application, 'build_pack'),
                'instant_deploy' => (bool) ($instantDeploy ?? false),
            ]);

            return response()->json(serializeApiResponse([
                'uuid' => data_get($application, 'uuid'),
                'domains' => data_get($application, 'fqdn'),
            ]))->setStatusCode(201);
        } elseif (in_array($type, ['private-gh-app', 'private-gitea-app'], true)) {
            $sourceUuidField = $type === 'private-gh-app' ? 'github_app_uuid' : 'gitea_app_uuid';
            $validationRules = [
                'git_repository' => 'string|required',
                'git_branch' => ['string', 'required', new ValidGitBranch],
                'build_pack' => ['required', Rule::enum(BuildPackTypes::class)],
                'ports_exposes' => ['nullable', ...ValidationPatterns::exposedPortsRules()],
                $sourceUuidField => 'string|required',
                'watch_paths' => 'string|nullable',
                'docker_compose_domains' => 'array|nullable',
                'docker_compose_domains.*' => 'array:name,domain,redirect',
                'docker_compose_domains.*.name' => 'string|required',
                'docker_compose_domains.*.domain' => ValidationPatterns::applicationDomainRules(),
                'docker_compose_domains.*.redirect' => 'nullable|string|in:www,non-www,both',
            ];
            $validationRules = array_merge(sharedDataApplications(), $validationRules);
            $validationMessages = [
                'docker_compose_domains.*.array' => 'An item in the docker_compose_domains array has invalid fields. Only name, domain, and redirect fields are supported.',
            ];
            $validator = Validator::make($request->all(), $validationRules, $validationMessages);
            if ($validator->fails()) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => $validator->errors(),
                ], 422);
            }
            // For dockercompose applications, domains (fqdn) field should not be used
            // Only docker_compose_domains should be used to set domains for individual services
            if ($request->build_pack === 'dockercompose' && $request->has('domains')) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'domains' => ['The domains field cannot be used for dockercompose applications. Use docker_compose_domains instead to set domains for individual services.'],
                    ],
                ], 422);
            }

            if (! $request->has('name')) {
                $request->offsetSet('name', generate_application_name($request->git_repository, $request->git_branch));
            }
            if ($request->build_pack === 'dockercompose') {
                $request->offsetSet('ports_exposes', '80');
            }

            $return = $this->validateDataApplications($request, $server);
            if ($return instanceof JsonResponse) {
                return $return;
            }
            $this->authorize('useTeamCredentials', $environment);
            $sourceRepository = $type === 'private-gh-app'
                ? $this->githubAppRepository($request->github_app_uuid, $request->git_repository, $teamId)
                : $this->gitSourceRepository($this->teamSourceByUuid(GiteaApp::class, $request->gitea_app_uuid, $teamId), $request->git_repository);
            if ($sourceRepository instanceof JsonResponse) {
                return $sourceRepository;
            }
            ['source' => $source, 'repository' => $gitRepository, 'repository_project_id' => $repository_project_id] = $sourceRepository;

            $application = new Application;
            removeUnnecessaryFieldsFromRequest($request);

            $application->fill($request->only($allowedFields));

            $dockerComposeDomainsJson = collect();
            if ($request->has('docker_compose_domains')) {
                $dockerComposeDomains = collect($request->docker_compose_domains);

                // Collect all URLs from all docker_compose_domains items
                $urls = $dockerComposeDomains->flatMap(function ($item) {
                    $domainValue = data_get($item, 'domain');
                    if (blank($domainValue)) {
                        return [];
                    }

                    return str($domainValue)->replaceStart(',', '')->replaceEnd(',', '')->trim()->explode(',')->map(fn ($url) => trim($url))->filter();
                });

                $errors = [];
                $urls = $urls->map(function ($url) use (&$errors) {
                    if (! isValidDomainUrl($url)) {
                        $errors[] = "Invalid URL: {$url}";

                        return $url;
                    }
                    $scheme = parse_url($url, PHP_URL_SCHEME) ?? '';
                    if (! in_array(strtolower($scheme), ['http', 'https'])) {
                        $errors[] = "Invalid URL scheme: {$scheme} for URL: {$url}. Only http and https are supported.";
                    }

                    return $url;
                });

                $duplicates = $urls->duplicates()->unique()->values();
                if ($duplicates->isNotEmpty() && ! $forceDomainOverride) {
                    $errors[] = 'The current request contains conflicting URLs: '.implode(', ', $duplicates->toArray()).' Use force_domain_override=true to proceed. ';
                }

                if (count($errors) > 0) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['docker_compose_domains' => $errors],
                    ], 422);
                }

                // Check for domain conflicts
                if ($urls->isNotEmpty()) {
                    $result = checkIfDomainIsAlreadyUsedViaAPI($urls, $teamId);
                    if (isset($result['error'])) {
                        return response()->json([
                            'message' => 'Validation failed.',
                            'errors' => ['docker_compose_domains' => [$result['error']]],
                        ], 422);
                    }

                    if ($result['hasConflicts'] && ! $forceDomainOverride) {
                        return response()->json([
                            'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                            'conflicts' => $result['conflicts'],
                            'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
                        ], 409);
                    }
                }

                $dockerComposeDomains->each(function ($domain) use ($dockerComposeDomainsJson) {
                    $entry = ['domain' => data_get($domain, 'domain')];
                    $redirect = data_get($domain, 'redirect');
                    if (in_array($redirect, ['www', 'non-www', 'both'], true)) {
                        $entry['redirect'] = $redirect;
                    }
                    $dockerComposeDomainsJson->put(data_get($domain, 'name'), $entry);
                });
                $request->offsetUnset('docker_compose_domains');
            }
            if ($dockerComposeDomainsJson->count() > 0) {
                [$dockerComposeDomainsJson, $domainPortOverrides] = $this->normalizeDockerComposeDomainPorts($dockerComposeDomainsJson);
                $application->docker_compose_domains = json_encode($dockerComposeDomainsJson);
                $application->domain_port_overrides = $domainPortOverrides;
            }
            $application->fqdn = $fqdn;
            $application->git_repository = str($gitRepository)->trim()->toString();
            $application->destination_id = $destination->id;
            $application->destination_type = $destination->getMorphClass();
            $application->environment_id = $environment->id;
            $application->source_type = $source->getMorphClass();
            $application->source_id = $source->id;
            $application->repository_project_id = $repository_project_id;

            if ($imageNameValidation = $this->sharedImageNameValidationResponse($application)) {
                return $imageNameValidation;
            }
            $application->save();
            $this->applyApplicationSettings($application, $applicationSettings);
            $application->refresh();
            // Auto-generate domain if requested and no custom domain provided
            if ($autogenerateDomain && blank($fqdn)) {
                $application->fqdn = generateUrl(server: $server, random: $application->uuid);
                $application->save();
            }
            if (isset($isStatic)) {
                $application->settings->is_static = $isStatic;
                $application->settings->save();
            }
            if (isset($isSpa)) {
                $application->settings->is_spa = $isSpa;
                $application->settings->save();
            }
            if (isset($isAutoDeployEnabled)) {
                $application->settings->is_auto_deploy_enabled = $isAutoDeployEnabled;
                $application->settings->save();
            }
            if (isset($isForceHttpsEnabled)) {
                $application->settings->is_force_https_enabled = $isForceHttpsEnabled;
                $application->settings->save();
            }
            if (isset($isPreviewDeploymentsEnabled)) {
                $application->settings->is_preview_deployments_enabled = $isPreviewDeploymentsEnabled;
                $application->settings->save();
            }
            if (isset($connectToDockerNetwork)) {
                $application->settings->connect_to_docker_network = $connectToDockerNetwork;
                $application->settings->save();
            }
            if (isset($useBuildServer)) {
                $application->settings->is_build_server_enabled = $useBuildServer;
                $application->settings->save();
            }
            if (isset($useBuildSecrets)) {
                $application->settings->use_build_secrets = $useBuildSecrets;
                $application->settings->save();
            }
            if (isset($isContainerLabelEscapeEnabled)) {
                $application->settings->is_container_label_escape_enabled = $isContainerLabelEscapeEnabled;
                $application->settings->save();
            }
            if (isset($isPreserveRepositoryEnabled)) {
                $application->settings->is_preserve_repository_enabled = $isPreserveRepositoryEnabled;
                $application->settings->save();
            }
            if ($application->settings->is_container_label_readonly_enabled) {
                $application->custom_labels = str(implode('|coolify|', generateLabelsApplication($application)))->replace('|coolify|', "\n");
                $application->save();
            }
            if ($tags !== []) {
                $this->attachTagsToResource($application, $tags, $teamId);
            }
            app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);
            $application->isConfigurationChanged(true);

            if ($instantDeploy) {
                $deployment_uuid = new_public_id();

                $result = queue_application_deployment(
                    application: $application,
                    deployment_uuid: $deployment_uuid,
                    no_questions_asked: true,
                    is_api: true,
                );
                if ($result['status'] === 'skipped') {
                    return response()->json([
                        'message' => $result['message'],
                    ], 200);
                }
            } else {
                if ($application->build_pack === 'dockercompose') {
                    LoadComposeFile::dispatch($application);
                }
            }

            auditLog('api.application.created', [
                'team_id' => $teamId,
                'application_uuid' => data_get($application, 'uuid'),
                'application_name' => data_get($application, 'name'),
                'application_type' => $type,
                'build_pack' => data_get($application, 'build_pack'),
                'instant_deploy' => (bool) ($instantDeploy ?? false),
            ]);

            return response()->json(serializeApiResponse([
                'uuid' => data_get($application, 'uuid'),
                'domains' => data_get($application, 'fqdn'),
            ]))->setStatusCode(201);
        } elseif ($type === 'private-deploy-key') {

            $validationRules = [
                'git_repository' => ['string', 'required', new ValidGitRepositoryUrl],
                'git_branch' => ['string', 'required', new ValidGitBranch],
                'build_pack' => ['required', Rule::enum(BuildPackTypes::class)],
                'ports_exposes' => ['nullable', ...ValidationPatterns::exposedPortsRules()],
                'private_key_uuid' => 'string|required',
                'watch_paths' => 'string|nullable',
                'docker_compose_domains' => 'array|nullable',
                'docker_compose_domains.*' => 'array:name,domain,redirect',
                'docker_compose_domains.*.name' => 'string|required',
                'docker_compose_domains.*.domain' => ValidationPatterns::applicationDomainRules(),
                'docker_compose_domains.*.redirect' => 'nullable|string|in:www,non-www,both',
            ];

            $validationRules = array_merge(sharedDataApplications(), $validationRules);
            $validationMessages = [
                'docker_compose_domains.*.array' => 'An item in the docker_compose_domains array has invalid fields. Only name, domain, and redirect fields are supported.',
            ];
            $validator = Validator::make($request->all(), $validationRules, $validationMessages);

            if ($validator->fails()) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => $validator->errors(),
                ], 422);
            }
            // For dockercompose applications, domains (fqdn) field should not be used
            // Only docker_compose_domains should be used to set domains for individual services
            if ($request->build_pack === 'dockercompose' && $request->has('domains')) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'domains' => ['The domains field cannot be used for dockercompose applications. Use docker_compose_domains instead to set domains for individual services.'],
                    ],
                ], 422);
            }
            if (! $request->has('name')) {
                $request->offsetSet('name', generate_application_name($request->git_repository, $request->git_branch));
            }
            if ($request->build_pack === 'dockercompose') {
                $request->offsetSet('ports_exposes', '80');
            }

            $return = $this->validateDataApplications($request, $server);
            if ($return instanceof JsonResponse) {
                return $return;
            }
            $privateKey = PrivateKey::whereTeamId($teamId)->where('uuid', $request->private_key_uuid)->first();
            if (! $privateKey) {
                return response()->json(['message' => 'Private Key not found.'], 404);
            }
            $this->authorize('useTeamCredentials', $environment);
            $this->authorize('useAsDeployKey', $privateKey);

            $application = new Application;
            removeUnnecessaryFieldsFromRequest($request);

            $application->fill($request->only($allowedFields));

            $dockerComposeDomainsJson = collect();
            if ($request->has('docker_compose_domains')) {
                $dockerComposeDomains = collect($request->docker_compose_domains);

                // Collect all URLs from all docker_compose_domains items
                $urls = $dockerComposeDomains->flatMap(function ($item) {
                    $domainValue = data_get($item, 'domain');
                    if (blank($domainValue)) {
                        return [];
                    }

                    return str($domainValue)->replaceStart(',', '')->replaceEnd(',', '')->trim()->explode(',')->map(fn ($url) => trim($url))->filter();
                });

                $errors = [];
                $urls = $urls->map(function ($url) use (&$errors) {
                    if (! isValidDomainUrl($url)) {
                        $errors[] = "Invalid URL: {$url}";

                        return $url;
                    }
                    $scheme = parse_url($url, PHP_URL_SCHEME) ?? '';
                    if (! in_array(strtolower($scheme), ['http', 'https'])) {
                        $errors[] = "Invalid URL scheme: {$scheme} for URL: {$url}. Only http and https are supported.";
                    }

                    return $url;
                });

                $duplicates = $urls->duplicates()->unique()->values();
                if ($duplicates->isNotEmpty() && ! $forceDomainOverride) {
                    $errors[] = 'The current request contains conflicting URLs: '.implode(', ', $duplicates->toArray()).' Use force_domain_override=true to proceed.';
                }

                if (count($errors) > 0) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['docker_compose_domains' => $errors],
                    ], 422);
                }

                // Check for domain conflicts
                if ($urls->isNotEmpty()) {
                    $result = checkIfDomainIsAlreadyUsedViaAPI($urls, $teamId);
                    if (isset($result['error'])) {
                        return response()->json([
                            'message' => 'Validation failed.',
                            'errors' => ['docker_compose_domains' => [$result['error']]],
                        ], 422);
                    }

                    if ($result['hasConflicts'] && ! $forceDomainOverride) {
                        return response()->json([
                            'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                            'conflicts' => $result['conflicts'],
                            'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
                        ], 409);
                    }
                }

                $dockerComposeDomains->each(function ($domain) use ($dockerComposeDomainsJson) {
                    $entry = ['domain' => data_get($domain, 'domain')];
                    $redirect = data_get($domain, 'redirect');
                    if (in_array($redirect, ['www', 'non-www', 'both'], true)) {
                        $entry['redirect'] = $redirect;
                    }
                    $dockerComposeDomainsJson->put(data_get($domain, 'name'), $entry);
                });
                $request->offsetUnset('docker_compose_domains');
            }
            if ($dockerComposeDomainsJson->count() > 0) {
                [$dockerComposeDomainsJson, $domainPortOverrides] = $this->normalizeDockerComposeDomainPorts($dockerComposeDomainsJson);
                $application->docker_compose_domains = json_encode($dockerComposeDomainsJson);
                $application->domain_port_overrides = $domainPortOverrides;
            }
            $application->fqdn = $fqdn;
            $application->private_key_id = $privateKey->id;
            $application->destination_id = $destination->id;
            $application->destination_type = $destination->getMorphClass();
            $application->environment_id = $environment->id;
            if ($imageNameValidation = $this->sharedImageNameValidationResponse($application)) {
                return $imageNameValidation;
            }
            $application->save();
            $this->applyApplicationSettings($application, $applicationSettings);
            $application->refresh();
            // Auto-generate domain if requested and no custom domain provided
            if ($autogenerateDomain && blank($fqdn)) {
                $application->fqdn = generateUrl(server: $server, random: $application->uuid);
                $application->save();
            }
            if (isset($isStatic)) {
                $application->settings->is_static = $isStatic;
                $application->settings->save();
            }
            if (isset($isSpa)) {
                $application->settings->is_spa = $isSpa;
                $application->settings->save();
            }
            if (isset($isAutoDeployEnabled)) {
                $application->settings->is_auto_deploy_enabled = $isAutoDeployEnabled;
                $application->settings->save();
            }
            if (isset($isForceHttpsEnabled)) {
                $application->settings->is_force_https_enabled = $isForceHttpsEnabled;
                $application->settings->save();
            }
            if (isset($isPreviewDeploymentsEnabled)) {
                $application->settings->is_preview_deployments_enabled = $isPreviewDeploymentsEnabled;
                $application->settings->save();
            }
            if (isset($connectToDockerNetwork)) {
                $application->settings->connect_to_docker_network = $connectToDockerNetwork;
                $application->settings->save();
            }
            if (isset($useBuildServer)) {
                $application->settings->is_build_server_enabled = $useBuildServer;
                $application->settings->save();
            }
            if (isset($useBuildSecrets)) {
                $application->settings->use_build_secrets = $useBuildSecrets;
                $application->settings->save();
            }
            if (isset($isContainerLabelEscapeEnabled)) {
                $application->settings->is_container_label_escape_enabled = $isContainerLabelEscapeEnabled;
                $application->settings->save();
            }
            if (isset($isPreserveRepositoryEnabled)) {
                $application->settings->is_preserve_repository_enabled = $isPreserveRepositoryEnabled;
                $application->settings->save();
            }
            if ($application->settings->is_container_label_readonly_enabled) {
                $application->custom_labels = str(implode('|coolify|', generateLabelsApplication($application)))->replace('|coolify|', "\n");
                $application->save();
            }
            if ($tags !== []) {
                $this->attachTagsToResource($application, $tags, $teamId);
            }
            app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);
            $application->isConfigurationChanged(true);

            if ($instantDeploy) {
                $deployment_uuid = new_public_id();

                $result = queue_application_deployment(
                    application: $application,
                    deployment_uuid: $deployment_uuid,
                    no_questions_asked: true,
                    is_api: true,
                );
                if ($result['status'] === 'skipped') {
                    return response()->json([
                        'message' => $result['message'],
                    ], 200);
                }
            } else {
                if ($application->build_pack === 'dockercompose') {
                    LoadComposeFile::dispatch($application);
                }
            }

            auditLog('api.application.created', [
                'team_id' => $teamId,
                'application_uuid' => data_get($application, 'uuid'),
                'application_name' => data_get($application, 'name'),
                'application_type' => $type,
                'build_pack' => data_get($application, 'build_pack'),
                'instant_deploy' => (bool) ($instantDeploy ?? false),
            ]);

            return response()->json(serializeApiResponse([
                'uuid' => data_get($application, 'uuid'),
                'domains' => data_get($application, 'fqdn'),
            ]))->setStatusCode(201);
        } elseif ($type === 'dockerfile') {
            $validationRules = [
                'dockerfile' => 'string|required',
            ];
            $validationRules = array_merge(sharedDataApplications(), $validationRules);
            $validator = customApiValidator($request->all(), $validationRules);

            if ($validator->fails()) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => $validator->errors(),
                ], 422);
            }
            if (! $request->has('name')) {
                $request->offsetSet('name', 'dockerfile-'.new_public_id());
            }

            $return = $this->validateDataApplications($request, $server);
            if ($return instanceof JsonResponse) {
                return $return;
            }
            if (! isBase64Encoded($request->dockerfile)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'dockerfile' => ['The dockerfile should be base64 encoded.'],
                    ],
                ], 422);
            }
            $dockerFile = base64_decode($request->dockerfile);
            if (mb_detect_encoding($dockerFile, 'UTF-8', true) === false) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'dockerfile' => ['The dockerfile should be base64 encoded.'],
                    ],
                ], 422);
            }
            removeUnnecessaryFieldsFromRequest($request);

            $application = new Application;
            $application->fill($request->only($allowedFields));
            $application->fqdn = $fqdn;
            $application->ports_exposes = $request->filled('ports_exposes')
                ? $request->ports_exposes
                : (string) (get_port_from_dockerfile($dockerFile) ?? 80);
            $application->build_pack = 'dockerfile';
            $application->dockerfile = $dockerFile;
            $application->destination_id = $destination->id;
            $application->destination_type = $destination->getMorphClass();
            $application->environment_id = $environment->id;

            $application->git_repository = 'coollabsio/coolify';
            $application->git_branch = 'main';
            if ($imageNameValidation = $this->sharedImageNameValidationResponse($application)) {
                return $imageNameValidation;
            }
            $application->save();
            $this->applyApplicationSettings($application, $applicationSettings);
            $application->refresh();
            // Auto-generate domain if requested and no custom domain provided
            if ($autogenerateDomain && blank($fqdn)) {
                $application->fqdn = generateUrl(server: $server, random: $application->uuid);
                $application->save();
            }
            if (isset($isAutoDeployEnabled)) {
                $application->settings->is_auto_deploy_enabled = $isAutoDeployEnabled;
                $application->settings->save();
            }
            if (isset($isForceHttpsEnabled)) {
                $application->settings->is_force_https_enabled = $isForceHttpsEnabled;
                $application->settings->save();
            }
            if (isset($isPreviewDeploymentsEnabled)) {
                $application->settings->is_preview_deployments_enabled = $isPreviewDeploymentsEnabled;
                $application->settings->save();
            }
            if (isset($connectToDockerNetwork)) {
                $application->settings->connect_to_docker_network = $connectToDockerNetwork;
                $application->settings->save();
            }
            if (isset($useBuildServer)) {
                $application->settings->is_build_server_enabled = $useBuildServer;
                $application->settings->save();
            }
            if (isset($useBuildSecrets)) {
                $application->settings->use_build_secrets = $useBuildSecrets;
                $application->settings->save();
            }
            if (isset($isContainerLabelEscapeEnabled)) {
                $application->settings->is_container_label_escape_enabled = $isContainerLabelEscapeEnabled;
                $application->settings->save();
            }
            if ($application->settings->is_container_label_readonly_enabled) {
                $application->custom_labels = str(implode('|coolify|', generateLabelsApplication($application)))->replace('|coolify|', "\n");
                $application->save();
            }
            if ($tags !== []) {
                $this->attachTagsToResource($application, $tags, $teamId);
            }
            app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);
            $application->isConfigurationChanged(true);

            if ($instantDeploy) {
                $deployment_uuid = new_public_id();

                $result = queue_application_deployment(
                    application: $application,
                    deployment_uuid: $deployment_uuid,
                    no_questions_asked: true,
                    is_api: true,
                );
                if ($result['status'] === 'skipped') {
                    return response()->json([
                        'message' => $result['message'],
                    ], 200);
                }
            }

            auditLog('api.application.created', [
                'team_id' => $teamId,
                'application_uuid' => data_get($application, 'uuid'),
                'application_name' => data_get($application, 'name'),
                'application_type' => $type,
                'build_pack' => data_get($application, 'build_pack'),
                'instant_deploy' => (bool) ($instantDeploy ?? false),
            ]);

            return response()->json(serializeApiResponse([
                'uuid' => data_get($application, 'uuid'),
                'domains' => data_get($application, 'fqdn'),
            ]))->setStatusCode(201);
        } elseif ($type === 'dockerimage') {
            $validationRules = [
                'docker_registry_image_name' => ['required', 'string', 'max:255', new DockerImageFormat(allowVariableTag: true)],
                'docker_registry_image_tag' => ValidationPatterns::dockerImageTagRules(),
                'ports_exposes' => ['nullable', ...ValidationPatterns::exposedPortsRules()],
            ];
            $validationRules = array_merge(sharedDataApplications(), $validationRules);
            $validator = customApiValidator($request->all(), $validationRules);

            if ($validator->fails()) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => $validator->errors(),
                ], 422);
            }
            if (! $request->has('name')) {
                $request->offsetSet('name', 'docker-image-'.new_public_id());
            }
            $return = $this->validateDataApplications($request, $server);
            if ($return instanceof JsonResponse) {
                return $return;
            }
            $image = $request->docker_registry_image_name;
            if ($request->filled('docker_registry_image_tag')) {
                $tag = $request->docker_registry_image_tag;
                $invalidDigest = str_ends_with($image, '@sha256') && ! preg_match('/\A[a-f0-9]{64}\z/i', $tag);
                if ($invalidDigest || ! ValidationPatterns::isValidDockerImageName($image)) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['docker_registry_image_tag' => [$invalidDigest
                            ? 'The tag must contain exactly 64 hexadecimal characters when the image name ends in @sha256.'
                            : 'Omit docker_registry_image_tag when docker_registry_image_name already contains a tag or digest.']],
                    ], 422);
                }
                $image .= ':'.$tag;
            }

            $parser = (new DockerImageParser)->parse($image);

            // Get normalized image name and tag
            $normalizedImageName = $parser->getFullImageNameWithoutTag();

            // Append @sha256 to image name if using digest
            if ($parser->isImageHash() && ! str_ends_with($normalizedImageName, '@sha256')) {
                $normalizedImageName .= '@sha256';
            }

            // Set processed values back to request
            $request->offsetSet('docker_registry_image_name', $normalizedImageName);
            $request->offsetSet('docker_registry_image_tag', $parser->getTag());

            $application = new Application;
            removeUnnecessaryFieldsFromRequest($request);

            $application->fill($request->only($allowedFields));
            $application->fqdn = $fqdn;
            $application->build_pack = 'dockerimage';
            $application->destination_id = $destination->id;
            $application->destination_type = $destination->getMorphClass();
            $application->environment_id = $environment->id;

            $application->git_repository = 'coollabsio/coolify';
            $application->git_branch = 'main';
            $application->save();
            $this->applyApplicationSettings($application, $applicationSettings);
            $application->refresh();
            // Auto-generate domain if requested and no custom domain provided
            if ($autogenerateDomain && blank($fqdn)) {
                $application->fqdn = generateUrl(server: $server, random: $application->uuid);
                $application->save();
            }
            if (isset($isAutoDeployEnabled)) {
                $application->settings->is_auto_deploy_enabled = $isAutoDeployEnabled;
                $application->settings->save();
            }
            if (isset($isForceHttpsEnabled)) {
                $application->settings->is_force_https_enabled = $isForceHttpsEnabled;
                $application->settings->save();
            }
            if (isset($isPreviewDeploymentsEnabled)) {
                $application->settings->is_preview_deployments_enabled = $isPreviewDeploymentsEnabled;
                $application->settings->save();
            }
            if (isset($connectToDockerNetwork)) {
                $application->settings->connect_to_docker_network = $connectToDockerNetwork;
                $application->settings->save();
            }
            if (isset($useBuildServer)) {
                $application->settings->is_build_server_enabled = $useBuildServer;
                $application->settings->save();
            }
            if (isset($useBuildSecrets)) {
                $application->settings->use_build_secrets = $useBuildSecrets;
                $application->settings->save();
            }
            if (isset($isContainerLabelEscapeEnabled)) {
                $application->settings->is_container_label_escape_enabled = $isContainerLabelEscapeEnabled;
                $application->settings->save();
            }
            if ($application->settings->is_container_label_readonly_enabled) {
                $application->custom_labels = str(implode('|coolify|', generateLabelsApplication($application)))->replace('|coolify|', "\n");
                $application->save();
            }
            if ($tags !== []) {
                $this->attachTagsToResource($application, $tags, $teamId);
            }
            app(ResourceDnsRecords::class)->queueAutomaticRecords($application, []);
            $application->isConfigurationChanged(true);

            if ($instantDeploy) {
                $deployment_uuid = new_public_id();

                $result = queue_application_deployment(
                    application: $application,
                    deployment_uuid: $deployment_uuid,
                    no_questions_asked: true,
                    is_api: true,
                );
                if ($result['status'] === 'skipped') {
                    return response()->json([
                        'message' => $result['message'],
                    ], 200);
                }
            }

            auditLog('api.application.created', [
                'team_id' => $teamId,
                'application_uuid' => data_get($application, 'uuid'),
                'application_name' => data_get($application, 'name'),
                'application_type' => $type,
                'build_pack' => data_get($application, 'build_pack'),
                'instant_deploy' => (bool) ($instantDeploy ?? false),
            ]);

            return response()->json(serializeApiResponse([
                'uuid' => data_get($application, 'uuid'),
                'domains' => data_get($application, 'fqdn'),
            ]))->setStatusCode(201);

        }

        return response()->json(['message' => 'Invalid type.'], 400);
    }

    #[OA\Post(
        summary: 'Execute Command',
        description: 'Execute a non-interactive shell command inside a running application container.',
        path: '/applications/{uuid}/exec',
        operationId: 'execute-command-on-application-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'Application UUID', schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\MediaType(
                mediaType: 'application/json',
                schema: new OA\Schema(
                    required: ['command'],
                    properties: [
                        'command' => ['type' => 'string', 'description' => 'Shell command to execute in the application container.'],
                        'timeout' => ['type' => 'integer', 'description' => 'Command timeout in seconds. Maximum 10 seconds. Defaults to 10 seconds.'],
                        'container' => ['type' => 'string', 'description' => 'Optional container name when the application has multiple running containers.'],
                        'server_uuid' => ['type' => 'string', 'description' => 'Optional server UUID when the application runs on multiple servers.'],
                        'pull_request_id' => ['type' => 'integer', 'description' => 'Optional preview pull request identifier.'],
                    ],
                    type: 'object',
                ),
            ),
        ),
        responses: [
            new OA\Response(
                response: 200,
                description: 'Command finished.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'exit_code' => ['type' => 'integer'],
                                'stdout' => ['type' => 'string'],
                                'stderr' => ['type' => 'string'],
                            ],
                        ),
                    ),
                ],
            ),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'Terminal access is disabled on the target server, or the terminal API is disabled on the instance or for the team.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
            new OA\Response(response: 429, ref: '#/components/responses/TerminalRateLimited'),
        ]
    )]
    public function execute_command(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $allowedFields = ['command', 'timeout', 'container', 'server_uuid', 'pull_request_id'];
        $validator = customApiValidator($request->all(), [
            'command' => 'required|string|max:20000|not_regex:/\x00/',
            'timeout' => 'integer|nullable|min:1|max:10',
            'container' => 'string|nullable|max:255',
            'server_uuid' => 'string|nullable|max:255',
            'pull_request_id' => 'integer|nullable|min:0',
        ]);

        $extraFields = array_diff(array_keys($request->all()), $allowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            foreach ($extraFields as $field) {
                $errors->add($field, 'This field is not allowed.');
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $target = $this->resolveApplicationTerminalTarget($application, $request, $teamId);
        if ($target instanceof JsonResponse) {
            return $target;
        }

        // The discovery already counted this request toward the rate limit of the server.
        $server = $target['server'];
        $timeout = $request->integer('timeout') ?: self::TERMINAL_COMMAND_TIMEOUT;
        $dockerCommand = $this->applicationDockerExecCommand($server, $target['container'], $request->command, $timeout);
        try {
            $process = $this->runConcurrentTerminalProcess($server, $teamId, $dockerCommand, $timeout);
        } catch (ProcessTimedOutException) {
            auditLog('api.application.command.executed', [
                'team_id' => $teamId,
                'application_uuid' => $application->uuid,
                'application_name' => $application->name,
                'server_uuid' => $server->uuid,
                'container' => $target['container'],
                'exit_code' => 124,
            ]);

            return $this->terminalTimedOutResponse($timeout);
        }

        if ($process instanceof JsonResponse) {
            return $process;
        }

        auditLog('api.application.command.executed', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
            'server_uuid' => $server->uuid,
            'container' => $target['container'],
            'exit_code' => $process->exitCode(),
        ]);

        return response()->json([
            'exit_code' => $process->exitCode(),
            'stdout' => $this->formatTerminalCommandOutput($process->output()),
            'stderr' => $this->formatTerminalCommandOutput($process->errorOutput()),
        ]);
    }

    #[OA\Get(
        summary: 'Get',
        description: 'Get application by UUID.',
        path: '/applications/{uuid}',
        operationId: 'get-application-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Get application by UUID.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            ref: '#/components/schemas/Application'
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function application_by_uuid(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->with('settings')->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('view', $application);

        return response()->json($this->removeSensitiveData($application));
    }

    #[OA\Get(
        summary: 'Get application logs.',
        description: 'Get application logs by UUID. Requires the `read:sensitive` or `root` token ability.',
        path: '/applications/{uuid}/logs',
        operationId: 'get-application-logs-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
            new OA\Parameter(
                name: 'since',
                in: 'query',
                description: 'Only return logs after this time: an RFC 3339 timestamp such as `2026-12-17T19:15:00Z`, a Unix timestamp, or a duration before now such as `2h`.',
                required: false,
                schema: new OA\Schema(type: 'string'),
            ),
            new OA\Parameter(
                name: 'until',
                in: 'query',
                description: 'Only return logs before this time, in the same formats as `since`. `lines` then counts back from this time.',
                required: false,
                schema: new OA\Schema(type: 'string'),
            ),
            new OA\Parameter(
                name: 'lines',
                in: 'query',
                description: 'Number of lines to show from the end of the logs. Use `all` to return all logs. `-1` remains available as a compatibility alias.',
                required: false,
                schema: new OA\Schema(oneOf: [
                    new OA\Schema(type: 'integer', format: 'int32', default: 100, minimum: -1, maximum: 10000),
                    new OA\Schema(type: 'string', enum: ['all']),
                ])
            ),
            new OA\Parameter(
                name: 'show_timestamps',
                in: 'query',
                description: 'Show timestamps in the logs.',
                required: false,
                schema: new OA\Schema(type: 'boolean', default: false),
            ),
            new OA\Parameter(
                name: 'service_name',
                in: 'query',
                description: 'Return logs only from the container of the Docker Compose service with this name. Returns 404 when no container matches. Stopped containers are included.',
                required: false,
                schema: new OA\Schema(type: 'string'),
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Get application logs by UUID.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'logs' => ['type' => 'string'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    #[OA\Get(
        summary: 'Get preview application logs.',
        description: 'Get runtime container logs for a preview deployment by application UUID and pull request ID. Requires the `read:sensitive` or `root` token ability.',
        path: '/applications/{uuid}/previews/{pull_request_id}/logs',
        operationId: 'get-preview-application-logs-by-pull-request-id',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(type: 'string'),
            ),
            new OA\Parameter(
                name: 'pull_request_id',
                in: 'path',
                description: 'Pull request ID of the preview deployment.',
                required: true,
                schema: new OA\Schema(type: 'integer', minimum: 1),
            ),
            new OA\Parameter(
                name: 'since',
                in: 'query',
                description: 'Only return logs after this time: an RFC 3339 timestamp such as `2026-12-17T19:15:00Z`, a Unix timestamp, or a duration before now such as `2h`.',
                required: false,
                schema: new OA\Schema(type: 'string'),
            ),
            new OA\Parameter(
                name: 'until',
                in: 'query',
                description: 'Only return logs before this time, in the same formats as `since`. `lines` then counts back from this time.',
                required: false,
                schema: new OA\Schema(type: 'string'),
            ),
            new OA\Parameter(
                name: 'lines',
                in: 'query',
                description: 'Number of lines to show from the end of the logs. Use `all` to return all logs. `-1` remains available as a compatibility alias.',
                required: false,
                schema: new OA\Schema(oneOf: [
                    new OA\Schema(type: 'integer', format: 'int32', default: 100, minimum: -1, maximum: 10000),
                    new OA\Schema(type: 'string', enum: ['all']),
                ])
            ),
            new OA\Parameter(
                name: 'show_timestamps',
                in: 'query',
                description: 'Show timestamps in the logs.',
                required: false,
                schema: new OA\Schema(type: 'boolean', default: false),
            ),
            new OA\Parameter(
                name: 'service_name',
                in: 'query',
                description: 'Return logs only from the container of the Docker Compose service with this name. Returns 404 when no container matches. Stopped containers are included.',
                required: false,
                schema: new OA\Schema(type: 'string'),
            ),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Preview runtime logs.', content: new OA\JsonContent(
                type: 'object',
                properties: [new OA\Property(property: 'logs', type: 'string')],
            )),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    public function logs_by_uuid(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('view', $application);

        $pullRequestId = null;
        $pullRequestIdRaw = $request->route('pull_request_id');
        if ($pullRequestIdRaw !== null) {
            if (! ctype_digit((string) $pullRequestIdRaw) || (int) $pullRequestIdRaw <= 0 || (int) $pullRequestIdRaw > 2147483647) {
                return response()->json(['message' => 'Invalid pull_request_id.'], 422);
            }
            $pullRequestId = (int) $pullRequestIdRaw;

            $previewExists = ApplicationPreview::where('application_id', $application->id)
                ->where('pull_request_id', $pullRequestId)
                ->exists();
            if (! $previewExists) {
                return response()->json(['message' => 'Preview not found.'], 404);
            }
        }

        $containers = getCurrentApplicationContainerStatus($application->destination->server, $application, $pullRequestId);

        if ($containers->count() == 0) {
            return response()->json([
                'message' => 'Application is not running.',
            ], 400);
        }

        $serviceName = $request->query('service_name');
        if (filled($serviceName)) {
            $matchingContainer = $containers->first(function ($container) use ($serviceName) {
                $labels = data_get($container, 'Labels');

                return filled($labels) && format_docker_labels_to_json($labels)->get('com.docker.compose.service') === $serviceName;
            });

            if (! $matchingContainer) {
                return response()->json([
                    'message' => "No container found for service_name '{$serviceName}'.",
                ], 404);
            }

            $container = $matchingContainer;
        } else {
            $container = $containers->firstWhere('State', 'running') ?? $containers->first();
        }

        $timeRange = logTimeRangeFromRequest($request);
        if ($timeRange instanceof JsonResponse) {
            return $timeRange;
        }
        [$since, $until] = $timeRange;
        $lines = normalizeLogLines($request->query('lines'));
        $showTimestamps = parseLogTimestampFlag($request->query('show_timestamps'));
        $logs = sanitizeLogsForExport(
            getContainerLogs($application->destination->server, $container['ID'], $lines, $showTimestamps, $since, $until),
            EnvironmentVariable::logRedactionSecretsFor($application, includePreview: $pullRequestId !== null),
        );

        return response()->json([
            'logs' => $logs,
        ]);
    }

    #[OA\Patch(
        summary: 'Update Preview Domains',
        description: 'Replace domains for a preview deployment. Use domains for regular applications or docker_compose_domains for Docker Compose applications. Ports are stored as internal overrides while public domains remain portless.',
        path: '/applications/{uuid}/previews/{pull_request_id}',
        operationId: 'update-preview-domains-by-pull-request-id',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'pull_request_id', in: 'path', required: true, schema: new OA\Schema(type: 'integer')),
        ],
        requestBody: new OA\RequestBody(required: true, content: new OA\JsonContent(
            properties: [
                new OA\Property(property: 'domains', type: 'string', nullable: true, example: 'https://pr.example.com:3000'),
                new OA\Property(
                    property: 'docker_compose_domains',
                    type: 'array',
                    nullable: true,
                    items: new OA\Items(properties: [
                        new OA\Property(property: 'name', type: 'string'),
                        new OA\Property(property: 'domain', type: 'string', nullable: true),
                        new OA\Property(property: 'redirect', type: 'string', nullable: true, enum: ['www', 'non-www', 'both']),
                    ], type: 'object'),
                ),
                new OA\Property(property: 'force_domain_override', type: 'boolean', default: false),
            ],
        )),
        responses: [
            new OA\Response(response: 200, description: 'Preview domains updated.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, ref: '#/components/responses/403'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 409, description: 'Domain conflict.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ],
    )]
    public function update_preview_by_pull_request_id(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('update', $application);

        $pullRequestIdRaw = $request->route('pull_request_id');
        if (! ctype_digit((string) $pullRequestIdRaw) || (int) $pullRequestIdRaw <= 0 || (int) $pullRequestIdRaw > 2147483647) {
            return response()->json(['message' => 'Invalid pull_request_id.'], 422);
        }

        $preview = ApplicationPreview::where('application_id', $application->id)
            ->where('pull_request_id', (int) $pullRequestIdRaw)
            ->first();
        if (! $preview) {
            return response()->json(['message' => 'Preview not found.'], 404);
        }

        $isCompose = $application->build_pack === BuildPackTypes::DOCKERCOMPOSE->value;
        $validationRules = ['force_domain_override' => 'boolean'];
        if ($isCompose) {
            $validationRules = array_merge($validationRules, [
                'domains' => 'missing',
                'docker_compose_domains' => 'present|array',
                'docker_compose_domains.*' => 'array:name,domain,redirect',
                'docker_compose_domains.*.name' => 'required|string|distinct',
                'docker_compose_domains.*.domain' => ValidationPatterns::applicationDomainRules(),
                'docker_compose_domains.*.redirect' => 'nullable|string|in:www,non-www,both',
            ]);
        } else {
            $validationRules['domains'] = ['present', ...ValidationPatterns::applicationDomainRules()];
            $validationRules['docker_compose_domains'] = 'missing';
        }

        $validator = Validator::make($request->all(), $validationRules);
        if ($validator->fails()) {
            return response()->json(['message' => 'Validation failed.', 'errors' => $validator->errors()], 422);
        }

        $dockerComposeDomains = null;
        $dockerComposeDomainsResponse = null;
        if ($isCompose) {
            try {
                $compose = parseDockerComposeYaml($application->docker_compose_raw ?? '');
            } catch (\Throwable) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['docker_compose_domains' => ['The Docker Compose configuration could not be parsed.']],
                ], 422);
            }

            $services = data_get($compose, 'services');
            if (! is_array($services) || $services === []) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['docker_compose_domains' => ['The Docker Compose configuration must define at least one service.']],
                ], 422);
            }

            $composeServices = collect($services)
                ->reject(fn (mixed $service): bool => isDatabaseImage(data_get($service, 'image')))
                ->keys()
                ->map(fn (mixed $name): string => (string) $name)
                ->values();
            $requestedServices = collect($request->input('docker_compose_domains'))->pluck('name');
            if ($requestedServices->diff($composeServices)->isNotEmpty()) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['docker_compose_domains' => ['One or more Docker Compose services are invalid.']],
                ], 422);
            }

            $existingComposeDomains = json_decode($preview->docker_compose_domains ?? '[]', true) ?: [];
            $dockerComposeDomains = $composeServices
                ->mapWithKeys(function (string $service) use ($existingComposeDomains): array {
                    $entry = ['domain' => ''];
                    $redirect = $existingComposeDomains[$service]['redirect'] ?? null;
                    if (in_array($redirect, ['www', 'non-www', 'both'], true)) {
                        $entry['redirect'] = $redirect;
                    }

                    return [$service => $entry];
                })
                ->all();
            foreach ($request->input('docker_compose_domains') as $item) {
                $entry = ['domain' => ValidationPatterns::normalizeApplicationDomains(data_get($item, 'domain')) ?? ''];
                $redirect = array_key_exists('redirect', $item)
                    ? data_get($item, 'redirect')
                    : ($existingComposeDomains[data_get($item, 'name')]['redirect'] ?? null);
                if (in_array($redirect, ['www', 'non-www', 'both'], true)) {
                    $entry['redirect'] = $redirect;
                }
                $dockerComposeDomains[data_get($item, 'name')] = $entry;
            }
            $domains = collect($dockerComposeDomains)
                ->pluck('domain')
                ->filter()
                ->implode(',') ?: null;
        } else {
            $domains = ValidationPatterns::normalizeApplicationDomains($request->input('domains'));
        }

        $submittedUrls = collect(ValidationPatterns::applicationDomainList($domains))
            ->map(fn (string $domain): string => DomainPortOverrides::withoutPort($domain));
        if ($submittedUrls->duplicates()->isNotEmpty()) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => [
                    $isCompose ? 'docker_compose_domains' : 'domains' => ['The same domain cannot be configured more than once.'],
                ],
            ], 422);
        }

        $normalized = DomainPortOverrides::normalize($domains, null);
        $portlessDomains = $normalized['fqdn'];
        if ($isCompose) {
            foreach ($dockerComposeDomains as $service => $entry) {
                $dockerComposeDomains[$service]['domain'] = collect(ValidationPatterns::applicationDomainList($entry['domain']))
                    ->map(fn (string $domain): string => DomainPortOverrides::withoutPort($domain))
                    ->implode(',');
            }
            $dockerComposeDomainsResponse = collect($dockerComposeDomains)
                ->map(fn (array $entry, string $name): array => ['name' => $name, ...$entry])
                ->values()
                ->all();
        }
        $urls = collect(ValidationPatterns::applicationDomainList($portlessDomains));
        $conflicts = checkIfDomainIsAlreadyUsedViaAPI($urls, $teamId);
        if (isset($conflicts['error'])) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => [$isCompose ? 'docker_compose_domains' : 'domains' => [$conflicts['error']]],
            ], 422);
        }
        if ($conflicts['hasConflicts'] && ! $request->boolean('force_domain_override')) {
            return response()->json([
                'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                'conflicts' => $conflicts['conflicts'],
                'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
            ], 409);
        }

        $hostCandidates = $urls
            ->map(fn (string $url): string => (string) parse_url($url, PHP_URL_HOST))
            ->filter();
        $conflictingPreview = null;
        if ($hostCandidates->isNotEmpty()) {
            $conflictingPreview = ApplicationPreview::query()
                ->whereIn('application_id', Application::ownedByCurrentTeamAPI($teamId)
                    ->withoutGlobalScope('withRelations')
                    ->reorder()
                    ->select('applications.id'))
                ->whereKeyNot($preview->id)
                ->whereNotNull('fqdn')
                ->where(function ($query) use ($hostCandidates): void {
                    foreach ($hostCandidates as $host) {
                        $query->orWhere('fqdn', 'like', '%'.$host.'%');
                    }
                })
                ->get(['uuid', 'pull_request_id', 'fqdn'])
                ->first(fn (ApplicationPreview $otherPreview): bool => collect(ValidationPatterns::applicationDomainList($otherPreview->fqdn))
                    ->map(fn (string $domain): string => DomainPortOverrides::withoutPort($domain))
                    ->intersect($urls)
                    ->isNotEmpty());
        }

        if ($conflictingPreview && ! $request->boolean('force_domain_override')) {
            return response()->json([
                'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                'conflicts' => [[
                    'domain' => collect(ValidationPatterns::applicationDomainList($conflictingPreview->fqdn))
                        ->map(fn (string $domain): string => DomainPortOverrides::withoutPort($domain))
                        ->intersect($urls)
                        ->first(),
                    'resource_name' => 'Preview deployment #'.$conflictingPreview->pull_request_id,
                    'resource_uuid' => $conflictingPreview->uuid,
                    'resource_type' => 'application',
                    'message' => 'Domain is already in use by another preview deployment.',
                ]],
                'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
            ], 409);
        }

        $dnsCleanup = app(ManagedDnsRecordCleanup::class);
        $previousDnsHostnames = $dnsCleanup->hostnamesOf($preview->fresh() ?? $preview);
        $preview->domain_port_overrides = $normalized['overrides'];
        $preview->fqdn = $portlessDomains;
        if ($isCompose) {
            $preview->docker_compose_domains = json_encode($dockerComposeDomains);
        }
        $preview->save();
        $dnsCleanup->queueReleaseOfRemovedHostnames($preview, $previousDnsHostnames, (int) $teamId);

        auditLog('api.application.preview_updated', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'pull_request_id' => $preview->pull_request_id,
            'changed_fields' => [$isCompose ? 'docker_compose_domains' : 'domains'],
        ]);

        return response()->json([
            'uuid' => $preview->uuid,
            'pull_request_id' => $preview->pull_request_id,
            'domains' => $preview->fqdn,
            'docker_compose_domains' => $dockerComposeDomainsResponse,
            'domain_port_overrides' => $preview->domain_port_overrides,
        ]);
    }

    #[OA\Delete(
        summary: 'Delete',
        description: 'Delete application by UUID. Needs a token with the write and deploy permissions.',
        path: '/applications/{uuid}',
        operationId: 'delete-application-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
            new OA\Parameter(name: 'delete_configurations', in: 'query', required: false, description: 'Delete configurations.', schema: new OA\Schema(type: 'boolean', default: true)),
            new OA\Parameter(name: 'delete_volumes', in: 'query', required: false, description: 'Delete volumes.', schema: new OA\Schema(type: 'boolean', default: true)),
            new OA\Parameter(name: 'docker_cleanup', in: 'query', required: false, description: 'Run docker cleanup when the server disk usage is at or above its cleanup threshold. Skipped when a cleanup ran on the server in the last hour.', schema: new OA\Schema(type: 'boolean', default: true)),
            new OA\Parameter(name: 'delete_connected_networks', in: 'query', required: false, description: 'Delete connected networks.', schema: new OA\Schema(type: 'boolean', default: true)),
            new OA\Parameter(name: 'delete_backups', in: 'query', required: false, description: 'Delete the storage backups, on the server and on S3.', schema: new OA\Schema(type: 'boolean', default: false)),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Application deleted.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Application deleted.'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
            new OA\Response(response: 403, description: 'The token needs the write and deploy permissions.'),
        ]
    )]
    public function delete_by_uuid(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        if (! $request->route('uuid')) {
            return response()->json(['message' => 'UUID is required.'], 404);
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();

        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('delete', $application);

        $application->delete();

        DeleteResourceJob::dispatch(
            resource: $application,
            deleteVolumes: $request->boolean('delete_volumes', true),
            deleteConnectedNetworks: $request->boolean('delete_connected_networks', true),
            deleteConfigurations: $request->boolean('delete_configurations', true),
            dockerCleanup: $request->boolean('docker_cleanup', true),
            deleteBackups: $request->boolean('delete_backups', false),
        );

        auditLog('api.application.deleted', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
        ]);

        return response()->json([
            'message' => 'Application deletion request queued.',
        ]);
    }

    #[OA\Patch(
        summary: 'Update',
        description: 'Update application by UUID. A new `docker_compose_location` or `base_directory` of a Git-based Docker Compose application loads the file on the server, so it needs a token with the `deploy` permission. When the file cannot be loaded, nothing is saved.',
        path: '/applications/{uuid}',
        operationId: 'update-application-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        requestBody: new OA\RequestBody(
            description: 'Application updated.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'github_app_uuid' => ['type' => 'string', 'description' => 'The Github App UUID.'],
                            'gitea_app_uuid' => ['type' => 'string', 'description' => 'The Gitea App UUID. The source must be connected. Do not send it together with github_app_uuid.'],
                            'git_repository' => ['type' => 'string', 'description' => 'The git repository URL.'],
                            'git_branch' => ['type' => 'string', 'description' => 'The git branch.'],
                            'git_https_username' => ['type' => 'string', 'nullable' => true, 'description' => 'Username for HTTPS access to a private repository on a custom Git host. Send null to remove it.'],
                            'git_https_password' => ['type' => 'string', 'nullable' => true, 'description' => 'Password or access token for HTTPS access to a private repository on a custom Git host. It is stored encrypted and never returned. Send null or an empty string to remove the credentials.'],
                            'ports_exposes' => ['type' => 'string', 'description' => 'The ports to expose.'],
                            'build_pack' => ['type' => 'string', 'enum' => ['nixpacks', 'railpack', 'static', 'dockerfile', 'dockercompose'], 'description' => 'The build pack type.'],
                            'name' => ['type' => 'string', 'description' => 'The application name.'],
                            'description' => ['type' => 'string', 'description' => 'The application description.'],
                            'domains' => ['type' => 'string', 'description' => 'The application URLs in a comma-separated list.'],
                            'noindex_domains' => ['type' => 'array', 'items' => ['type' => 'string'], 'description' => 'The subset of the application domains served with an X-Robots-Tag: noindex, nofollow response header, keeping them out of search engines. Entries that are not among the application domains are ignored.'],
                            'git_commit_sha' => ['type' => 'string', 'description' => 'The git commit SHA.'],
                            'docker_registry_image_name' => ['type' => 'string', 'description' => 'The docker registry image name.'],
                            'docker_registry_image_tag' => ['type' => 'string', 'description' => 'The docker registry image tag.'],
                            'is_static' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is static.'],
                            'is_spa' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application is a single-page application (SPA). Only relevant when is_static is true.'],
                            'is_auto_deploy_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if auto-deploy is enabled on git push. Defaults to true.'],
                            'is_force_https_enabled' => ['type' => 'boolean', 'description' => 'The flag to indicate if HTTPS is forced. Defaults to true.'],
                            'is_preview_deployments_enabled' => ['type' => 'boolean', 'description' => 'Enable preview deployments for pull requests.'],
                            'install_command' => ['type' => 'string', 'description' => 'The install command.'],
                            'build_command' => ['type' => 'string', 'description' => 'The build command.'],
                            'start_command' => ['type' => 'string', 'description' => 'The start command.'],
                            'ports_mappings' => ['type' => 'string', 'description' => 'The ports mappings.'],
                            'base_directory' => ['type' => 'string', 'description' => 'The base directory for all commands.'],
                            'publish_directory' => ['type' => 'string', 'description' => 'The publish directory.'],
                            'health_check_enabled' => ['type' => 'boolean', 'description' => 'Health check enabled.'],
                            'health_check_path' => ['type' => 'string', 'description' => 'Health check path.'],
                            'health_check_port' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check port.'],
                            'health_check_host' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check host.'],
                            'health_check_method' => ['type' => 'string', 'description' => 'Health check method.'],
                            'health_check_return_code' => ['type' => 'integer', 'description' => 'Health check return code.'],
                            'health_check_scheme' => ['type' => 'string', 'description' => 'Health check scheme.'],
                            'health_check_response_text' => ['type' => 'string', 'nullable' => true, 'description' => 'Health check response text.'],
                            'health_check_interval' => ['type' => 'integer', 'description' => 'Health check interval in seconds.'],
                            'health_check_timeout' => ['type' => 'integer', 'description' => 'Health check timeout in seconds.'],
                            'health_check_retries' => ['type' => 'integer', 'description' => 'Health check retries count.'],
                            'health_check_start_period' => ['type' => 'integer', 'description' => 'Health check start period in seconds.'],
                            'limits_memory' => ['type' => 'string', 'description' => 'Memory limit.'],
                            'limits_memory_swap' => ['type' => 'string', 'description' => 'Memory swap limit.'],
                            'limits_memory_swappiness' => ['type' => 'integer', 'description' => 'Memory swappiness.'],
                            'limits_memory_reservation' => ['type' => 'string', 'description' => 'Memory reservation.'],
                            'limits_cpus' => ['type' => 'string', 'description' => 'CPU limit.'],
                            'limits_cpuset' => ['type' => 'string', 'nullable' => true, 'description' => 'CPU set.'],
                            'limits_cpu_shares' => ['type' => 'integer', 'description' => 'CPU shares.'],
                            'custom_labels' => ['type' => 'string', 'description' => 'Custom labels.'],
                            'replicas' => ['type' => 'integer', 'minimum' => 1, 'maximum' => Application::MAX_REPLICAS, 'description' => 'Number of containers on one server. Not used by the dockercompose build pack.'],
                            'load_balancer_strategy' => ['type' => 'string', 'enum' => ['round_robin', 'least_connections', 'least_time', 'client_ip'], 'description' => 'How the proxy picks a replica for a request. Not used by the dockercompose build pack.'],
                            'is_sticky_session_enabled' => ['type' => 'boolean', 'description' => 'Keep a visitor on one replica with a cookie.'],
                            'sticky_session_cookie_name' => ['type' => 'string', 'description' => 'Name of the sticky session cookie. Lowercase letters, digits, - and _, starting with a letter.'],
                            'sticky_session_max_age' => ['type' => 'integer', 'nullable' => true, 'minimum' => Application::MIN_STICKY_SESSION_MAX_AGE, 'maximum' => Application::MAX_STICKY_SESSION_MAX_AGE, 'description' => 'Seconds that the sticky session cookie lasts. Null lasts until the browser closes.'],
                            'custom_docker_run_options' => ['type' => 'string', 'description' => 'Custom docker run options.'],
                            'custom_docker_build_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom docker build options, for example --cache-from and --cache-to. Supports the {{COOLIFY_BRANCH}}, {{COOLIFY_RESOURCE_UUID}}, and {{SOURCE_COMMIT}} placeholders.'],
                            'post_deployment_command' => ['type' => 'string', 'description' => 'Post deployment command.'],
                            'post_deployment_command_container' => ['type' => 'string', 'description' => 'Post deployment command container.'],
                            'pre_deployment_command' => ['type' => 'string', 'description' => 'Pre deployment command.'],
                            'pre_deployment_command_container' => ['type' => 'string', 'description' => 'Pre deployment command container.'],
                            'manual_webhook_secret_github' => ['type' => 'string', 'description' => 'Manual webhook secret for Github. Needs the deploy ability.'],
                            'manual_webhook_secret_gitlab' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitlab. Needs the deploy ability.'],
                            'manual_webhook_secret_bitbucket' => ['type' => 'string', 'description' => 'Manual webhook secret for Bitbucket. Needs the deploy ability.'],
                            'manual_webhook_secret_gitea' => ['type' => 'string', 'description' => 'Manual webhook secret for Gitea. Needs the deploy ability.'],
                            'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'How to set redirect with Traefik / Caddy. www<->non-www.', 'enum' => ['www', 'non-www', 'both']],
                            'ip_allowlist' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated IP addresses or CIDR ranges allowed to reach the application through the proxy. Empty allows everyone.'],
                            'instant_deploy' => ['type' => 'boolean', 'description' => 'The flag to indicate if the application should be deployed instantly.'],
                            'dockerfile' => ['type' => 'string', 'description' => 'The Dockerfile content.'],
                            'dockerfile_location' => ['type' => 'string', 'description' => 'The Dockerfile location in the repository.'],
                            'dockerfile_target_build' => ['type' => 'string', 'nullable' => true, 'description' => 'The Docker build target (stage) in the Dockerfile.'],
                            'docker_compose_location' => ['type' => 'string', 'description' => 'The Docker Compose location.'],
                            'docker_compose_custom_start_command' => ['type' => 'string', 'description' => 'The Docker Compose custom start command.'],
                            'docker_compose_custom_build_command' => ['type' => 'string', 'description' => 'The Docker Compose custom build command.'],
                            'docker_compose_domains' => [
                                'type' => 'array',
                                'description' => 'Array of URLs to be applied to containers of a dockercompose application.',
                                'items' => new OA\Schema(
                                    type: 'object',
                                    properties: [
                                        'name' => ['type' => 'string', 'description' => 'The service name as defined in docker-compose.'],
                                        'domain' => ['type' => 'string', 'description' => 'Comma-separated list of URLs (e.g. "https://app.coolify.io,https://app2.coolify.io")'],
                                        'redirect' => ['type' => 'string', 'nullable' => true, 'description' => 'Per-service www/non-www redirect for this compose service.', 'enum' => ['www', 'non-www', 'both']],
                                    ],
                                ),
                            ],
                            'watch_paths' => ['type' => 'string', 'description' => 'Watch path patterns, one per line (newline-separated). Commas do not separate patterns.'],
                            'use_build_server' => ['type' => 'boolean', 'nullable' => true, 'description' => 'Use build server.'],
                            'use_build_secrets' => ['type' => 'boolean', 'description' => 'Use Docker Build Secrets for build-time environment variables.'],
                            'http_basic_auth_hash_algorithm' => ['type' => 'string', 'enum' => ['bcrypt', 'argon2id'], 'description' => 'Hash algorithm for the HTTP Basic Authentication password. Argon2id needs the Caddy proxy, version 2.11 or newer.'],
                            'http_basic_auth_bcrypt_cost' => ['type' => 'integer', 'minimum' => 4, 'maximum' => 14, 'description' => 'Bcrypt cost for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_memory_cost' => ['type' => 'integer', 'minimum' => 8192, 'maximum' => 262144, 'description' => 'Argon2id memory cost in KiB for the HTTP Basic Authentication password.'],
                            'http_basic_auth_argon2id_time_cost' => ['type' => 'integer', 'minimum' => 1, 'maximum' => 12, 'description' => 'Argon2id time cost (iterations) for the HTTP Basic Authentication password.'],
                            'is_git_submodules_enabled' => ['type' => 'boolean', 'description' => 'Clone Git submodules.'],
                            'is_git_lfs_enabled' => ['type' => 'boolean', 'description' => 'Enable Git LFS.'],
                            'is_git_shallow_clone_enabled' => ['type' => 'boolean', 'description' => 'Use a shallow Git clone.'],
                            'is_auto_cancel_queued_deployments_enabled' => ['type' => 'boolean', 'description' => 'Cancel older queued webhook deployments when a newer push arrives. Default: true.'],
                            'is_auto_cancel_building_deployments_enabled' => ['type' => 'boolean', 'description' => 'Also stop an older webhook deployment that is still building when a newer push arrives. A deployment that already started to replace containers always finishes. This also cancels queued webhook deployments. Default: false.'],
                            'disable_build_cache' => ['type' => 'boolean', 'description' => 'Disable the build cache.'],
                            'inject_build_args_to_dockerfile' => ['type' => 'boolean', 'description' => 'Inject build arguments into the Dockerfile build.'],
                            'include_source_commit_in_build' => ['type' => 'boolean', 'description' => 'Include the source commit in the build.'],
                            'include_network_hosts_in_build' => ['type' => 'boolean', 'description' => 'Add the containers of the destination network as build hosts.'],
                            'is_env_sorting_enabled' => ['type' => 'boolean', 'description' => 'Sort environment variables.'],
                            'redact_all_env_values_in_logs' => ['type' => 'boolean', 'description' => 'Redact all environment variable values in logs. When false, only locked (shown once) values are redacted. Requires team admin permissions.'],
                            'include_coolify_default_variables' => ['type' => 'boolean', 'default' => true, 'description' => 'Add the predefined COOLIFY_* variables (COOLIFY_URL, COOLIFY_FQDN, ...) to the environment. Requires team admin permissions. Redeploy to apply it.'],
                            'is_pr_deployments_public_enabled' => ['type' => 'boolean', 'description' => 'Make pull request deployments public.'],
                            'is_pr_deployments_public_approval_required' => ['type' => 'boolean', 'description' => 'With public pull request deployments, each commit of a pull request from a fork waits for an admin to approve it. Set to false to deploy fork pull requests without approval. If you omit it, the current value stays.'],
                            'use_production_values_in_previews' => ['type' => 'boolean', 'description' => 'Copy the value of a new production environment variable to its preview copy. When false, the preview copy is empty and previews do not get preview variables that still have the production value. Default: true.'],
                            'stop_grace_period' => ['type' => 'integer', 'nullable' => true, 'minimum' => 1, 'maximum' => 3600, 'description' => 'Container stop grace period in seconds.'],
                            'rolling_update_drain_seconds' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 300, 'description' => 'Seconds to wait after the new container is healthy before old containers stop during a rolling update. 0 turns the wait off. Default: 5.'],
                            'docker_images_to_keep' => ['type' => 'integer', 'minimum' => 0, 'maximum' => 100, 'description' => 'Number of Docker images to retain.'],
                            'is_gzip_enabled' => ['type' => 'boolean', 'description' => 'Enable gzip compression.'],
                            'is_stripprefix_enabled' => ['type' => 'boolean', 'description' => 'Enable path prefix stripping.'],
                            'is_permanent_redirect_enabled' => ['type' => 'boolean', 'description' => 'Use permanent redirects (301/308) instead of temporary (302/307) for the HTTP to HTTPS and www redirects. Defaults to false.'],
                            'traefik_certificate_resolver' => ['type' => 'string', 'nullable' => true, 'description' => 'Traefik certificate resolver for this application. Null uses the server setting, "none" uses no resolver.'],
                            'is_container_label_readonly_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Let Coolify manage the container labels. True regenerates custom_labels from domains, redirect, and proxy settings. False keeps custom_labels as you set them: domains, redirect, and basic auth changes then do not change the labels.'],
                            'is_raw_compose_deployment_enabled' => ['type' => 'boolean', 'description' => 'Deploy the raw Docker Compose definition.'],
                            'is_log_drain_enabled' => ['type' => 'boolean', 'description' => 'Enable log drain for the application.'],
                            'is_gpu_enabled' => ['type' => 'boolean', 'description' => 'Enable GPU support.'],
                            'gpu_driver' => ['type' => 'string', 'description' => 'GPU driver name.'],
                            'gpu_count' => ['type' => 'string', 'nullable' => true, 'description' => 'Number of GPUs to allocate.'],
                            'gpu_device_ids' => ['type' => 'string', 'nullable' => true, 'description' => 'Comma-separated GPU device IDs.'],
                            'gpu_options' => ['type' => 'string', 'nullable' => true, 'description' => 'Additional GPU options.'],
                            'is_consistent_container_name_enabled' => ['type' => 'boolean', 'description' => 'Use a consistent container name across deployments.'],
                            'is_image_scan_enabled' => ['type' => 'boolean', 'description' => 'Scan the images of the application for vulnerabilities. Needs image scanning on the server. Default true.'],
                            'custom_internal_name' => ['type' => 'string', 'nullable' => true, 'description' => 'Custom internal container name. Turns is_consistent_container_name_enabled on when that field is not sent; sending it as false together with a name returns 422.'],
                            'custom_container_name_prefix' => ['type' => 'string', 'nullable' => true, 'description' => 'Prefix for generated container names (prefix-20260908T141530). Slugified and unique across the instance.'],
                            'preview_url_template' => ['type' => 'string', 'description' => 'Preview URL template.'],
                            'max_restart_count' => ['type' => 'integer', 'minimum' => 0, 'description' => 'Maximum container restart count before stopping.'],
                            'connect_to_docker_network' => ['type' => 'boolean', 'description' => 'The flag to connect the service to the predefined Docker network.'],
                            'force_domain_override' => ['type' => 'boolean', 'description' => 'Force domain usage even if conflicts are detected. Default is false.'],
                            'is_container_label_escape_enabled' => ['type' => 'boolean', 'default' => true, 'description' => 'Escape special characters in labels. By default, $ (and other chars) is escaped. So if you write $ in the labels, it will be saved as $$. If you want to use env variables inside the labels, turn this off.'],
                            'is_preserve_repository_enabled' => ['type' => 'boolean', 'description' => 'Preserve git repository during application update. If false, the existing repository will be removed and replaced with the new one. If true, the existing repository will be kept and the new one will be ignored. Default is false.'],
                        ],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 200,
                description: 'Application updated.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'uuid' => ['type' => 'string'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 403,
                description: 'The token needs the deploy ability to set a manual webhook secret.',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
            new OA\Response(
                response: 409,
                description: 'Domain conflicts detected.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Domain conflicts detected. Use force_domain_override=true to proceed.'],
                                'warning' => ['type' => 'string', 'example' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.'],
                                'conflicts' => [
                                    'type' => 'array',
                                    'items' => new OA\Schema(
                                        type: 'object',
                                        properties: [
                                            'domain' => ['type' => 'string', 'example' => 'example.com'],
                                            'resource_name' => ['type' => 'string', 'example' => 'My Application'],
                                            'resource_uuid' => ['type' => 'string', 'nullable' => true, 'example' => 'abc123-def456'],
                                            'resource_type' => ['type' => 'string', 'enum' => ['application', 'service', 'instance'], 'example' => 'application'],
                                            'message' => ['type' => 'string', 'example' => 'Domain example.com is already in use by application \'My Application\''],
                                        ]
                                    ),
                                ],
                            ]
                        )
                    ),
                ]
            ),
        ]
    )]
    public function update_by_uuid(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('update', $application);
        if ($response = $this->archiveSiteFieldsResponse($application, $request)) {
            return $response;
        }
        $settingsBefore = $application->settings->getAttributes();

        if ($request->boolean('use_build_server') && ! $application->settings->is_build_server_enabled) {
            $this->authorize('useBuildServers', $application);
        }

        if ($request->has('redact_all_env_values_in_logs') || $request->has('include_coolify_default_variables')) {
            $this->authorize('manageEnvironment', $application);
        }

        if ($request->instant_deploy) {
            abort_unless($request->user()->tokenCan('deploy') || $request->user()->tokenCan('root'), 403, 'Missing required permissions: deploy');
            $this->authorize('deploy', $application);
        }

        $dnsCleanup = app(ManagedDnsRecordCleanup::class);
        $previousDnsHostnames = $dnsCleanup->hostnamesOf($application);
        $server = $application->destination->server;
        $allowedFields = ['name', 'description', 'is_static', 'is_spa', 'is_auto_deploy_enabled', 'is_force_https_enabled', 'is_preview_deployments_enabled', 'domains', 'noindex_domains', 'git_repository', 'git_branch', 'git_commit_sha', 'git_https_username', 'git_https_password', 'docker_registry_image_name', 'docker_registry_image_tag', 'build_pack', 'static_image', 'install_command', 'build_command', 'start_command', 'ports_exposes', 'ports_mappings', 'custom_network_aliases', 'base_directory', 'publish_directory', 'health_check_enabled', 'health_check_type', 'health_check_command', 'health_check_path', 'health_check_port', 'health_check_host', 'health_check_method', 'health_check_return_code', 'health_check_scheme', 'health_check_response_text', 'health_check_interval', 'health_check_timeout', 'health_check_retries', 'health_check_start_period', 'limits_memory', 'limits_memory_swap', 'limits_memory_swappiness', 'limits_memory_reservation', 'limits_cpus', 'limits_cpuset', 'limits_cpu_shares', 'custom_labels', 'custom_docker_run_options', 'custom_docker_build_options', 'post_deployment_command', 'post_deployment_command_container', 'pre_deployment_command', 'pre_deployment_command_container', 'watch_paths', 'manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea', 'dockerfile_location', 'dockerfile_target_build', 'docker_compose_location', 'docker_compose_custom_start_command', 'docker_compose_custom_build_command', 'docker_compose_domains', 'redirect', 'instant_deploy', 'use_build_server', 'use_build_secrets', 'custom_nginx_configuration', 'is_http_basic_auth_enabled', 'http_basic_auth_username', 'http_basic_auth_password', 'http_basic_auth_hash_algorithm', 'http_basic_auth_bcrypt_cost', 'http_basic_auth_argon2id_memory_cost', 'http_basic_auth_argon2id_time_cost', 'ip_allowlist', 'load_balancer_strategy', 'is_sticky_session_enabled', 'sticky_session_cookie_name', 'sticky_session_max_age', 'connect_to_docker_network', 'force_domain_override', 'is_container_label_escape_enabled', 'is_preserve_repository_enabled', 'preview_url_template', 'max_restart_count', 'replicas', 'github_app_uuid', 'gitea_app_uuid', 'dockerfile', ...self::APPLICATION_SETTING_FIELDS];

        $validationRules = [
            'name' => ValidationPatterns::nameRules(required: false, nullable: false),
            'github_app_uuid' => 'string',
            'gitea_app_uuid' => 'string',
            'dockerfile' => 'string',
            'description' => ValidationPatterns::descriptionRules(),
            'watch_paths' => 'string|nullable',
            'docker_compose_domains' => 'array|nullable',
            'docker_compose_domains.*' => 'array:name,domain,redirect',
            'docker_compose_domains.*.name' => 'string|required',
            'docker_compose_domains.*.domain' => ValidationPatterns::applicationDomainRules(),
            'docker_compose_domains.*.redirect' => 'nullable|string|in:www,non-www,both',
            'custom_nginx_configuration' => 'string|nullable',
            'is_http_basic_auth_enabled' => 'boolean',
            'is_preview_deployments_enabled' => 'boolean|nullable',
            'http_basic_auth_username' => 'string',
            // bcrypt ignores everything after 72 bytes. Labels for Traefik always use bcrypt and are also generated on
            // Caddy servers when "Labels for all supported proxies" is selected, so that the proxy can be switched easily.
            'http_basic_auth_password' => 'string|max:72',
            'include_source_commit_in_build' => 'boolean',
            'ports_exposes' => ['nullable', ...ValidationPatterns::exposedPortsRules()],
        ];
        $validationRules = array_merge(sharedDataApplications($application), $validationRules);
        // A token without read:sensitive reads the repository URL without its credentials. Sending it back keeps them.
        // A token that reads them gets the full URL, so the URL without credentials removes them.
        if ($request->has('git_repository') && ! canReadResourceSecretsFromApi($application) && $request->input('git_repository') !== $application->git_repository
            && $request->input('git_repository') === gitUrlWithoutCredentials($application->git_repository)) {
            $request->merge(['git_repository' => $application->git_repository]);
        }
        // A change of Gitea source checks the repository against the Gitea instance below.
        if ($request->input('git_repository') !== $application->git_repository && ! $request->has('gitea_app_uuid')) {
            $validationRules['git_repository'] = ['string', new ValidGitRepositoryUrl(allowRepositoryPath: true)];
        }
        $validationMessages = [
            ...ValidationPatterns::combinedMessages(),
            'docker_compose_domains.*.array' => 'An item in the docker_compose_domains array has invalid fields. Only name, domain, and redirect fields are supported.',
        ];
        $validator = Validator::make($request->all(), $validationRules, $validationMessages);

        if ($request->has('custom_nginx_configuration') && ! is_null($request->custom_nginx_configuration)) {
            if (! isBase64Encoded($request->custom_nginx_configuration)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'custom_nginx_configuration' => ['The custom_nginx_configuration should be base64 encoded.'],
                    ],
                ], 422);
            }
            $customNginxConfiguration = base64_decode($request->custom_nginx_configuration);
            if (mb_detect_encoding($customNginxConfiguration, 'UTF-8', true) === false) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'custom_nginx_configuration' => ['The custom_nginx_configuration should be base64 encoded.'],
                    ],
                ], 422);
            }
            $request->merge([
                'custom_nginx_configuration' => $customNginxConfiguration,
            ]);
        }
        if ($request->has('dockerfile')) {
            if (blank($application->dockerfile)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'dockerfile' => ['The dockerfile can only be updated for applications created from a Dockerfile.'],
                    ],
                ], 422);
            }
            $dockerfile = is_string($request->dockerfile) && isBase64Encoded($request->dockerfile) ? base64_decode($request->dockerfile) : false;
            if ($dockerfile === false || blank($dockerfile) || mb_detect_encoding($dockerfile, 'UTF-8', true) === false) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'dockerfile' => ['The dockerfile should be base64 encoded.'],
                    ],
                ], 422);
            }
            $request->merge([
                'dockerfile' => $dockerfile,
            ]);
        }
        $return = $this->validateDataApplications($request, $server, $application);
        if ($return instanceof JsonResponse) {
            return $return;
        }
        if ($replicasValidation = $this->replicasValidationResponse($request, $application)) {
            return $replicasValidation;
        }
        if ($loadBalancerValidation = $this->loadBalancerValidationResponse($request, $application)) {
            return $loadBalancerValidation;
        }
        $extraFields = array_diff(array_keys($request->all()), $allowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            if (! empty($extraFields)) {
                foreach ($extraFields as $field) {
                    $errors->add($field, $this->extraApplicationFieldMessage($field));
                }
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }
        $newSource = null;
        if ($request->has('github_app_uuid') && $request->has('gitea_app_uuid')) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['gitea_app_uuid' => ['Send only one of github_app_uuid or gitea_app_uuid.']],
            ], 422);
        }
        foreach (['github_app_uuid' => GithubApp::class, 'gitea_app_uuid' => GiteaApp::class] as $sourceUuidField => $sourceClass) {
            if (! $request->has($sourceUuidField)) {
                continue;
            }
            if ($application->build_pack === 'dockerimage' || filled($application->dockerfile) || $application->deploymentType() === 'deploy_key') {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        $sourceUuidField => ["The {$sourceUuidField} can only be changed for applications deployed from a Git source or public repository."],
                    ],
                ], 422);
            }
            $newSource = $this->teamSourceByUuid($sourceClass, $request->input($sourceUuidField), $teamId);
            if (! $newSource?->isConnected()) {
                return response()->json(['message' => $sourceClass === GithubApp::class ? 'Github App not found.' : 'Gitea App not found.'], 404);
            }
            if (! $application->source?->is($newSource)) {
                $this->authorize('useTeamCredentials', $application);
            }
        }
        $sourceRepository = null;
        $repositoryChanged = $request->has('git_repository') && $request->input('git_repository') !== $application->git_repository;
        $source = $newSource ?? ($repositoryChanged && $application->deploymentType() === 'source' ? $application->source : null);
        if ($source && ! $source->is_public) {
            $sourceRepository = $this->gitSourceRepository($source, (string) $request->input('git_repository', $application->git_repository));
            if ($sourceRepository instanceof JsonResponse) {
                return $sourceRepository;
            }
        }

        if ($request->hasAny(['git_https_username', 'git_https_password'])) {
            if ($application->deploymentType() !== 'other') {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['git_https_password' => ['HTTPS credentials can only be used by applications that clone a repository without a Git source or deploy key.']],
                ], 422);
            }
            if ($request->filled('git_https_username') && ! $request->filled('git_https_password') && blank($application->git_https_password)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['git_https_password' => ['The git_https_password is required with git_https_username.']],
                ], 422);
            }
        }

        $requestedBuildPack = $request->input('build_pack', $application->build_pack);
        $isCompose = $requestedBuildPack === 'dockercompose';
        $applicationSettings = $this->applicationSettingsFromRequest($request);
        // Coolify always generates the labels of a Compose application. Labels in the same request can contain the new domains.
        // A request that turns off the label management can still set the domains, and keeps the custom labels.
        $labelsWritable = ! $application->settings->is_container_label_readonly_enabled
            && ! ($applicationSettings['is_container_label_readonly_enabled'] ?? false)
            && ! $isCompose
            && ! $request->has('custom_labels');
        $writableLabelsMessage = 'Domains cannot be edited while container labels are writable. Set domains in the Labels section on General.';
        // A client can send the stored domains again.
        $changesDomains = $request->has('domains') && (! is_string($request->domains ?? '')
            || ValidationPatterns::normalizeApplicationDomains($request->domains) !== ValidationPatterns::normalizeApplicationDomains($application->fqdn));
        if ($labelsWritable && $changesDomains) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['domains' => [$writableLabelsMessage]],
            ], 422);
        }
        if ($prefixValidation = $this->containerNamePrefixValidationResponse($applicationSettings, $application->destination->server, $application)) {
            return $prefixValidation;
        }
        $requestedImage = (clone $application)->fill($request->only(['docker_registry_image_name', 'build_pack']));
        if ($requestedImage->isDirty(['docker_registry_image_name', 'build_pack']) && $imageNameValidation = $this->sharedImageNameValidationResponse($requestedImage)) {
            return $imageNameValidation;
        }
        if ($internalNameValidation = $this->customInternalNameValidationResponse($applicationSettings, $application->destination->server, $application)) {
            return $internalNameValidation;
        }
        $buildPackChanged = $request->has('build_pack') && $requestedBuildPack !== $application->build_pack;
        if (($applicationSettings['is_raw_compose_deployment_enabled'] ?? false) && ! $isCompose) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => [
                    'is_raw_compose_deployment_enabled' => ['Raw compose deployment can only be enabled for Docker Compose applications.'],
                ],
            ], 422);
        }
        $accessErrors = $request->hasAny(['is_http_basic_auth_enabled', 'ip_allowlist', 'is_raw_compose_deployment_enabled', 'build_pack'])
            && ! $application->supportsProxyAccessSettings($requestedBuildPack, $applicationSettings['is_raw_compose_deployment_enabled'] ?? null)
            ? Application::unsupportedProxyAccessErrors(
                $request->boolean('is_http_basic_auth_enabled', (bool) $application->is_http_basic_auth_enabled),
                $request->has('ip_allowlist') ? $request->input('ip_allowlist') : $application->ip_allowlist,
            )
            : [];
        if ($accessErrors !== []) {
            return $this->unsupportedProxyAccessResponse($accessErrors);
        }

        $requestHasHttpBasicAuth = $request->hasAny([
            'is_http_basic_auth_enabled',
            'http_basic_auth_username',
            'http_basic_auth_password',
            'http_basic_auth_hash_algorithm',
            'http_basic_auth_bcrypt_cost',
            'http_basic_auth_argon2id_memory_cost',
            'http_basic_auth_argon2id_time_cost',
        ]);

        if ($request->boolean('is_http_basic_auth_enabled')) {
            if (blank($application->http_basic_auth_username) || blank($application->http_basic_auth_password)) {
                $validationErrors = [];
                if (blank($request->http_basic_auth_username)) {
                    $validationErrors['http_basic_auth_username'] = 'The http_basic_auth_username is required.';
                }
                if (blank($request->http_basic_auth_password)) {
                    $validationErrors['http_basic_auth_password'] = 'The http_basic_auth_password is required.';
                }
                if (count($validationErrors) > 0) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => $validationErrors,
                    ], 422);
                }
            }
        }

        // For dockercompose applications, domains (fqdn) field should not be used
        // Only docker_compose_domains should be used to set domains for individual services
        if ($isCompose && $request->has('domains')) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => [
                    'domains' => ['The domains field cannot be used for dockercompose applications. Use docker_compose_domains instead to set domains for individual services.'],
                ],
            ], 422);
        }

        $domains = $request->domains;
        $requestHasDomains = $request->has('domains');
        if ($requestHasDomains) {
            $uuid = $request->route('uuid');
            $errors = ValidationPatterns::validateApplicationDomains($request->domains);

            if (count($errors) > 0) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => $errors,
                ], 422);
            }
            $domains = ValidationPatterns::normalizeApplicationDomains($request->domains);
            $request->offsetSet('domains', $domains);
            $urls = collect(ValidationPatterns::applicationDomainList($domains));
            // Check for domain conflicts
            $result = checkIfDomainIsAlreadyUsedViaAPI($urls, $teamId, $uuid);
            if (isset($result['error'])) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['domains' => [$result['error']]],
                ], 422);
            }

            // If there are conflicts and force is not enabled, return warning
            if ($result['hasConflicts'] && ! $request->boolean('force_domain_override')) {
                return response()->json([
                    'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                    'conflicts' => $result['conflicts'],
                    'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
                ], 409);
            }
        }

        $redirectPairedFqdn = null;
        $redirect = $request->input('redirect', $application->redirect);
        $redirectChanged = $redirect !== $application->redirect;
        if (in_array($redirect, ['www', 'non-www'], true) && ($redirectChanged || ($changesDomains && ! $isCompose))) {
            if ($isCompose) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['redirect' => ['Set the redirect direction per compose service.']],
                ], 422);
            }

            $baseDomainString = $requestHasDomains ? $domains : $application->fqdn;
            $baseDomains = DomainUrls::split(is_string($baseDomainString) ? $baseDomainString : null);
            $pairedDomains = DomainUrls::withWwwNonWwwCounterparts($baseDomains);
            $pairedDomainString = ValidationPatterns::normalizeApplicationDomains(implode(',', $pairedDomains));
            $addedDomains = array_values(array_diff($pairedDomains, $baseDomains));
            if ($addedDomains !== []) {
                if ($labelsWritable) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['redirect' => [$writableLabelsMessage]],
                    ], 422);
                }
                $errors = ValidationPatterns::validateApplicationDomains($pairedDomainString ?? '');
                if ($errors !== []) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['domains' => $errors],
                    ], 422);
                }
                $result = checkIfDomainIsAlreadyUsedViaAPI(collect($addedDomains), $teamId, $request->route('uuid'));
                if (isset($result['error'])) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['domains' => [$result['error']]],
                    ], 422);
                }
                if ($result['hasConflicts'] && ! $request->boolean('force_domain_override')) {
                    return response()->json([
                        'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                        'conflicts' => $result['conflicts'],
                        'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
                    ], 409);
                }
                if ($requestHasDomains) {
                    $domains = $pairedDomainString;
                    $request->offsetSet('domains', $domains);
                } else {
                    $redirectPairedFqdn = $pairedDomainString;
                }
            }

            $finalDomainString = $requestHasDomains ? $domains : ($redirectPairedFqdn ?? $application->fqdn);
            $addresses = ServerDnsAddresses::forServer($server);
            $message = DomainUrls::missingRedirectDomainMessage(
                $redirect,
                collect(DomainUrls::split(is_string($finalDomainString) ? $finalDomainString : null)),
                $addresses->address,
                $addresses->configured,
            );
            if ($redirectChanged && $message !== null) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['redirect' => [$message]],
                ], 422);
            }
        }

        $dockerComposeDomainsJson = collect();
        if ($request->has('docker_compose_domains')) {
            if (empty($application->docker_compose_raw)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'docker_compose_domains' => ['Cannot set docker_compose_domains without docker_compose_raw. Reload the compose file from the git repository first.'],
                    ],
                ], 422);
            }

            $dockerComposeDomains = collect($request->docker_compose_domains);

            // Collect all URLs from all docker_compose_domains items
            $urls = $dockerComposeDomains->flatMap(function ($item) {
                $domainValue = data_get($item, 'domain');
                if (blank($domainValue)) {
                    return [];
                }

                return str($domainValue)->replaceStart(',', '')->replaceEnd(',', '')->trim()->explode(',')->map(fn ($url) => trim($url))->filter();
            });

            $errors = [];
            $urls = $urls->map(function ($url) use (&$errors) {
                if (! isValidDomainUrl($url)) {
                    $errors[] = "Invalid URL: {$url}";

                    return $url;
                }
                $scheme = parse_url($url, PHP_URL_SCHEME) ?? '';
                if (! in_array(strtolower($scheme), ['http', 'https'])) {
                    $errors[] = "Invalid URL scheme: {$scheme} for URL: {$url}. Only http and https are supported.";
                }

                return $url;
            });

            $duplicates = $urls->duplicates()->unique()->values();
            if ($duplicates->isNotEmpty() && ! $request->boolean('force_domain_override')) {
                $errors[] = 'The current request contains conflicting URLs: '.implode(', ', $duplicates->toArray()).' Use force_domain_override=true to proceed.';
            }

            if (count($errors) > 0) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['docker_compose_domains' => $errors],
                ], 422);
            }

            // Check for domain conflicts
            if ($urls->isNotEmpty()) {
                $result = checkIfDomainIsAlreadyUsedViaAPI($urls, $teamId, $request->route('uuid'));
                if (isset($result['error'])) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['docker_compose_domains' => [$result['error']]],
                    ], 422);
                }

                if ($result['hasConflicts'] && ! $request->boolean('force_domain_override')) {
                    return response()->json([
                        'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                        'conflicts' => $result['conflicts'],
                        'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
                    ], 409);
                }
            }

            $yaml = parseDockerComposeYaml($application->docker_compose_raw);
            $services = data_get($yaml, 'services', []);
            $existingDockerComposeDomains = json_decode($application->docker_compose_domains ?? '[]', true) ?? [];
            $dockerComposeDomains->each(function ($domain) use ($services, $dockerComposeDomainsJson, $existingDockerComposeDomains) {
                $name = data_get($domain, 'name');
                if ($name && is_array($services) && isset($services[$name])) {
                    $entry = ['domain' => data_get($domain, 'domain')];
                    $redirect = array_key_exists('redirect', $domain)
                        ? data_get($domain, 'redirect')
                        : data_get($existingDockerComposeDomains[$name] ?? [], 'redirect');
                    if (in_array($redirect, ['www', 'non-www', 'both'], true)) {
                        $entry['redirect'] = $redirect;
                    }
                    $dockerComposeDomainsJson->put($name, $entry);
                }
            });
            $request->offsetUnset('docker_compose_domains');
        }
        $instantDeploy = $request->instant_deploy;
        $isStatic = $request->is_static;
        if ($buildPackChanged && ! in_array($requestedBuildPack, ['nixpacks', 'railpack'], true) && ! $request->has('is_static')) {
            $isStatic = false;
        }
        $isSpa = $request->is_spa;
        $isAutoDeployEnabled = $request->is_auto_deploy_enabled;
        $isForceHttpsEnabled = $request->is_force_https_enabled;
        $isPreviewDeploymentsEnabled = $request->is_preview_deployments_enabled;
        $connectToDockerNetwork = $request->connect_to_docker_network;
        $useBuildServer = $request->use_build_server;
        $useBuildSecrets = $request->use_build_secrets;
        $isContainerLabelEscapeEnabled = $request->boolean('is_container_label_escape_enabled');
        $isPreserveRepositoryEnabled = $request->boolean('is_preserve_repository_enabled');
        $includeSourceCommitInBuild = $request->boolean('include_source_commit_in_build');
        $oldComposeLocation = $application->docker_compose_location;
        $oldBaseDirectory = $application->base_directory;
        // A failed save keeps none of the changes. The audit event and the deployment follow the commit.
        $saveChanges = fn () => DB::transaction(function () use ($oldComposeLocation, $oldBaseDirectory, $application, $request, $useBuildServer, $useBuildSecrets, $isStatic, $isSpa, $isAutoDeployEnabled, $isForceHttpsEnabled, $isPreviewDeploymentsEnabled, $connectToDockerNetwork, $isContainerLabelEscapeEnabled, $isPreserveRepositoryEnabled, $includeSourceCommitInBuild, $applicationSettings, $allowedFields, $requestHasDomains, $server, $domains, $redirectPairedFqdn, $dockerComposeDomainsJson, $newSource, $sourceRepository, $requestHasHttpBasicAuth, $buildPackChanged): array {
            $previousPorts = $application->main_port();
            if (isset($useBuildServer)) {
                $application->settings->is_build_server_enabled = $useBuildServer;
                $application->settings->save();
            }
            if (isset($useBuildSecrets)) {
                $application->settings->use_build_secrets = $useBuildSecrets;
                $application->settings->save();
            }

            if (isset($isStatic)) {
                $application->settings->is_static = $isStatic;
                $application->settings->save();
            }

            $isSpaChanged = false;
            if (isset($isSpa)) {
                $isSpaChanged = (bool) $application->settings->is_spa !== (bool) $isSpa;
                $application->settings->is_spa = $isSpa;
                $application->settings->save();
            }

            if (isset($isAutoDeployEnabled)) {
                $application->settings->is_auto_deploy_enabled = $isAutoDeployEnabled;
                $application->settings->save();
            }

            $forceHttpsChanged = false;
            if (isset($isForceHttpsEnabled)) {
                $application->settings->is_force_https_enabled = $isForceHttpsEnabled;
                $forceHttpsChanged = $application->settings->isDirty('is_force_https_enabled');
                $application->settings->save();
            }

            if (isset($isPreviewDeploymentsEnabled)) {
                $application->settings->is_preview_deployments_enabled = $isPreviewDeploymentsEnabled;
                $application->settings->save();
            }

            if (isset($connectToDockerNetwork)) {
                $application->settings->connect_to_docker_network = $connectToDockerNetwork;
                $application->settings->save();
            }

            if ($request->has('is_container_label_escape_enabled')) {
                $application->settings->is_container_label_escape_enabled = $isContainerLabelEscapeEnabled;
                $application->settings->save();
            }
            if ($request->has('is_preserve_repository_enabled')) {
                $application->settings->is_preserve_repository_enabled = $isPreserveRepositoryEnabled;
                $application->settings->save();
            }
            if ($request->has('include_source_commit_in_build')) {
                $application->settings->include_source_commit_in_build = $includeSourceCommitInBuild;
                $application->settings->save();
            }
            $this->applyApplicationSettings($application, $applicationSettings);
            removeUnnecessaryFieldsFromRequest($request);

            $data = $request->only($allowedFields);
            if ($requestHasDomains) {
                data_set($data, 'fqdn', $domains);
            } elseif ($redirectPairedFqdn !== null) {
                data_set($data, 'fqdn', $redirectPairedFqdn);
            }
            if ($buildPackChanged && $request->input('build_pack') === 'static' && ! $request->has('ports_exposes')) {
                data_set($data, 'ports_exposes', '80');
            }
            if ($buildPackChanged && $request->input('build_pack') === 'dockercompose' && ! $request->has('docker_compose_location') && blank($application->docker_compose_location)) {
                data_set($data, 'docker_compose_location', '/docker-compose.yaml');
            }

            if ($dockerComposeDomainsJson->count() > 0) {
                [$dockerComposeDomainsJson, $domainPortOverrides] = $this->normalizeDockerComposeDomainPorts(
                    $dockerComposeDomainsJson,
                    $application->domain_port_overrides,
                );
                data_set($data, 'docker_compose_domains', json_encode($dockerComposeDomainsJson));
                data_set($data, 'domain_port_overrides', $domainPortOverrides);
            }
            $requestHasNoindexDomains = $request->has('noindex_domains');
            data_forget($data, 'noindex_domains');
            $application->fill($data);
            if ($buildPackChanged && $application->build_pack === 'static' && ! $request->has('custom_nginx_configuration')) {
                $application->custom_nginx_configuration = defaultNginxConfiguration();
            }
            if ($isSpaChanged && ! $request->has('custom_nginx_configuration')) {
                $application->custom_nginx_configuration = defaultNginxConfiguration($application->settings->is_spa ? 'spa' : 'static');
            }
            if ($request->exists('git_https_password')) {
                $application->git_https_password = $request->filled('git_https_password') ? $request->input('git_https_password') : null;
                if (blank($application->git_https_password)) {
                    $application->git_https_username = null;
                }
            }
            if ($newSource && ($application->source_id !== $newSource->id || $application->source_type !== $newSource->getMorphClass())) {
                $application->source_id = $newSource->id;
                $application->source_type = $newSource->getMorphClass();
                $application->repository_project_id = null;
            }
            if ($sourceRepository) {
                $application->git_repository = $sourceRepository['repository'];
                $application->repository_project_id = $sourceRepository['repository_project_id'];
            }
            if ($requestHasNoindexDomains) {
                // Must run after fqdn is filled: flags are kept only for domains the app still has.
                $application->setNoindexDomains($request->input('noindex_domains') ?? []);
            }
            if ($application->isDirty('fqdn') && $application->build_pack !== 'dockercompose') {
                // The model does the same on save, but the labels below need the port of each domain now.
                $normalizedDomains = DomainPortOverrides::normalize($application->fqdn, $application->domain_port_overrides);
                $application->fqdn = $normalizedDomains['fqdn'];
                $application->domain_port_overrides = $normalizedDomains['overrides'];
            }
            if ($application->settings->is_container_label_readonly_enabled && ($requestHasDomains || $requestHasNoindexDomains || $requestHasHttpBasicAuth || $forceHttpsChanged || $previousPorts !== $application->main_port() || $application->isDirty(['fqdn', 'redirect', 'replicas', 'load_balancer_strategy', 'is_sticky_session_enabled', 'sticky_session_cookie_name', 'sticky_session_max_age', 'ip_allowlist'])) && $server->isProxyShouldRun()) {
                $application->custom_labels = str(implode('|coolify|', generateLabelsApplication($application)))->replace('|coolify|', "\n");
            }
            $application->withoutAuditLogging(fn () => $application->save());
            // Loading the Compose file saves again, which replaces the list of changed fields.
            $savedFields = auditSavedFields($application);
            if ($application->wasChanged('dockerfile')) {
                $application->parseHealthcheckFromDockerfile($application->dockerfile);
            }
            $composePathChanged = ($application->docker_compose_location ?: '/docker-compose.yaml') !== ($oldComposeLocation ?: '/docker-compose.yaml')
                || rtrim((string) $application->base_directory, '/') !== rtrim((string) $oldBaseDirectory, '/');
            if ($composePathChanged && $application->build_pack === 'dockercompose' && $application->git_based()) {
                if ($forbidden = $this->deployAbilityForbiddenResponse($request, 'Changing the Compose path loads the file from the repository on the server, so it needs a token with the deploy permission.')) {
                    // The exception rolls back the changes above.
                    throw new HttpResponseException($forbidden);
                }
                try {
                    $oldCompose = $application->docker_compose_raw;
                    $application->withoutAuditLogging(fn () => $application->loadComposeFile(restoreBaseDirectory: $oldBaseDirectory, restoreDockerComposeLocation: $oldComposeLocation));
                    if ($application->docker_compose_raw !== $oldCompose) {
                        $savedFields[] = 'docker_compose_raw';
                    }
                } catch (\Throwable $e) {
                    throw ValidationException::withMessages(['docker_compose_location' => [htmlToPlainText($e->getMessage())]]);
                }
            }

            return $savedFields;
        });
        try {
            $savedFields = $saveChanges();
        } catch (ValidationException $e) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $e->errors(),
            ], 422);
        }
        $dnsCleanup->queueReleaseOfRemovedHostnames($application, $previousDnsHostnames, (int) $teamId);
        app(ResourceDnsRecords::class)->queueAutomaticRecords($application, $previousDnsHostnames);

        $changedSettings = collect($application->settings->getAttributes())
            ->reject(fn (mixed $value, string $field): bool => $field === 'updated_at' || ($settingsBefore[$field] ?? null) == $value)
            ->keys();
        $changedFields = array_values(array_unique([...$savedFields, ...$changedSettings]));
        if ($changedFields !== []) {
            auditLog('api.application.updated', [
                'team_id' => $teamId,
                'application_uuid' => $application->uuid,
                'application_name' => $application->name,
                'changed_fields' => $changedFields,
            ]);
        }

        if ($instantDeploy) {
            $deployment_uuid = new_public_id();

            $result = queue_application_deployment(
                application: $application,
                deployment_uuid: $deployment_uuid,
                is_api: true,
            );
            if ($result['status'] === 'skipped') {
                return response()->json([
                    'message' => $result['message'],
                ], 200);
            }
        }

        return response()->json([
            'uuid' => $application->uuid,
        ]);
    }

    #[OA\Get(
        summary: 'List Envs',
        description: 'List all envs by application UUID.',
        path: '/applications/{uuid}/envs',
        operationId: 'list-envs-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'All environment variables by application UUID.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'array',
                            items: new OA\Items(ref: '#/components/schemas/EnvironmentVariable')
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function envs(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();

        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('view', $application);
        if ($response = $this->archiveSiteEnvironmentVariablesResponse($application)) {
            return $response;
        }

        $envs = $application->environment_variables->sortBy('id')->merge($application->environment_variables_preview->sortBy('id'));

        $envs = $envs->map(function ($env) {
            $env->makeHidden([
                'service_id',
                'standalone_clickhouse_id',
                'standalone_dragonfly_id',
                'standalone_keydb_id',
                'standalone_mariadb_id',
                'standalone_mongodb_id',
                'standalone_mysql_id',
                'standalone_postgresql_id',
                'standalone_redis_id',
            ]);

            return $this->removeSensitiveData($env);
        });

        return response()->json($envs);
    }

    #[OA\Patch(
        summary: 'Update Env',
        description: 'Update env by application UUID.',
        path: '/applications/{uuid}/envs',
        operationId: 'update-env-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        requestBody: new OA\RequestBody(
            description: 'Env updated.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['key', 'value'],
                        properties: [
                            'key' => ['type' => 'string', 'description' => 'The key of the environment variable.'],
                            'value' => ['type' => 'string', 'description' => 'The value of the environment variable.'],
                            'is_preview' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is used in preview deployments.'],
                            'is_literal' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is a literal, nothing espaced.'],
                            'is_multiline' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is multiline.'],
                            'is_shown_once' => ['type' => 'boolean', 'description' => 'If true, the saved value is hidden in the UI and API responses. A lock is permanent: false does not unlock a locked variable, but a new value can still replace the locked one. MCP never returns environment variable values.'],
                            'compose_services' => ['type' => 'array', 'items' => ['type' => 'string'], 'nullable' => true, 'description' => 'Docker Compose services that get this variable. Null or an empty list means all services. Only for Docker Compose resources.'],
                        ],
                    ),
                ),
            ],
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Environment variable updated.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            ref: '#/components/schemas/EnvironmentVariable'
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function update_env_by_uuid(Request $request)
    {
        $allowedFields = ['key', 'value', 'is_preview', 'is_literal', 'is_multiline', 'is_shown_once', 'is_runtime', 'is_buildtime', 'comment', 'compose_services'];
        $teamId = getTeamIdFromToken();

        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();

        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('manageEnvironment', $application);
        if ($response = $this->archiveSiteEnvironmentVariablesResponse($application)) {
            return $response;
        }

        if ($request->has('key')) {
            $request->merge(['key' => ValidationPatterns::normalizeEnvironmentVariableKey((string) $request->key)]);
        }

        $validator = customApiValidator($request->all(), [
            'key' => ValidationPatterns::environmentVariableKeyRules(),
            'value' => 'string|nullable',
            'is_preview' => 'boolean',
            'is_literal' => 'boolean',
            'is_multiline' => 'boolean',
            'is_shown_once' => 'boolean',
            'is_runtime' => 'boolean',
            'is_buildtime' => 'boolean',
            'comment' => 'string|nullable|max:256',
            ...composeServicesValidationRules($application),
        ]);

        $extraFields = array_diff(array_keys($request->all()), $allowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            if (! empty($extraFields)) {
                foreach ($extraFields as $field) {
                    $errors->add($field, 'This field is not allowed.');
                }
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }
        $is_preview = $request->is_preview ?? false;
        $key = str($request->key)->trim()->replace(' ', '_')->value;
        $environmentVariables = $is_preview ? $application->environment_variables_preview : $application->environment_variables;
        $env = $environmentVariables->where('key', $key)->first();
        if (! $env) {
            return response()->json([
                'message' => 'Environment variable not found.',
            ], 404);
        }

        if ($request->has('value') && ($error = UpdateEnvironmentVariable::requiredValueError($env, $request->value))) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['value' => [$error]],
            ], 422);
        }

        if ($request->has('value')) {
            $env->value = $request->value;
        }
        $env->fill($request->only(['is_literal', 'is_multiline', 'is_shown_once', 'is_runtime', 'is_buildtime', 'comment', 'compose_services']));
        // One audit row with the application context, instead of a second row from the model.
        $env->withoutAuditLogging(fn () => $env->save());
        $changedFields = auditSavedFields($env);

        if ($changedFields !== []) {
            auditLog('api.application.env_updated', [
                'team_id' => $teamId,
                'application_uuid' => $application->uuid,
                'env_uuid' => $env->uuid,
                'env_key' => $env->key,
                'is_preview' => (bool) $is_preview,
                'changed_fields' => $changedFields,
            ]);
        }

        return response()->json($this->removeSensitiveData($env))->setStatusCode(201);
    }

    #[OA\Patch(
        summary: 'Update Envs (Bulk)',
        description: 'Update multiple envs by application UUID.',
        path: '/applications/{uuid}/envs/bulk',
        operationId: 'update-envs-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        requestBody: new OA\RequestBody(
            description: 'Bulk envs updated.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['data'],
                        properties: [
                            'data' => [
                                'type' => 'array',
                                'items' => new OA\Schema(
                                    type: 'object',
                                    properties: [
                                        'key' => ['type' => 'string', 'description' => 'The key of the environment variable.'],
                                        'value' => ['type' => 'string', 'description' => 'The value of the environment variable.'],
                                        'is_preview' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is used in preview deployments.'],
                                        'is_literal' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is a literal, nothing espaced.'],
                                        'is_multiline' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is multiline.'],
                                        'is_shown_once' => ['type' => 'boolean', 'description' => 'If true, the saved value is hidden in the UI and API responses. A lock is permanent: false does not unlock a locked variable, but a new value can still replace the locked one. MCP never returns environment variable values.'],
                                        'copy_value_to_preview' => ['type' => 'boolean', 'description' => 'Only for a new production variable of an application: false leaves its preview copy empty. True or not set uses the use_production_values_in_previews setting of the application, so it cannot copy the value when that setting is false.'],
                                        'compose_services' => ['type' => 'array', 'items' => ['type' => 'string'], 'nullable' => true, 'description' => 'Docker Compose services that get this variable. Null or an empty list means all services. Only for Docker Compose resources.'],
                                    ],
                                ),
                            ],
                        ],
                    ),
                ),
            ],
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Environment variables updated.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'array',
                            items: new OA\Items(ref: '#/components/schemas/EnvironmentVariable')
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function create_bulk_envs(Request $request)
    {
        $teamId = getTeamIdFromToken();

        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();

        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('manageEnvironment', $application);
        if ($response = $this->archiveSiteEnvironmentVariablesResponse($application)) {
            return $response;
        }

        $bulk_data = $request->get('data');
        if (! $bulk_data) {
            return response()->json([
                'message' => 'Bulk data is required.',
            ], 400);
        }
        $bulk_data = collect($bulk_data)->map(function ($item) {
            $item = collect($item)->only(['key', 'value', 'is_preview', 'is_literal', 'is_multiline', 'is_shown_once', 'is_runtime', 'is_buildtime', 'comment', 'copy_value_to_preview', 'compose_services']);

            if ($item->has('key')) {
                $item->put('key', ValidationPatterns::normalizeEnvironmentVariableKey((string) $item->get('key')));
            }

            return $item;
        });
        foreach ($bulk_data as $item) {
            $validator = customApiValidator($item, [
                'key' => ValidationPatterns::environmentVariableKeyRules(),
                'value' => 'string|nullable',
                'is_preview' => 'boolean',
                'is_literal' => 'boolean',
                'is_multiline' => 'boolean',
                'is_shown_once' => 'boolean',
                'is_runtime' => 'boolean',
                'is_buildtime' => 'boolean',
                'comment' => 'string|nullable|max:256',
                'copy_value_to_preview' => 'boolean|nullable',
                ...composeServicesValidationRules($application),
            ]);
            if ($validator->fails()) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => $validator->errors(),
                ], 422);
            }
            $is_preview = (bool) ($item->get('is_preview') ?? false);
            $key = str($item->get('key'))->trim()->replace(' ', '_')->value;
            if ($item->has('value')) {
                $existing = ($is_preview ? $application->environment_variables_preview() : $application->environment_variables())
                    ->where('key', $key)
                    ->first();
                if ($existing && ($error = UpdateEnvironmentVariable::requiredValueError($existing, $item->get('value')))) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => ['value' => [$error]],
                    ], 422);
                }
            }
        }
        $returnedEnvs = DB::transaction(function () use ($application, $bulk_data): Collection {
            $returnedEnvs = collect();
            foreach ($bulk_data as $item) {
                $is_preview = $item->get('is_preview') ?? false;
                $is_literal = $item->get('is_literal') ?? false;
                $is_multi_line = $item->get('is_multiline') ?? false;
                $is_shown_once = $item->get('is_shown_once') ?? false;
                $key = str($item->get('key'))->trim()->replace(' ', '_')->value;
                $findVariable = fn () => ($is_preview ? $application->environment_variables_preview() : $application->environment_variables())
                    ->where('key', $key)
                    ->first();
                $env = $findVariable();
                if (! $env) {
                    $env = $application->environment_variables()->make([
                        'key' => $item->get('key'),
                        'value' => $item->get('value'),
                        'is_preview' => $is_preview,
                        'is_literal' => $is_literal,
                        'is_multiline' => $is_multi_line,
                        'is_shown_once' => $is_shown_once,
                        'is_runtime' => $item->get('is_runtime', true),
                        'is_buildtime' => $item->get('is_buildtime', true),
                        'comment' => $item->get('comment'),
                        'compose_services' => $item->get('compose_services'),
                        'resourceable_type' => get_class($application),
                        'resourceable_id' => $application->id,
                    ]);
                    if (! $is_preview) {
                        $env->copyValueToPreview = is_null($item->get('copy_value_to_preview'))
                            ? null
                            : (bool) $item->get('copy_value_to_preview');
                    }
                    try {
                        // In the transaction, a savepoint keeps a failed insert from stopping the rest of a PostgreSQL transaction.
                        EnvironmentVariable::query()->withSavepointIfNeeded(fn () => $env->save());
                        $returnedEnvs->push($this->removeSensitiveData($env));

                        continue;
                    } catch (UniqueConstraintViolationException) {
                        // Another request added the key after the check above, so update its variable.
                        $env = $findVariable();
                    }
                }
                if ($item->has('value')) {
                    $env->value = $item->get('value');
                }
                $env->fill($item->only(['is_literal', 'is_multiline', 'is_shown_once', 'is_runtime', 'is_buildtime', 'comment', 'compose_services'])->all());
                $env->save();
                $returnedEnvs->push($this->removeSensitiveData($env));
            }

            return $returnedEnvs;
        }, attempts: 3);

        auditLog('api.application.env_bulk_upserted', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'env_count' => $returnedEnvs->count(),
        ]);

        return response()->json($returnedEnvs)->setStatusCode(201);
    }

    #[OA\Post(
        summary: 'Create Env',
        description: 'Create env by application UUID.',
        path: '/applications/{uuid}/envs',
        operationId: 'create-env-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            description: 'Env created.',
            content: new OA\MediaType(
                mediaType: 'application/json',
                schema: new OA\Schema(
                    type: 'object',
                    properties: [
                        'key' => ['type' => 'string', 'description' => 'The key of the environment variable.'],
                        'value' => ['type' => 'string', 'description' => 'The value of the environment variable.'],
                        'is_preview' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is used in preview deployments.'],
                        'is_literal' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is a literal, nothing espaced.'],
                        'is_multiline' => ['type' => 'boolean', 'description' => 'The flag to indicate if the environment variable is multiline.'],
                        'is_shown_once' => ['type' => 'boolean', 'description' => 'If true, the saved value is hidden in the UI and API responses. A lock is permanent: false does not unlock a locked variable, but a new value can still replace the locked one. MCP never returns environment variable values.'],
                        'copy_value_to_preview' => ['type' => 'boolean', 'description' => 'Only for a new production variable of an application: false leaves its preview copy empty. True or not set uses the use_production_values_in_previews setting of the application, so it cannot copy the value when that setting is false.'],
                        'compose_services' => ['type' => 'array', 'items' => ['type' => 'string'], 'nullable' => true, 'description' => 'Docker Compose services that get this variable. Null or an empty list means all services. Only for Docker Compose resources.'],
                    ],
                ),
            ),
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Environment variable created.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'uuid' => ['type' => 'string', 'example' => 'nc0k04gk8g0cgsk440g0koko'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function create_env(Request $request)
    {
        $allowedFields = ['key', 'value', 'is_preview', 'is_literal', 'is_multiline', 'is_shown_once', 'is_runtime', 'is_buildtime', 'comment', 'copy_value_to_preview', 'compose_services'];
        $teamId = getTeamIdFromToken();

        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();

        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('manageEnvironment', $application);
        if ($response = $this->archiveSiteEnvironmentVariablesResponse($application)) {
            return $response;
        }

        if ($request->has('key')) {
            $request->merge(['key' => ValidationPatterns::normalizeEnvironmentVariableKey((string) $request->key)]);
        }

        $validator = customApiValidator($request->all(), [
            'key' => ValidationPatterns::environmentVariableKeyRules(),
            'value' => 'string|nullable',
            'is_preview' => 'boolean',
            'is_literal' => 'boolean',
            'is_multiline' => 'boolean',
            'is_shown_once' => 'boolean',
            'is_runtime' => 'boolean',
            'is_buildtime' => 'boolean',
            'comment' => 'string|nullable|max:256',
            'copy_value_to_preview' => 'boolean|nullable',
            ...composeServicesValidationRules($application),
        ]);

        $extraFields = array_diff(array_keys($request->all()), $allowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            if (! empty($extraFields)) {
                foreach ($extraFields as $field) {
                    $errors->add($field, 'This field is not allowed.');
                }
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }
        $is_preview = $request->is_preview ?? false;
        $key = str($request->key)->trim()->replace(' ', '_')->value;
        $existingVariables = $is_preview ? $application->environment_variables_preview : $application->environment_variables;

        if ($existingVariables->where('key', $key)->isNotEmpty()) {
            return environmentVariableExistsResponse();
        }

        $env = $application->environment_variables()->make([
            'key' => $request->key,
            'value' => $request->value,
            'is_preview' => $is_preview,
            'is_literal' => $request->is_literal ?? false,
            'is_multiline' => $request->is_multiline ?? false,
            'is_shown_once' => $request->is_shown_once ?? false,
            'is_runtime' => $request->is_runtime ?? true,
            'is_buildtime' => $request->is_buildtime ?? true,
            'comment' => $request->comment ?? null,
            'compose_services' => $request->compose_services,
            'resourceable_type' => get_class($application),
            'resourceable_id' => $application->id,
        ]);
        if (! $is_preview) {
            $env->copyValueToPreview = is_null($request->input('copy_value_to_preview'))
                ? null
                : $request->boolean('copy_value_to_preview');
        }
        try {
            $env->save();
        } catch (UniqueConstraintViolationException) {
            // Another request added the key after the check above.
            return environmentVariableExistsResponse();
        }

        auditLog('api.application.env_created', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'env_uuid' => $env->uuid,
            'env_key' => $env->key,
            'is_preview' => (bool) $is_preview,
        ]);

        return response()->json([
            'uuid' => $env->uuid,
        ])->setStatusCode(201);
    }

    #[OA\Delete(
        summary: 'Delete Env',
        description: 'Delete env by UUID.',
        path: '/applications/{uuid}/envs/{env_uuid}',
        operationId: 'delete-env-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
            new OA\Parameter(
                name: 'env_uuid',
                in: 'path',
                description: 'UUID of the environment variable.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Environment variable deleted.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Environment variable deleted.'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function delete_env_by_uuid(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();

        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('manageEnvironment', $application);
        if ($response = $this->archiveSiteEnvironmentVariablesResponse($application)) {
            return $response;
        }

        $found_env = EnvironmentVariable::where('uuid', $request->route('env_uuid'))
            ->where('resourceable_type', Application::class)
            ->where('resourceable_id', $application->id)
            ->first();
        if (! $found_env) {
            return response()->json([
                'message' => 'Environment variable not found.',
            ], 404);
        }
        $envKey = $found_env->key;
        $envUuid = $found_env->uuid;
        [$type, $message] = DeleteEnvironmentVariable::run($found_env, $application->type());
        if ($type === 'error') {
            return response()->json(['message' => $message], 422);
        }

        auditLog('api.application.env_deleted', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'env_uuid' => $envUuid,
            'env_key' => $envKey,
        ]);

        return response()->json([
            'message' => 'Environment variable deleted.',
        ]);
    }

    #[OA\Post(
        summary: 'Start',
        description: 'Start application.',
        path: '/applications/{uuid}/start',
        operationId: 'start-application-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
            new OA\Parameter(
                name: 'force',
                in: 'query',
                description: 'Force rebuild.',
                schema: new OA\Schema(
                    type: 'boolean',
                    default: false,
                )
            ),
            new OA\Parameter(
                name: 'instant_deploy',
                in: 'query',
                description: 'Instant deploy (skip queuing).',
                schema: new OA\Schema(
                    type: 'boolean',
                    default: false,
                )
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Start application.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Deployment request queued.', 'description' => 'Message.'],
                                'deployment_uuid' => ['type' => 'string', 'example' => 'doogksw', 'description' => 'UUID of the deployment.'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
            new OA\Response(response: 429, description: 'Deployment queue is full.'),
        ]
    )]
    public function action_deploy(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $force = $request->boolean('force', false);
        $instant_deploy = $request->boolean('instant_deploy', false);
        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('deploy', $application);

        $deployment_uuid = new_public_id();

        $result = queue_application_deployment(
            application: $application,
            deployment_uuid: $deployment_uuid,
            force_rebuild: $force,
            is_api: true,
            no_questions_asked: $instant_deploy
        );
        if ($result['status'] === 'queue_full') {
            return response()->json(['message' => $result['message']], 429);
        }
        if ($result['status'] === 'skipped') {
            return response()->json([
                'message' => $result['message'],
                'deployment_uuid' => $result['deployment_uuid'],
            ], 200);
        }

        auditLog('api.application.deployed', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
            'deployment_uuid' => $deployment_uuid,
            'force_rebuild' => $force,
            'instant_deploy' => $instant_deploy,
        ]);

        return response()->json(
            [
                'message' => 'Deployment request queued.',
                'deployment_uuid' => $deployment_uuid,
            ],
            200
        );
    }

    #[OA\Post(
        summary: 'Stop',
        description: 'Stop application.',
        path: '/applications/{uuid}/stop',
        operationId: 'stop-application-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
            new OA\Parameter(
                name: 'docker_cleanup',
                in: 'query',
                description: 'Run docker cleanup when the server disk usage is at or above its cleanup threshold. Skipped when a cleanup ran on the server in the last hour.',
                schema: new OA\Schema(
                    type: 'boolean',
                    default: true,
                )
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Stop application.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Application stopping request queued.'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function action_stop(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('deploy', $application);

        $dockerCleanup = $request->boolean('docker_cleanup', true);
        StopApplication::dispatch($application, false, $dockerCleanup);

        auditLog('api.application.stopped', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
            'docker_cleanup' => $dockerCleanup,
        ]);

        return response()->json(
            [
                'message' => 'Application stopping request queued.',
            ],
        );
    }

    #[OA\Post(
        summary: 'Restart',
        description: 'Restart application.',
        path: '/applications/{uuid}/restart',
        operationId: 'restart-application-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Restart application.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Restart request queued.'],
                                'deployment_uuid' => ['type' => 'string', 'example' => 'doogksw', 'description' => 'UUID of the deployment.'],
                            ]
                        )
                    ),
                ]
            ),

            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
            new OA\Response(response: 429, description: 'Deployment queue is full.'),
        ]
    )]
    public function action_restart(Request $request)
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('deploy', $application);

        $deployment_uuid = new_public_id();

        $result = queue_application_deployment(
            application: $application,
            deployment_uuid: $deployment_uuid,
            restart_only: true,
            is_api: true,
        );
        if ($result['status'] === 'queue_full') {
            return response()->json(['message' => $result['message']], 429);
        }
        if ($result['status'] === 'skipped') {
            return response()->json([
                'message' => $result['message'],
                'deployment_uuid' => $result['deployment_uuid'],
            ], 200);
        }

        auditLog('api.application.restarted', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
            'deployment_uuid' => $deployment_uuid,
        ]);

        return response()->json(
            [
                'message' => 'Restart request queued.',
                'deployment_uuid' => $deployment_uuid,
            ],
        );
    }

    #[OA\Post(
        summary: 'Move',
        description: 'Move application to another project/environment. This is a purely organizational change — running containers are not affected. Note: after moving, the application will pick up shared environment variables from the new environment on the next deployment.',
        path: '/applications/{uuid}/move',
        operationId: 'move-application-by-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        requestBody: new OA\RequestBody(
            description: 'Target environment to move the application to.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'environment_uuid' => ['type' => 'string', 'description' => 'UUID of the target environment.'],
                        ],
                        required: ['environment_uuid'],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 200,
                description: 'Application moved successfully.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Application moved successfully.'],
                                'uuid' => ['type' => 'string'],
                                'project_uuid' => ['type' => 'string'],
                                'environment_uuid' => ['type' => 'string'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
            new OA\Response(
                response: 422,
                ref: '#/components/responses/422',
            ),
        ]
    )]
    public function move_by_uuid(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('update', $application);

        return moveResourceToEnvironment($request, $application, 'Application', $teamId);
    }

    #[OA\Post(
        summary: 'Migrate to Server',
        description: 'Migrate an application to another destination/server owned by the authenticated team. Stops the application, optionally transfers persistent volume data when both servers are managed by Coolify, and updates database records. Redeploy after migration completes.',
        path: '/applications/{uuid}/migrate',
        operationId: 'migrate-application-by-uuid',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                required: ['destination_uuid'],
                properties: [
                    new OA\Property(property: 'destination_uuid', type: 'string', description: 'UUID of the target destination.'),
                    new OA\Property(property: 'migrate_volumes', type: 'boolean', default: true, description: 'Whether to transfer persistent volume data when migrating across servers.'),
                ]
            )
        ),
        responses: [
            new OA\Response(response: 200, description: 'Application migration started or completed.'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function migrate_by_uuid(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $uuid = $request->route('uuid');
        if (! $uuid) {
            return response()->json(['message' => 'UUID is required.'], 400);
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('update', $application);

        return migrateResourceToDestination($request, $application, 'Application', $teamId);
    }

    /**
     * Find a Git source of the team, or a system-wide one, by UUID.
     *
     * @template TSource of GithubApp|GiteaApp
     *
     * @param  class-string<TSource>  $sourceClass
     * @return TSource|null
     */
    private function teamSourceByUuid(string $sourceClass, string $uuid, int|string $teamId): GithubApp|GiteaApp|null
    {
        return $sourceClass::where('uuid', $uuid)
            ->where(fn ($query) => $query->where('team_id', $teamId)->orWhere('is_system_wide', true))
            ->first();
    }

    /**
     * Find a GitHub App of the team and check that it can read the repository.
     *
     * @return array{source: GithubApp, repository: string, repository_project_id: mixed}|JsonResponse
     */
    private function githubAppRepository(string $githubAppUuid, string $gitRepository, int|string $teamId): array|JsonResponse
    {
        $githubApp = $this->teamSourceByUuid(GithubApp::class, $githubAppUuid, $teamId);
        if (! $githubApp) {
            return response()->json(['message' => 'Github App not found.'], 404);
        }

        try {
            return app(LookupGitAppRepository::class)->github($githubApp, $gitRepository);
        } catch (\Throwable $e) {
            $e = GithubAppException::from($e) ?? $e;
            if (! $e instanceof \RuntimeException || $e instanceof QueryException) {
                throw $e;
            }

            return response()->json(['message' => $e->getMessage()], $e->getCode() ?: 400);
        }
    }

    private function gitSourceRepository(GithubApp|GitlabApp|GiteaApp|null $source, string $gitRepository): array|JsonResponse
    {
        if (! $source || ($source instanceof GiteaApp && ! $source->isConnected())) {
            return response()->json(['message' => 'Gitea App not found.'], 404);
        }

        try {
            return resolveGitSourceRepository($source, $gitRepository);
        } catch (\InvalidArgumentException $e) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['git_repository' => [$e->getMessage()]],
            ], 422);
        } catch (\RuntimeException $e) {
            return response()->json(['message' => $e->getMessage()], $e->getCode() === 404 ? 404 : 400);
        }
    }

    /** @param  array<string, string>  $errors */
    private function unsupportedProxyAccessResponse(array $errors): JsonResponse
    {
        return response()->json([
            'message' => 'Validation failed.',
            'errors' => array_map(fn (string $message): array => [$message], $errors),
        ], 422);
    }

    private function validateDataApplications(Request $request, Server $server, ?Application $application = null)
    {
        $teamId = getTeamIdFromToken();

        if ($request->hasAny(['http_basic_auth_username', 'is_http_basic_auth_enabled'])
            && $request->boolean('is_http_basic_auth_enabled', (bool) $application?->is_http_basic_auth_enabled)) {
            $username = $request->input('http_basic_auth_username', $application?->http_basic_auth_username);
            if (is_string($username) && ($error = caddyBasicAuthUsernameError($username, $server))) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['http_basic_auth_username' => [$error]],
                ], 422);
            }
        }

        if ($request->input('http_basic_auth_hash_algorithm') === HttpBasicAuthHashAlgorithm::ARGON2ID->value && ! $server->caddySupportsArgon2idBasicAuth()) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => [
                    'http_basic_auth_hash_algorithm' => ['Argon2id needs a server that runs the Caddy proxy, version 2.11 or newer.'],
                ],
            ], 422);
        }

        // Validate that each host binding (IP, port, protocol) of ports_mappings is unique
        if (is_string($request->ports_mappings)) {
            $hostBindings = [];
            foreach (explode(',', $request->ports_mappings) as $portMapping) {
                // The container port is after the last ":", an empty host port makes Docker pick a free port
                $hostBinding = preg_replace('#/(tcp|udp|sctp)#', '', substr($portMapping, 0, (int) strrpos($portMapping, ':')));
                if ($hostBinding === '' || str_ends_with($hostBinding, ':')) {
                    continue;
                }
                $protocol = preg_match('#/(udp|sctp)#', $portMapping, $matches) === 1 ? $matches[1] : 'tcp';
                if (in_array("{$hostBinding}/{$protocol}", $hostBindings, true)) {
                    return response()->json([
                        'message' => 'Validation failed.',
                        'errors' => [
                            'ports_mappings' => ['Each host IP, port, and protocol can only be used once.'],
                        ],
                    ], 422);
                }
                $hostBindings[] = "{$hostBinding}/{$protocol}";
            }
        }
        // Validate custom_labels
        if ($request->has('custom_labels')) {
            if (! isBase64Encoded($request->custom_labels)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'custom_labels' => ['The custom_labels should be base64 encoded.'],
                    ],
                ], 422);
            }
            $customLabels = decodeBase64EncodedLabels($request->custom_labels);
            if ($customLabels === null) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [
                        'custom_labels' => ['The custom_labels should be base64 encoded.'],
                    ],
                ], 422);
            }
            $request->offsetSet('custom_labels', base64_encode($customLabels));
        }
        if ($request->has('domains') && $server->isProxyShouldRun()) {
            $uuid = $request->route('uuid');
            $errors = ValidationPatterns::validateApplicationDomains($request->domains);
            if (count($errors) > 0) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => $errors,
                ], 422);
            }
            $normalizedDomains = ValidationPatterns::normalizeApplicationDomains($request->domains);
            $request->offsetSet('domains', $normalizedDomains);
            $urls = collect(ValidationPatterns::applicationDomainList($normalizedDomains));
            // Check for domain conflicts
            $result = checkIfDomainIsAlreadyUsedViaAPI($urls, $teamId, $uuid);
            if (isset($result['error'])) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['domains' => [$result['error']]],
                ], 422);
            }

            // If there are conflicts and force is not enabled, return warning
            if ($result['hasConflicts'] && ! $request->boolean('force_domain_override')) {
                return response()->json([
                    'message' => 'Domain conflicts detected. Use force_domain_override=true to proceed.',
                    'conflicts' => $result['conflicts'],
                    'warning' => 'Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.',
                ], 409);
            }
        }
    }

    #[OA\Get(
        summary: 'List Storages',
        description: 'List all persistent storages and file storages by application UUID.',
        path: '/applications/{uuid}/storages',
        operationId: 'list-storages-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'All storages by application UUID.',
                content: new OA\JsonContent(
                    properties: [
                        new OA\Property(property: 'persistent_storages', type: 'array', items: new OA\Items(type: 'object')),
                        new OA\Property(property: 'file_storages', type: 'array', items: new OA\Items(type: 'object')),
                    ],
                ),
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
        ]
    )]
    public function storages(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }
        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();

        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('view', $application);

        $persistentStorages = $application->persistentStorages->sortBy('id')->values();
        $fileStorages = $application->fileStorages->sortBy('id')->values();
        $fileStorages->each(fn (LocalFileVolume $storage) => $this->exposeFileStorageContentIfAllowed($storage));

        return response()->json([
            'persistent_storages' => $persistentStorages,
            'file_storages' => $fileStorages,
        ]);
    }

    #[OA\Patch(
        summary: 'Update Storage',
        description: 'Update a persistent storage or file storage by application UUID. Changed file content is saved right away and written to the server in the background, so a failed write does not change the response.',
        path: '/applications/{uuid}/storages',
        operationId: 'update-storage-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(
                    type: 'string',
                )
            ),
        ],
        requestBody: new OA\RequestBody(
            description: 'Storage updated. For read-only storages (from docker-compose or services), only is_preview_suffix_enabled can be updated.',
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['type'],
                        properties: [
                            'uuid' => ['type' => 'string', 'description' => 'The UUID of the storage (preferred).'],
                            'id' => ['type' => 'integer', 'description' => 'The ID of the storage (deprecated, use uuid instead).'],
                            'type' => ['type' => 'string', 'enum' => ['persistent', 'file'], 'description' => 'The type of storage: persistent or file.'],
                            'is_preview_suffix_enabled' => ['type' => 'boolean', 'description' => 'Whether to add -pr-N suffix for preview deployments.'],
                            'name' => ['type' => 'string', 'description' => 'The volume name (persistent only, not allowed for read-only storages).'],
                            'mount_path' => ['type' => 'string', 'description' => 'The container mount path (not allowed for read-only storages).'],
                            'content' => ['type' => 'string', 'nullable' => true, 'description' => 'The file content (file only, not allowed for read-only storages). Changing the content needs the deploy permission.'],
                        ],
                        additionalProperties: false,
                    ),
                ),
            ],
        ),
        responses: [
            new OA\Response(
                response: 200,
                description: 'Storage updated.',
                content: new OA\JsonContent(type: 'object'),
            ),
            new OA\Response(
                response: 401,
                ref: '#/components/responses/401',
            ),
            new OA\Response(
                response: 400,
                ref: '#/components/responses/400',
            ),
            new OA\Response(
                response: 404,
                ref: '#/components/responses/404',
            ),
            new OA\Response(
                response: 403,
                description: 'The token needs the deploy permission to change the content of a file outside the resource directory.',
            ),
            new OA\Response(
                response: 422,
                ref: '#/components/responses/422',
            ),
        ]
    )]
    public function update_storage(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();

        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();

        if (! $application) {
            return response()->json([
                'message' => 'Application not found.',
            ], 404);
        }

        $this->authorize('update', $application);

        $validator = customApiValidator($request->all(), [
            'uuid' => 'string',
            'id' => 'integer',
            'type' => 'required|string|in:persistent,file',
            'is_preview_suffix_enabled' => 'boolean',
            'name' => ['string', 'regex:'.ValidationPatterns::VOLUME_NAME_PATTERN],
            'mount_path' => $request->type === 'persistent' ? ValidationPatterns::volumeMountPathRules() : 'string',
            'content' => 'string|nullable',
        ], ValidationPatterns::volumeMountPathMessages());

        $allAllowedFields = ['uuid', 'id', 'type', 'is_preview_suffix_enabled', 'name', 'mount_path', 'content'];
        $extraFields = array_diff(array_keys($request->all()), $allAllowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            if (! empty($extraFields)) {
                foreach ($extraFields as $field) {
                    $errors->add($field, 'This field is not allowed.');
                }
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        $storageUuid = $request->input('uuid');
        $storageId = $request->input('id');

        if (! $storageUuid && ! $storageId) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['uuid' => ['Either uuid or id is required.']],
            ], 422);
        }

        $lookupField = $storageUuid ? 'uuid' : 'id';
        $lookupValue = $storageUuid ?? $storageId;

        if ($request->type === 'persistent') {
            $storage = $application->persistentStorages->where($lookupField, $lookupValue)->first();
        } else {
            $storage = $application->fileStorages->where($lookupField, $lookupValue)->first();
        }

        if (! $storage) {
            return response()->json([
                'message' => 'Storage not found.',
            ], 404);
        }

        $storage->setRelation('resource', $application);

        if ($storage instanceof LocalFileVolume && $storage->is_detached_from_compose) {
            return response()->json([
                'message' => 'This file storage is not in the Docker Compose file anymore and cannot be updated. You can delete it: its files on the server stay.',
            ], 422);
        }

        $isReadOnly = $storage->shouldBeReadOnlyInUI();
        $editableOnlyFields = ['name', 'mount_path', 'content'];
        $requestedEditableFields = array_intersect($editableOnlyFields, array_keys($request->all()));

        if ($isReadOnly && ! empty($requestedEditableFields)) {
            return response()->json([
                'message' => 'This storage is read-only (managed by docker-compose or service definition). Only is_preview_suffix_enabled can be updated.',
                'read_only_fields' => array_values($requestedEditableFields),
            ], 422);
        }

        // Reject fields that don't apply to the given storage type
        if (! $isReadOnly) {
            $typeSpecificInvalidFields = $request->type === 'persistent'
                ? array_intersect(['content'], array_keys($request->all()))
                : array_intersect(['name', 'host_path'], array_keys($request->all()));

            if (! empty($typeSpecificInvalidFields)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => collect($typeSpecificInvalidFields)
                        ->mapWithKeys(fn ($field) => [$field => "Field '{$field}' is not valid for type '{$request->type}'."]),
                ], 422);
            }
        }

        $fileMountPath = null;
        if (! $isReadOnly && $request->type === 'persistent' && $request->has('name') && $request->name !== $storage->name) {
            if ($reason = UpdatePersistentVolume::renameBlockedReason($storage)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['name' => [$reason]],
                ], 422);
            }
        }

        if (! $isReadOnly && $request->type === 'file' && $request->has('mount_path') && $request->mount_path !== $storage->mount_path) {
            try {
                $fileMountPath = validateFileMountPath((string) $request->mount_path, $storage->is_host_file ? 'host file destination path' : 'file storage path');
            } catch (\Throwable $e) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['mount_path' => [$e->getMessage()]],
                ], 422);
            }
        }

        if (! $isReadOnly && ($forbidden = $this->contentChangeForbiddenResponse($request, $storage))) {
            return $forbidden;
        }

        if (! $isReadOnly && $request->type === 'file' && $request->has('content') && $request->input('content') !== $storage->content) {
            $contentError = $storage->is_directory
                ? 'Directory mounts do not have file content.'
                : FileStorageMount::editBlockedReason($storage);
            if ($contentError) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['content' => [$contentError]],
                ], 422);
            }
        }

        // Always allowed
        if ($request->has('is_preview_suffix_enabled')) {
            $storage->is_preview_suffix_enabled = $request->is_preview_suffix_enabled;
        }

        // Only for editable storages
        if (! $isReadOnly) {
            if ($request->type === 'persistent') {
                if ($request->has('name')) {
                    $storage->name = $request->name;
                    if ($storage->hasDuplicateName()) {
                        return response()->json([
                            'message' => 'Validation failed.',
                            'errors' => ['name' => ['The name is in use by another storage of this resource.']],
                        ], 422);
                    }
                }
                if ($request->has('mount_path')) {
                    $storage->mount_path = $request->mount_path;
                }
            } else {
                if ($request->has('mount_path')) {
                    $storage->mount_path = $fileMountPath ?? $request->mount_path;
                }
                if ($request->has('content')) {
                    $storage->content = $request->content;
                }
            }
        }

        $storage->save();

        if ($storage instanceof LocalFileVolume && $storage->wasChanged('content')) {
            ServerStorageSaveJob::dispatch($storage);
        }

        auditLog('api.application.storage_updated', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'storage_uuid' => $storage->uuid ?? null,
            'storage_id' => $storage->id,
            'storage_type' => $request->type,
            'mount_path' => $storage->mount_path ?? null,
        ]);

        return response()->json($this->exposeFileStorageContentIfAllowed($storage));
    }

    #[OA\Post(
        summary: 'Create Storage',
        description: 'Create a persistent storage or file storage for an application.',
        path: '/applications/{uuid}/storages',
        operationId: 'create-storage-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(type: 'string')
            ),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        required: ['type', 'mount_path'],
                        properties: [
                            'type' => ['type' => 'string', 'enum' => ['persistent', 'file'], 'description' => 'The type of storage.'],
                            'name' => ['type' => 'string', 'description' => 'Volume name (persistent only, required for persistent).'],
                            'mount_path' => ['type' => 'string', 'description' => 'The container mount path.'],
                            'content' => ['type' => 'string', 'nullable' => true, 'description' => 'File content (file only, optional). Needs the deploy ability when set.'],
                            'is_directory' => ['type' => 'boolean', 'description' => 'Whether this is a directory mount (file only, default false).'],
                            'fs_path' => ['type' => 'string', 'description' => 'Host path. Required for directory mounts and host file mounts. Optional for file mounts with content (default: inside the resource directory). An absolute path can be anywhere on the host; a relative path is inside the resource directory. A directory or file mount outside the resource directory needs a token with the deploy permission. Coolify never deletes a path outside the resource directory.'],
                        ],
                        additionalProperties: false,
                    ),
                ),
            ],
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Storage created.',
                content: new OA\JsonContent(type: 'object'),
            ),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 403, description: 'The token needs the deploy permission for a mount outside the resource directory or for a file storage with content.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function create_storage(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('update', $application);

        $validator = customApiValidator($request->all(), [
            'type' => 'required|string|in:persistent,file',
            'name' => ['string', 'regex:'.ValidationPatterns::VOLUME_NAME_PATTERN],
            'mount_path' => $request->type === 'persistent' ? ['required', ...ValidationPatterns::volumeMountPathRules()] : 'required|string',
            'content' => 'string|nullable',
            'is_directory' => 'boolean',
            'is_host_file' => 'boolean',
            'fs_path' => 'string',
        ], ValidationPatterns::volumeMountPathMessages());

        $allAllowedFields = ['type', 'name', 'mount_path', 'content', 'is_directory', 'is_host_file', 'fs_path'];
        $extraFields = array_diff(array_keys($request->all()), $allAllowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            if (! empty($extraFields)) {
                foreach ($extraFields as $field) {
                    $errors->add($field, 'This field is not allowed.');
                }
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        if ($request->type === 'persistent') {
            if (! $request->name) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['name' => ['The name field is required for persistent storages.']],
                ], 422);
            }

            $typeSpecificInvalidFields = array_intersect(['content', 'is_directory', 'is_host_file', 'fs_path'], array_keys($request->all()));
            if (! empty($typeSpecificInvalidFields)) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => collect($typeSpecificInvalidFields)
                        ->mapWithKeys(fn ($field) => [$field => "Field '{$field}' is not valid for type 'persistent'."]),
                ], 422);
            }

            if ($application->build_pack === 'dockercompose') {
                return response()->json(['message' => LocalPersistentVolume::COMPOSE_VOLUME_MESSAGE], 422);
            }

            if ($reason = $application->persistentStorageUnavailableReason()) {
                return response()->json(['message' => $reason], 422);
            }

            $storage = new LocalPersistentVolume([
                'name' => $application->uuid.'-'.$request->name,
                'mount_path' => $request->mount_path,
                'resource_id' => $application->id,
                'resource_type' => $application->getMorphClass(),
            ]);
            if ($storage->hasDuplicateName()) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['name' => ['The name is in use by another storage of this resource.']],
                ], 422);
            }
            $storage->save();

            return response()->json($storage, 201);
        }

        // File storage
        $typeSpecificInvalidFields = array_intersect(['name', 'host_path'], array_keys($request->all()));
        if (! empty($typeSpecificInvalidFields)) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => collect($typeSpecificInvalidFields)
                    ->mapWithKeys(fn ($field) => [$field => "Field '{$field}' is not valid for type 'file'."]),
            ], 422);
        }

        $isDirectory = $request->boolean('is_directory', false);
        $isHostFile = $request->boolean('is_host_file', false);

        if ($isDirectory && $isHostFile) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['is_host_file' => ['Host file mounts cannot also be directory mounts.']],
            ], 422);
        }

        if ($isDirectory) {
            if (! $request->fs_path) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['fs_path' => ['The fs_path field is required for directory mounts.']],
                ], 422);
            }

            try {
                $fsPath = LocalFileVolume::resolveHostPath(application_configuration_dir().'/'.$application->uuid, $request->fs_path, 'storage source path');
                $mountPath = validateFileMountPath($request->mount_path, 'storage destination path');
                $forbidden = $this->outsideHostPathForbiddenResponse($request, new LocalFileVolume([
                    'fs_path' => $fsPath,
                    'is_directory' => true,
                    'resource_id' => $application->id,
                    'resource_type' => get_class($application),
                ]));
                if ($forbidden) {
                    return $forbidden;
                }
                LocalFileVolume::assertHostPathOnServer(application_configuration_dir().'/'.$application->uuid, $fsPath, $application->destination->server, isDirectory: true);
            } catch (\Throwable $e) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['fs_path' => [$e->getMessage()]],
                ], 422);
            }

            $storage = LocalFileVolume::create([
                'fs_path' => $fsPath,
                'mount_path' => $mountPath,
                'is_directory' => true,
                'resource_id' => $application->id,
                'resource_type' => get_class($application),
            ]);
        } elseif ($isHostFile) {
            if (! $request->fs_path) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['fs_path' => ['The fs_path field is required for host file mounts.']],
                ], 422);
            }

            if ($request->filled('content')) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['content' => ['Content is not valid for host file mounts.']],
                ], 422);
            }

            try {
                $fsPath = validateHostFileMountPath($request->fs_path, 'host file source path');
                $mountPath = validateFileMountPath($request->mount_path, 'host file destination path');
            } catch (\Throwable $e) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['mount_path' => [$e->getMessage()]],
                ], 422);
            }

            $storage = LocalFileVolume::create([
                'fs_path' => $fsPath,
                'mount_path' => $mountPath,
                'content' => null,
                'is_directory' => false,
                'is_host_file' => true,
                'resource_id' => $application->id,
                'resource_type' => get_class($application),
            ]);
        } else {
            try {
                $mountPath = validateFileMountPath($request->mount_path, 'file storage path');
            } catch (\Throwable $e) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => ['mount_path' => [$e->getMessage()]],
                ], 422);
            }

            try {
                if ($request->filled('fs_path')) {
                    $fsPath = LocalFileVolume::resolveHostPath(application_configuration_dir().'/'.$application->uuid, $request->fs_path, 'file storage source path');
                    $forbidden = $this->outsideHostPathForbiddenResponse($request, new LocalFileVolume([
                        'fs_path' => $fsPath,
                        'resource_id' => $application->id,
                        'resource_type' => get_class($application),
                    ]));
                    if ($forbidden) {
                        return $forbidden;
                    }
                    LocalFileVolume::assertHostPathOnServer(application_configuration_dir().'/'.$application->uuid, $fsPath, $application->destination->server, isDirectory: false);
                } else {
                    $fsPath = confineFileMountPath(application_configuration_dir().'/'.$application->uuid, $mountPath, 'file storage path');
                }
            } catch (\Throwable $e) {
                return response()->json([
                    'message' => 'Validation failed.',
                    'errors' => [$request->filled('fs_path') ? 'fs_path' : 'mount_path' => [$e->getMessage()]],
                ], 422);
            }

            if ($request->filled('content')) {
                $forbidden = $this->deployAbilityForbiddenResponse($request, 'Coolify writes the file content on the server immediately, so it needs a token with the deploy permission.');
                if ($forbidden) {
                    return $forbidden;
                }
            }

            $storage = LocalFileVolume::create([
                'fs_path' => $fsPath,
                'mount_path' => $mountPath,
                'content' => $request->content,
                'is_directory' => false,
                'resource_id' => $application->id,
                'resource_type' => get_class($application),
            ]);
        }

        auditLog('api.application.storage_created', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'storage_uuid' => $storage->uuid ?? null,
            'storage_id' => $storage->id,
            'storage_type' => $request->type,
            'mount_path' => $storage->mount_path,
        ]);

        return response()->json($this->exposeFileStorageContentIfAllowed($storage), 201);
    }

    #[OA\Delete(
        summary: 'Delete Storage',
        description: 'Delete a persistent storage or file storage by application UUID.',
        path: '/applications/{uuid}/storages/{storage_uuid}',
        operationId: 'delete-storage-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(type: 'string')
            ),
            new OA\Parameter(
                name: 'storage_uuid',
                in: 'path',
                description: 'UUID of the storage.',
                required: true,
                schema: new OA\Schema(type: 'string')
            ),
            new OA\Parameter(
                name: 'delete_files',
                in: 'query',
                description: 'Also delete the files of a file storage from the server. Set it to false to keep them. Files outside the resource directory, host files, and files that are not in the Compose file anymore always stay.',
                required: false,
                schema: new OA\Schema(type: 'boolean', default: true)
            ),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Storage deleted.', content: new OA\JsonContent(
                properties: [new OA\Property(property: 'message', type: 'string')],
            )),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function delete_storage(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('delete', $application);

        $storageUuid = $request->route('storage_uuid');

        $storage = $application->persistentStorages->where('uuid', $storageUuid)->first();
        if (! $storage) {
            $storage = $application->fileStorages->where('uuid', $storageUuid)->first();
        }

        if (! $storage) {
            return response()->json(['message' => 'Storage not found.'], 404);
        }

        if ($storage instanceof LocalPersistentVolume) {
            if ($reason = DeletePersistentVolume::blockedReason($application, $storage)) {
                return response()->json(['message' => $reason], 422);
            }
        } elseif ($storage->shouldBeReadOnlyInUI()) {
            return response()->json([
                'message' => 'This storage is read-only (managed by docker-compose or service definition) and cannot be deleted.',
            ], 422);
        }

        $storage->abortIfScheduledBackupsExist();

        $deleteFiles = $storage instanceof LocalFileVolume && FileStorageMount::canDeleteFromServer($storage) && $request->boolean('delete_files', true);
        if ($deleteFiles) {
            $storage->deleteStorageOnServer();
        }

        $storageType = $storage instanceof LocalFileVolume ? 'file' : 'persistent';
        $storageMountPath = $storage->mount_path ?? null;
        $storage->delete();

        auditLog('api.application.storage_deleted', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'storage_uuid' => $storageUuid,
            'storage_type' => $storageType,
            'mount_path' => $storageMountPath,
            'deleted_from_server' => $deleteFiles,
        ]);

        return response()->json(['message' => 'Storage deleted.']);
    }

    #[OA\Delete(
        summary: 'Delete Preview Deployment',
        description: 'Delete a preview deployment for a pull request. Cancels active deployments, stops containers, removes volumes/networks, and deletes the preview record. Needs a token with the write and deploy permissions.',
        path: '/applications/{uuid}/previews/{pull_request_id}',
        operationId: 'delete-preview-deployment-by-pull-request-id',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(type: 'string')
            ),
            new OA\Parameter(
                name: 'pull_request_id',
                in: 'path',
                description: 'Pull request ID of the preview to delete.',
                required: true,
                schema: new OA\Schema(type: 'integer')
            ),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Preview deletion queued.', content: new OA\JsonContent(
                properties: [new OA\Property(property: 'message', type: 'string')],
            )),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
            new OA\Response(response: 403, description: 'The token needs the write and deploy permissions.'),
        ]
    )]
    public function delete_preview_by_pull_request_id(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('delete', $application);

        $pullRequestIdRaw = $request->route('pull_request_id');
        if (! ctype_digit((string) $pullRequestIdRaw) || (int) $pullRequestIdRaw <= 0 || (int) $pullRequestIdRaw > 2147483647) {
            return response()->json(['message' => 'Invalid pull_request_id.'], 422);
        }
        $pullRequestId = (int) $pullRequestIdRaw;

        $preview = ApplicationPreview::where('application_id', $application->id)
            ->where('pull_request_id', $pullRequestId)
            ->first();

        if (! $preview) {
            return response()->json(['message' => 'Preview not found.'], 404);
        }

        $preview->delete();
        CleanupPreviewDeployment::run($application, $pullRequestId, $preview);

        auditLog('api.application.preview_deleted', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'pull_request_id' => $pullRequestId,
        ]);

        return response()->json(['message' => 'Preview deletion request queued.']);
    }

    #[OA\Get(
        summary: 'List Tags',
        description: 'List tags for an application by UUID.',
        path: '/applications/{uuid}/tags',
        operationId: 'list-tags-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(type: 'string')
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'List of tags.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'array',
                            items: new OA\Items(ref: '#/components/schemas/Tag')
                        )
                    ),
                ]
            ),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function tags(Request $request): JsonResponse
    {
        return $this->listTags($request);
    }

    #[OA\Post(
        summary: 'Create Tag',
        description: 'Add tag(s) to an application by UUID.',
        path: '/applications/{uuid}/tags',
        operationId: 'create-tag-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(type: 'string')
            ),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: [
                new OA\MediaType(
                    mediaType: 'application/json',
                    schema: new OA\Schema(
                        type: 'object',
                        properties: [
                            'tag_name' => ['type' => 'string', 'description' => 'The tag name (min 2 characters). Required if tag_names is not provided.'],
                            'tag_names' => [
                                'type' => 'array',
                                'items' => new OA\Items(type: 'string'),
                                'description' => 'Array of tag names (each min 2 characters). Required if tag_name is not provided.',
                            ],
                        ],
                    )
                ),
            ]
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Tags added successfully.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'array',
                            items: new OA\Items(ref: '#/components/schemas/Tag')
                        )
                    ),
                ]
            ),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
            new OA\Response(response: 403, description: 'The caller cannot update this resource or create a tag for this team.'),
        ]
    )]
    public function create_tag(Request $request): JsonResponse
    {
        return $this->createTag($request);
    }

    #[OA\Delete(
        summary: 'Delete Tag',
        description: 'Remove a tag from an application by UUID.',
        path: '/applications/{uuid}/tags/{tag_uuid}',
        operationId: 'delete-tag-by-application-uuid',
        security: [
            ['bearerAuth' => []],
        ],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(
                name: 'uuid',
                in: 'path',
                description: 'UUID of the application.',
                required: true,
                schema: new OA\Schema(type: 'string')
            ),
            new OA\Parameter(
                name: 'tag_uuid',
                in: 'path',
                description: 'UUID of the tag.',
                required: true,
                schema: new OA\Schema(type: 'string')
            ),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Tag removed.',
            ),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function delete_tag(Request $request): JsonResponse
    {
        return $this->deleteTag($request);
    }

    #[OA\Post(
        summary: 'Clone',
        description: 'Clone an application to a destination owned by the authenticated team.',
        path: '/applications/{uuid}/clone',
        operationId: 'clone-application-by-uuid',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                required: ['destination_uuid'],
                properties: [
                    new OA\Property(property: 'destination_uuid', type: 'string', description: 'UUID of the destination to clone into.'),
                    new OA\Property(property: 'name', type: 'string', nullable: true, description: 'Optional name for the cloned application.'),
                    new OA\Property(property: 'clone_volumes', type: 'boolean', default: false, description: 'Whether to clone volume data. Needs the deploy ability.'),
                ]
            )
        ),
        responses: [
            new OA\Response(
                response: 201,
                description: 'Application cloned.',
                content: new OA\JsonContent(
                    properties: [
                        new OA\Property(property: 'uuid', type: 'string'),
                        new OA\Property(property: 'message', type: 'string', example: 'Application cloned.'),
                    ]
                )
            ),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'The token needs the deploy ability to clone volume data.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function clone_by_uuid(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $validator = customApiValidator($request->all(), [
            'destination_uuid' => 'required|string',
            'name' => ValidationPatterns::nameRules(required: false),
            'clone_volumes' => 'boolean',
        ], ValidationPatterns::combinedMessages());
        $allowedFields = ['destination_uuid', 'name', 'clone_volumes'];
        $extraFields = array_diff(array_keys($request->all()), $allowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            foreach ($extraFields as $field) {
                $errors->add($field, 'This field is not allowed.');
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('update', $application);
        $this->authorize('create', [Application::class, $application->environment]);

        if ($request->boolean('clone_volumes') && $response = $this->deployAbilityForbiddenResponse($request, 'Cloning volume data stops and starts the source resource, so it needs a token with the deploy permission.')) {
            return $response;
        }

        $destination = StandaloneDocker::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->destination_uuid)->first()
            ?? SwarmDocker::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->destination_uuid)->first();

        if (! $destination || ! $destination->server?->canHostResources()) {
            return response()->json(['message' => 'Destination not found.'], 404);
        }
        $this->authorize('placeResource', $destination->server);

        try {
            foreach ($application->persistentStorages()->get() as $volume) {
                $volume->ensureCloneTargetIsAvailable($application->destination->server, $destination->server);
            }
        } catch (\RuntimeException $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        $overrides = ['uuid' => new_public_id()];
        if ($request->filled('name')) {
            $overrides['name'] = $request->string('name')->toString();
        }

        $newApplication = clone_application(
            $application,
            $destination,
            $overrides,
            $request->boolean('clone_volumes', false),
        );

        auditLog('api.application.cloned', [
            'team_id' => $teamId,
            'source_uuid' => $application->uuid,
            'application_uuid' => $newApplication->uuid,
            'application_name' => $newApplication->name,
            'destination_uuid' => $destination->uuid,
            'clone_volumes' => $request->boolean('clone_volumes', false),
        ]);

        return response()->json([
            'uuid' => $newApplication->uuid,
            'message' => 'Application cloned.',
        ], 201);
    }

    #[OA\Get(
        summary: 'List Rollback Images',
        description: 'List available Docker images for rolling back an application: images on the server (`local`) and, when a Docker registry image name is set, images of recent successful deployments in the registry (`registry`). Returns an empty list when the server is unavailable or remote inspection is not possible.',
        path: '/applications/{uuid}/rollback-images',
        operationId: 'list-application-rollback-images',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Rollback images.',
                content: new OA\JsonContent(
                    properties: [
                        new OA\Property(property: 'current', type: 'string', nullable: true),
                        new OA\Property(
                            property: 'images',
                            type: 'array',
                            items: new OA\Items(
                                type: 'object',
                                properties: [
                                    new OA\Property(property: 'tag', type: 'string'),
                                    new OA\Property(property: 'created_at', type: 'string'),
                                    new OA\Property(property: 'is_current', type: 'boolean'),
                                    new OA\Property(property: 'source', type: 'string', enum: ['local', 'registry']),
                                ]
                            )
                        ),
                    ]
                )
            ),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function rollback_images(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('view', $application);

        try {
            return response()->json(GetRollbackImages::run($application));
        } catch (\Throwable) {
            return response()->json(['current' => null, 'images' => []]);
        }
    }

    #[OA\Post(
        summary: 'Rollback',
        description: 'Queue a rollback deployment for an application to a previous image commit/tag.',
        path: '/applications/{uuid}/rollback',
        operationId: 'rollback-application-by-uuid',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                required: ['commit'],
                properties: [
                    new OA\Property(property: 'commit', type: 'string', description: 'Image tag / commit to roll back to. Must be a tag from the rollback images list or the commit of a successful production deployment.'),
                ]
            )
        ),
        responses: [
            new OA\Response(
                response: 200,
                description: 'Rollback deployment queued.',
                content: new OA\JsonContent(
                    properties: [
                        new OA\Property(property: 'message', type: 'string'),
                        new OA\Property(property: 'deployment_uuid', type: 'string'),
                    ]
                )
            ),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function rollback_by_uuid(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $validator = customApiValidator($request->all(), [
            'commit' => 'required|string',
        ]);
        $allowedFields = ['commit'];
        $extraFields = array_diff(array_keys($request->all()), $allowedFields);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            foreach ($extraFields as $field) {
                $errors->add($field, 'This field is not allowed.');
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('deploy', $application);

        try {
            $commit = validateGitRef($request->string('commit')->toString(), 'rollback commit');
        } catch (\Throwable $e) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['commit' => [$e->getMessage()]],
            ], 422);
        }

        if (! GetRollbackImages::allowsRollbackTo($application, $commit)) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['commit' => ['The commit is not a rollback image or a successful deployment of this application.']],
            ], 422);
        }

        $deployment_uuid = new_public_id();
        $result = queue_application_deployment(
            application: $application,
            deployment_uuid: $deployment_uuid,
            commit: $commit,
            rollback: true,
            force_rebuild: false,
            is_api: true,
        );

        if ($result['status'] === 'queue_full') {
            return response()->json(['message' => $result['message'] ?? 'Deployment queue full.'], 400);
        }

        if ($result['status'] === 'skipped') {
            return response()->json(['message' => $result['message']], 200);
        }

        return response()->json([
            'message' => 'Rollback deployment queued.',
            'deployment_uuid' => $deployment_uuid,
        ]);
    }

    #[OA\Get(
        summary: 'List Destinations',
        description: 'List primary and additional destinations for a standalone application.',
        path: '/applications/{uuid}/destinations',
        operationId: 'list-application-destinations',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Application destinations.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
        ]
    )]
    public function destinations(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('view', $application);

        $destinations = collect();
        $primary = $application->destination;
        if ($primary) {
            $destinations->push([
                'uuid' => $primary->uuid,
                'name' => $primary->name,
                'network' => $primary->network ?? null,
                'server_uuid' => $primary->server?->uuid,
                'server_id' => $primary->server_id,
                'is_primary' => true,
            ]);
        }

        foreach ($application->additional_networks as $network) {
            $destinations->push([
                'uuid' => $network->uuid,
                'name' => $network->name,
                'network' => $network->network ?? null,
                'server_uuid' => $network->server?->uuid,
                'server_id' => $network->pivot->server_id ?? $network->server_id,
                'is_primary' => false,
            ]);
        }

        return response()->json($destinations->values());
    }

    #[OA\Post(
        summary: 'Add Destination',
        description: 'Attach an additional standalone Docker destination to an application.',
        path: '/applications/{uuid}/destinations',
        operationId: 'add-application-destination',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
        ],
        requestBody: new OA\RequestBody(
            required: true,
            content: new OA\JsonContent(
                required: ['destination_uuid'],
                properties: [
                    new OA\Property(property: 'destination_uuid', type: 'string'),
                ]
            )
        ),
        responses: [
            new OA\Response(response: 201, description: 'Destination attached.'),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function add_destination(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $validator = customApiValidator($request->all(), [
            'destination_uuid' => 'required|string',
        ]);
        $extraFields = array_diff(array_keys($request->all()), ['destination_uuid']);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            foreach ($extraFields as $field) {
                $errors->add($field, 'This field is not allowed.');
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('update', $application);

        $destination = StandaloneDocker::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->destination_uuid)->first();
        if (! $destination || ! $destination->server?->canHostResources()) {
            return response()->json(['message' => 'Destination not found.'], 404);
        }
        $this->authorize('placeResource', $destination->server);

        if ($application->destination_id === $destination->id && $application->destination_type === $destination->getMorphClass()) {
            return response()->json(['message' => 'Destination is already the primary destination.'], 422);
        }

        if ($application->additional_networks()->where('standalone_dockers.id', $destination->id)->exists()) {
            return response()->json(['message' => 'Destination is already attached.'], 422);
        }

        if ($application->destination?->server_id === $destination->server_id) {
            return response()->json(['message' => 'Cannot attach a destination on the same server as the primary destination.'], 422);
        }

        if ($application->additional_servers?->pluck('id')->contains($destination->server_id)) {
            return response()->json(['message' => 'A destination on this server is already attached.'], 422);
        }

        if ($reason = $application->additionalServersUnavailableReason($destination->server)) {
            return response()->json(['message' => $reason], 422);
        }
        BuildServerAccess::authorizeAdditionalServer($application, $destination->server);

        $application->additional_networks()->attach($destination->id, ['server_id' => $destination->server_id]);

        auditLog('api.application.destination_added', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'destination_uuid' => $destination->uuid,
        ]);

        return response()->json([
            'message' => 'Destination attached.',
            'uuid' => $destination->uuid,
        ], 201);
    }

    #[OA\Delete(
        summary: 'Remove Destination',
        description: 'Stop the application on the server of an additional destination and detach the destination. Needs a token with the `delete` and `deploy` permissions. When the server does not respond, the destination is detached and `warnings` tells that the containers may still run.',
        path: '/applications/{uuid}/destinations/{destination_uuid}',
        operationId: 'remove-application-destination',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'destination_uuid', in: 'path', required: true, description: 'UUID of the destination.', schema: new OA\Schema(type: 'string')),
        ],
        responses: [
            new OA\Response(response: 200, description: 'Destination detached.'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 403, description: 'The token needs the deploy permission.'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function remove_destination(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('update', $application);

        if ($forbidden = $this->deployAbilityForbiddenResponse($request, 'Removing the destination stops the containers of the application on that server, so it needs a token with the deploy permission.')) {
            return $forbidden;
        }

        $destinationUuid = $request->route('destination_uuid');
        $destination = StandaloneDocker::ownedByCurrentTeamAPI($teamId)->where('uuid', $destinationUuid)->first();
        if (! $destination) {
            return response()->json(['message' => 'Destination not found.'], 404);
        }

        if ($application->destination_id === $destination->id && $application->destination_type === $destination->getMorphClass()) {
            return response()->json(['message' => 'Cannot remove the primary destination.'], 422);
        }

        $attached = $application->additional_networks()->where('standalone_dockers.id', $destination->id)->first();
        if (! $attached) {
            return response()->json(['message' => 'Destination not found.'], 404);
        }

        try {
            $notice = ResourceServerOperations::for($application)->remove($destination->id, (int) $attached->pivot->server_id);
        } catch (\RuntimeException $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        auditLog('api.application.destination_removed', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'destination_uuid' => $destination->uuid,
        ]);

        return response()->json([
            'message' => 'Destination detached.',
            'warnings' => $notice === null ? [] : [$notice[1]],
        ]);
    }

    #[OA\Post(
        summary: 'Deploy to Destination',
        description: 'Queue a deployment of the application to a single destination (primary or attached) without redeploying the other destinations.',
        path: '/applications/{uuid}/destinations/{destination_uuid}/deploy',
        operationId: 'deploy-application-destination',
        security: [['bearerAuth' => []]],
        tags: ['Applications'],
        parameters: [
            new OA\Parameter(name: 'uuid', in: 'path', required: true, description: 'UUID of the application.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'destination_uuid', in: 'path', required: true, description: 'UUID of the destination.', schema: new OA\Schema(type: 'string')),
            new OA\Parameter(name: 'force', in: 'query', description: 'Force rebuild.', schema: new OA\Schema(type: 'boolean', default: false)),
        ],
        responses: [
            new OA\Response(
                response: 200,
                description: 'Deployment queued.',
                content: [
                    new OA\MediaType(
                        mediaType: 'application/json',
                        schema: new OA\Schema(
                            type: 'object',
                            properties: [
                                'message' => ['type' => 'string', 'example' => 'Deployment request queued.', 'description' => 'Message.'],
                                'deployment_uuid' => ['type' => 'string', 'example' => 'doogksw', 'description' => 'UUID of the deployment.'],
                            ]
                        )
                    ),
                ]
            ),
            new OA\Response(response: 400, ref: '#/components/responses/400'),
            new OA\Response(response: 401, ref: '#/components/responses/401'),
            new OA\Response(response: 404, ref: '#/components/responses/404'),
            new OA\Response(response: 409, description: 'A deployment of this application is already queued or in progress on the server of this destination.'),
            new OA\Response(response: 422, ref: '#/components/responses/422'),
        ]
    )]
    public function deploy_destination(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $force = $request->boolean('force', false);

        $application = Application::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('uuid'))->first();
        if (! $application) {
            return response()->json(['message' => 'Application not found.'], 404);
        }

        $this->authorize('deploy', $application);

        $destination = StandaloneDocker::ownedByCurrentTeamAPI($teamId)->where('uuid', $request->route('destination_uuid'))->first();
        if (! $destination) {
            return response()->json(['message' => 'Destination not found.'], 404);
        }

        $isPrimary = $application->destination_id === $destination->id && $application->destination_type === $destination->getMorphClass();
        if (! $isPrimary && ! $application->additional_networks()->where('standalone_dockers.id', $destination->id)->exists()) {
            return response()->json(['message' => 'Destination is not attached to this application.'], 422);
        }

        if ($application->additional_servers()->exists() && str($application->docker_registry_image_name)->isEmpty()) {
            return response()->json(['message' => 'A Docker registry image is required to deploy to multiple destinations.'], 422);
        }

        if (! $destination->server?->canHostResources()) {
            return response()->json(['message' => 'The server of this destination cannot host resources.'], 422);
        }

        $deploymentUuid = new_public_id();

        $result = queue_application_deployment(
            application: $application,
            deployment_uuid: $deploymentUuid,
            force_rebuild: $force,
            is_api: true,
            no_questions_asked: true,
            server: $destination->server,
            destination: $destination,
            only_this_server: true,
            reject_if_server_busy: true,
        );

        if ($result['status'] === 'server_busy') {
            return response()->json(['message' => 'A deployment of this application is already queued or in progress on the server of this destination.'], 409);
        }

        if ($result['status'] === 'queue_full') {
            return response()->json(['message' => $result['message']], 400);
        }

        auditLog('api.application.destination_deployed', [
            'team_id' => $teamId,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
            'destination_uuid' => $destination->uuid,
            'deployment_uuid' => $deploymentUuid,
            'force_rebuild' => $force,
        ]);

        return response()->json([
            'message' => 'Deployment request queued.',
            'deployment_uuid' => $deploymentUuid,
        ]);
    }

    /**
     * @param  Collection<string, array{domain: ?string, redirect?: string}>  $domains
     * @param  array<string, int|string>|null  $existingOverrides
     * @return array{Collection<string, array{domain: ?string, redirect?: string}>, ?array<string, int>}
     */
    private function normalizeDockerComposeDomainPorts(Collection $domains, ?array $existingOverrides = null): array
    {
        $allDomains = $domains
            ->pluck('domain')
            ->filter()
            ->implode(',');
        $normalized = DomainPortOverrides::normalize($allDomains, $existingOverrides);

        $domains = $domains->map(function (array $entry): array {
            $entry['domain'] = collect(ValidationPatterns::applicationDomainList($entry['domain'] ?? null))
                ->map(fn (string $domain): string => DomainPortOverrides::withoutPort($domain))
                ->implode(',');

            return $entry;
        });

        return [$domains, $normalized['overrides']];
    }
}
