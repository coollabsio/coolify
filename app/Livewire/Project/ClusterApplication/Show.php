<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\Build\CancelNodeBuild;
use App\Actions\Node\Build\FetchNodeImage;
use App\Actions\Node\CreateMoveOperation;
use App\Actions\Node\CreateNodeVolume;
use App\Actions\Node\DeleteNodeVolumeCopy;
use App\Actions\Node\DeleteNodeVolumeData;
use App\Actions\Node\DeployNodeStack;
use App\Actions\Node\DeployNodeWorkload;
use App\Actions\Node\EditStackServiceVolumes;
use App\Actions\Node\ManageNodeVolumeBackups;
use App\Actions\Node\MoveNodeWorkload;
use App\Actions\Node\NotifyNodeReachability;
use App\Actions\Node\PublishNodeWorkloadPort;
use App\Actions\Node\QueueNodeWorkloadLifecycle;
use App\Actions\Node\ReadImageArchitectures;
use App\Actions\Node\RemoveNodePublishedPort;
use App\Actions\Node\RemoveNodeVolume;
use App\Actions\Node\RenameNodeWorkloadDnsName;
use App\Actions\Node\RollbackNodeWorkload;
use App\Actions\Node\RunNodeDeploymentCommand;
use App\Actions\Node\ScaleNodeWorkload;
use App\Actions\Node\SyncNodeStackCompose;
use App\Actions\Node\UpdateNodeWorkloadDomains;
use App\Actions\Node\UpdateNodeWorkloadProxyOptions;
use App\Actions\Node\UpdateNodeWorkloadResources;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Enums\NodeBuildStatus;
use App\Enums\NodeOperationStatus;
use App\Enums\NodeVolumeCopyState;
use App\Enums\NodeWorkloadAction;
use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\Environment;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeBuildLogLine;
use App\Models\NodeCluster;
use App\Models\NodeContainer;
use App\Models\NodeOperation;
use App\Models\NodePublishedPort;
use App\Models\NodeVolume;
use App\Models\NodeVolumeCopy;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadEvent;
use App\Models\Project;
use App\Models\RegistryCredential;
use App\Services\DockerImageParser;
use App\Support\CpuArchitecture;
use App\Support\DomainUrlParts;
use App\Support\NodeImages;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Attributes\On;
use Livewire\Component;
use RuntimeException;
use Throwable;

class Show extends Component
{
    use AuthorizesRequests;

    /** @var list<string> */
    public const SECTIONS = ['general', 'domains', 'ports', 'environment-variables', 'storage', 'advanced', 'healthcheck', 'resource-limits', 'deployments', 'deployment', 'build', 'logs', 'metrics', 'git-source', 'servers', 'previews', 'webhooks', 'backups', 'scheduled-tasks', 'terminal', 'files', 'tags', 'resource-operations', 'maintenance', 'danger'];

    /** @var list<string> */
    public const DEPLOYMENT_COMMAND_TYPES = NodeOperation::DEPLOYMENT_COMMAND_TYPES;

    public const DEPLOYMENTS_PER_PAGE = 10;

    #[Locked]
    public string $section = 'general';

    #[Locked]
    public ?string $deploymentUuid = null;

    #[Locked]
    public ?string $buildUuid = null;

    public int $deploymentPage = 1;

    public string $deploymentSearch = '';

    /** @var list<string> Selected filters, like v4: `status:success` or `server:<node uuid>`. */
    public array $deploymentFilters = [];

    public string $deploymentSort = 'newest';

    public Project $project;

    public Environment $environment;

    public NodeWorkload $workload;

    /** The first server of the application, or null when no server runs it. */
    public ?Node $node = null;

    public string $status = 'Unknown';

    /** Whether any server still has a container of this application, like v4 `container_present`. */
    public bool $containerPresent = false;

    public string $name = '';

    public ?string $description = null;

    /** The first label of `<name>.default.coolify.internal`, on the Domains page (General for a database). */
    public string $internalDnsName = '';

    public string $cpuLimit = '';

    public string $cpuReservation = '';

    public string $memoryLimitMb = '';

    public string $memoryReservationMb = '';

    public string $imageName = '';

    public string $imageTag = '';

    public string $startCommand = '';

    public string $baseDirectory = '';

    public string $dockerfileLocation = '';

    /** The folder that a Static application serves, relative to the base directory. */
    public string $publishDirectory = '';

    /** The v4 deployment settings of the Webhooks tab of a Git application. */
    public bool $isAutoDeployEnabled = true;

    public bool $isFailoverEnabled = true;

    /** Spread over the allowed servers first, then more than one on a server (decision 0042). */
    public int $replicas = 1;

    /** @var list<string> The servers that the user selected for the replicas. Empty: any allowed server. */
    public array $selectedServerUuids = [];

    /** Sticky sessions of the load balancer (decision 0051). */
    public bool $isStickySessionEnabled = false;

    public string $stickySessionCookieName = '';

    /** Seconds. Empty keeps the cookie until the browser closes. */
    public string $stickySessionMaxAge = '';

    /** Maintenance mode (decision 0052). */
    public bool $isMaintenanceEnabled = false;

    /** The custom maintenance page. Empty uses the default page of Sentinel. */
    public ?string $maintenancePage = null;

    public bool $isOutboundEnabled = true;

    public bool $isAutoCancelQueuedDeploymentsEnabled = true;

    public bool $isAutoCancelBuildingDeploymentsEnabled = false;

    /** The v4 watch paths of the Webhooks tab (decision 0033). */
    public string $watchPaths = '';

    /** The v4 Git options of the General page (decision 0033). */
    public bool $isGitSubmodulesEnabled = true;

    public bool $isGitLfsEnabled = true;

    public bool $isGitShallowCloneEnabled = true;

    /** The Dockerfile of an application without Git. */
    public string $dockerfile = '';

    public string $buildPack = '';

    /** The UUID of the registry credential, or empty for none. */
    public string $registryCredentialUuid = '';

    public string $dockerRegistryImageName = '';

    public string $dockerRegistryImageTag = '';

    /** @var array{scheme: string, host: string, port: string, path: string} */
    public array $newDomainParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public bool $showEditDomainModal = false;

    public bool $showInternalDnsModal = false;

    /** Host and path of the domain that the settings modal edits. */
    #[Locked]
    public ?array $editingRoute = null;

    /** @var array{scheme: string, host: string, port: string, path: string} */
    public array $editingDomainParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public string $editingIndexing = 'index';

    public string $editingRedirect = 'both';

    public bool $forceHttps = true;

    public bool $permanentRedirect = true;

    public string $newPortProtocol = 'tcp';

    public string $newPortContainerPort = '';

    /** Empty publishes the container port. */
    public string $newPortHostPort = '';

    /** One IPv4 address or CIDR on each line. Empty allows every source. */
    public string $newPortSources = '';

    public string $newVolumeName = '';

    public string $newVolumeMountPath = '';

    /** Uuid of the server to move the application from. */
    public string $moveSource = '';

    /** Uuid of the server to move the application to. */
    public string $moveTarget = '';

    /** The full image reference of a database, like the v4 database Image field. */
    public string $databaseImage = '';

    /** @var array<string, string> The credential variables of a database, keyed by variable name. Empty for users who cannot update it. */
    public array $databaseCredentials = [];

    /** @var list<string> Credential variables that are locked (shown once), so the page cannot show or change them. */
    #[Locked]
    public array $lockedDatabaseCredentials = [];

    public function mount(string $project_uuid, string $environment_uuid, string $workload_uuid, ?string $deployment_uuid = null, ?string $build_uuid = null): void
    {
        abort_unless(nodesInUse(), 404);
        $this->project = Project::query()->where('team_id', currentTeam()->id)->where('uuid', $project_uuid)->firstOrFail();
        $this->environment = $this->project->environments()->where('uuid', $environment_uuid)->firstOrFail();
        $this->workload = NodeWorkload::query()->where('team_id', currentTeam()->id)
            ->where('project_id', $this->project->id)->where('environment_id', $this->environment->id)
            ->where('uuid', $workload_uuid)->firstOrFail();
        $this->authorize('view', $this->workload);
        $this->section = $this->resolveSection(request()->route()?->getName());
        if ($this->section === 'deployment') {
            $this->deploymentUuid = $this->deploymentQuery()->where('uuid', $deployment_uuid)->firstOrFail()->uuid;
        }
        if ($this->section === 'build') {
            $this->buildUuid = $this->workload->builds()->where('uuid', $build_uuid)->firstOrFail()->uuid;
        }
        $this->loadData();
        $this->loadDetails();
        $this->loadResourceSettings();
        $this->loadConfiguration();
        $this->loadDomains();
        $this->resetNewDomain();
        // A database has no public domain (decision 0010).
        abort_if($this->section === 'domains' && $this->workload->isDatabase(), 404);
        // A database runs one replica, so it has nothing to scale.
        abort_if($this->section === 'servers' && $this->workload->isDatabase(), 404);
        // Only a Git application has previews, and a preview is not a webhook target (decision 0025).
        abort_if($this->section === 'previews' && ! $this->workload->canHavePreviews(), 404);
        abort_if($this->section === 'webhooks' && $this->workload->isPreview(), 404);
        // A preview or a service of a stack is cloned and moved with its application or stack.
        abort_if($this->section === 'resource-operations' && ($this->workload->isPreview() || $this->workload->node_stack_id !== null), 404);
        abort_if($this->section === 'git-source' && ! $this->workload->buildsFromGit(), 404);
        // Like the v4 Advanced page: the webhook deployment and Git settings of a Git application.
        abort_if($this->section === 'advanced' && ! $this->workload->canHavePreviews(), 404);
        // Maintenance mode is for an application, not a database, preview, or service of a stack (decision 0052).
        abort_if($this->section === 'maintenance' && ! $this->workload->supportsMaintenanceMode(), 404);
        $this->loadDatabase();
    }

    /**
     * Deploys the latest configuration on every server of the application and opens the
     * deployment log, like the v4 application heading.
     */
    public function deploy(): void
    {
        if ($this->workload->node_stack_id !== null) {
            $this->deployStack();

            return;
        }
        $operation = null;
        try {
            $this->authorize('deploy', $this->workload);
            if (! $this->ensureHasServer()) {
                return;
            }
            ['operation' => $operation, 'build' => $build, 'queued' => $queued] = DeployNodeWorkload::run($this->workload, auth()->user());
            if ($build !== null) {
                redirectRoute($this, 'project.cluster-application.build.show', [
                    'project_uuid' => $this->project->uuid,
                    'environment_uuid' => $this->environment->uuid,
                    'workload_uuid' => $this->workload->uuid,
                    'build_uuid' => $build->uuid,
                ]);

                return;
            }
        } catch (Throwable $exception) {
            handleError($exception, $this);
            $this->loadData();

            return;
        }
        if ($operation === null) {
            $this->dispatch('info', $queued ? 'Deployment queued. It starts after the running operation.' : 'This '.$this->workload->kindLabel().' already has an active operation.');
            $this->loadData();

            return;
        }

        redirectRoute($this, 'project.cluster-application.deployment.show', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'workload_uuid' => $this->workload->uuid,
            'deployment_uuid' => $operation->uuid,
        ]);
    }

    /**
     * Rolls back to the image of an earlier deployment of this application (decision 0017) and opens
     * its deployment log, or the log of the build when the image must be built again.
     */
    public function rollback(string $deploymentUuid): void
    {
        $this->authorize('deploy', $this->workload);
        $deployment = NodeOperation::query()
            ->where('node_workload_id', $this->workload->id)
            ->where('command_type', 'workload.deploy.v1')
            ->where('uuid', $deploymentUuid)
            ->whereNotNull('node_workload_revision_id')
            ->with('revision')
            ->firstOrFail();
        try {
            $rollback = RollbackNodeWorkload::run($this->workload, $deployment->revision, auth()->user(), $deployment);
        } catch (Throwable $exception) {
            handleError($exception, $this);
            $this->loadData();

            return;
        }
        $parameters = [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'workload_uuid' => $this->workload->uuid,
        ];
        if ($rollback['build'] !== null) {
            redirectRoute($this, 'project.cluster-application.build.show', [...$parameters, 'build_uuid' => $rollback['build']->uuid]);

            return;
        }
        if ($rollback['operation'] === null) {
            $this->dispatch('info', 'Rollback queued. It starts after the running operation.');
            $this->loadData();

            return;
        }
        redirectRoute($this, 'project.cluster-application.deployment.show', [...$parameters, 'deployment_uuid' => $rollback['operation']->uuid]);
    }

    /** Cancels a build of this application. The deployment page passes the build of the selected deployment. */
    public function cancelBuild(?string $buildUuid = null): void
    {
        $this->authorize('deploy', $this->workload);
        $build = $this->workload->builds()->where('uuid', $buildUuid ?? $this->buildUuid)->firstOrFail();
        CancelNodeBuild::run($build);
        $this->dispatch('success', 'Build cancelled.');
    }

    public function refresh(): void
    {
        $this->authorize('view', $this->workload);
        $this->loadData();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
    }

    public function saveResources(): void
    {
        $this->authorize('update', $this->workload);
        $this->resetErrorBag();
        try {
            $resources = UpdateNodeWorkloadResources::fromInput([
                'cpu_limit' => $this->cpuLimit,
                'cpu_reservation' => $this->cpuReservation,
                'memory_limit_mb' => $this->memoryLimitMb,
                'memory_reservation_mb' => $this->memoryReservationMb,
            ]);
        } catch (ValidationException $exception) {
            $fields = ['cpu_limit' => 'cpuLimit', 'cpu_reservation' => 'cpuReservation', 'memory_limit_mb' => 'memoryLimitMb', 'memory_reservation_mb' => 'memoryReservationMb'];
            foreach ($exception->errors() as $key => $messages) {
                $this->addError($fields[$key] ?? $key, $messages[0]);
            }

            return;
        }
        UpdateNodeWorkloadResources::run($this->workload, $resources);
        $this->loadData();
        $this->loadResourceSettings();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', 'Resource settings saved. Redeploy to apply them.');
    }

    /** Saves the webhook deployment settings, like the v4 Advanced > Deployment settings. */
    public function saveDeploymentSettings(): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->validate([
                'isAutoDeployEnabled' => ['boolean'],
                'isAutoCancelQueuedDeploymentsEnabled' => ['boolean'],
                'isAutoCancelBuildingDeploymentsEnabled' => ['boolean'],
            ]);
            UpdateNodeWorkloadSettings::make()->deploymentSettings($this->workload, $this->isAutoDeployEnabled, $this->isAutoCancelQueuedDeploymentsEnabled, $this->isAutoCancelBuildingDeploymentsEnabled);
            $this->dispatch('success', 'Deployment settings updated.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        } finally {
            $this->loadConfiguration();
        }
    }

    /** Adds or removes replicas (decision 0042). A new replica deploys the current revision. */
    public function saveReplicas(): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->authorize('deploy', $this->workload);
            $this->validate([
                'replicas' => ['required', 'integer', 'min:1', 'max:'.ScaleNodeWorkload::MAX_REPLICAS],
                'selectedServerUuids' => ['array'],
                'selectedServerUuids.*' => ['string'],
            ]);
            ScaleNodeWorkload::run($this->workload, $this->replicas, auth()->user(), array_values($this->selectedServerUuids));
            $this->dispatch('success', 'Replicas saved.');
        } catch (ValidationException $exception) {
            // The action names the API field; the page shows it under the server list.
            $errors = $exception->errors();
            if (isset($errors['selected_server_uuids'])) {
                $errors['selectedServerUuids'] = $errors['selected_server_uuids'];
                unset($errors['selected_server_uuids']);
            }

            throw ValidationException::withMessages($errors);
        } catch (Throwable $exception) {
            handleError($exception, $this);
        } finally {
            $this->workload->refresh();
            $this->loadConfiguration();
        }
    }

    /**
     * Saves the sticky sessions of the load balancer (decision 0051). The ingress servers apply
     * them without a redeploy, like the ingress options of the Domains page.
     */
    public function saveLoadBalancer(): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->resetErrorBag(['isStickySessionEnabled', 'stickySessionCookieName', 'stickySessionMaxAge']);
            $this->workload = UpdateNodeWorkloadProxyOptions::run($this->workload, [
                'is_sticky_session_enabled' => $this->isStickySessionEnabled,
                'sticky_session_cookie_name' => $this->stickySessionCookieName,
                'sticky_session_max_age' => trim($this->stickySessionMaxAge),
            ], auth()->user());
            $this->dispatch('success', 'Load balancer saved. Ingress servers apply it without a redeploy.');
        } catch (ValidationException $exception) {
            $fields = [
                'is_sticky_session_enabled' => 'isStickySessionEnabled',
                'sticky_session_cookie_name' => 'stickySessionCookieName',
                'sticky_session_max_age' => 'stickySessionMaxAge',
            ];
            foreach ($exception->errors() as $key => $messages) {
                $this->addError($fields[$key] ?? 'stickySessionCookieName', $messages[0]);
            }

            return;
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
        $this->loadConfiguration();
    }

    /**
     * Turns maintenance mode on or off (decision 0052). The ingress servers show the maintenance
     * page with status 503 without a redeploy, and the containers keep running.
     */
    public function toggleMaintenance(): void
    {
        $this->saveMaintenance(['is_maintenance_enabled' => ! $this->workload->is_maintenance_enabled],
            fn (): string => $this->workload->is_maintenance_enabled ? 'Maintenance mode enabled.' : 'Maintenance mode disabled.');
    }

    /** Saves the custom maintenance page (decision 0052). */
    public function saveMaintenancePage(): void
    {
        $this->saveMaintenance(['maintenance_page' => $this->maintenancePage], fn (): string => 'Maintenance page saved.');
    }

    /** Restores the default maintenance page of Sentinel (decision 0052). */
    public function resetMaintenancePage(): void
    {
        $this->saveMaintenance(['maintenance_page' => null], fn (): string => 'Default maintenance page restored.');
    }

    /**
     * @param  array{is_maintenance_enabled?: bool, maintenance_page?: ?string}  $input
     * @param  callable(): string  $message
     */
    private function saveMaintenance(array $input, callable $message): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->resetErrorBag(['isMaintenanceEnabled', 'maintenancePage']);
            $this->workload = UpdateNodeWorkloadProxyOptions::run($this->workload, $input, auth()->user());
            $this->dispatch('success', $message());
        } catch (ValidationException $exception) {
            foreach ($exception->errors() as $key => $messages) {
                $field = $key === 'maintenance_page' ? 'maintenancePage' : 'isMaintenanceEnabled';
                $this->addError($field, $messages[0]);
            }

            return;
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
        $this->isMaintenanceEnabled = (bool) $this->workload->is_maintenance_enabled;
        $this->maintenancePage = $this->workload->maintenance_page;
    }

    /** Saves the automatic failover setting (decision 0039). */
    public function saveFailover(): void
    {
        try {
            $this->authorize('update', $this->workload);
            UpdateNodeWorkloadSettings::make()->failover($this->workload, $this->isFailoverEnabled);
            $this->dispatch('success', 'Failover setting saved.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        } finally {
            $this->loadConfiguration();
        }
    }

    /** Saves whether the containers can open connections outside the cluster. */
    public function saveOutbound(): void
    {
        try {
            $this->authorize('update', $this->workload);
            UpdateNodeWorkloadSettings::make()->outbound($this->workload, $this->isOutboundEnabled, auth()->user());
            $this->dispatch('success', 'Outbound traffic setting saved. The cluster firewall applies it in a few seconds.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        } finally {
            $this->loadConfiguration();
        }
    }

    /** Saves the Git options, like the v4 Advanced > Git settings. */
    public function saveGitOptions(): void
    {
        try {
            $this->authorize('update', $this->workload);
            UpdateNodeWorkloadSettings::make()->gitOptions($this->workload, [
                'is_git_submodules_enabled' => $this->isGitSubmodulesEnabled,
                'is_git_lfs_enabled' => $this->isGitLfsEnabled,
                'is_git_shallow_clone_enabled' => $this->isGitShallowCloneEnabled,
            ]);
            $this->dispatch('success', 'Git settings saved. The next build uses them.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        } finally {
            $this->loadConfiguration();
        }
    }

    public function saveConfiguration(): void
    {
        $this->authorize('update', $this->workload);
        $this->resetErrorBag();
        if ($this->workload->buildsFromSource()) {
            $this->saveSourceConfiguration();

            return;
        }
        try {
            UpdateNodeWorkloadSettings::make()->image($this->workload, $this->imageName, $this->imageTag, $this->startCommand, $this->registryCredentialUuid, auth()->user());
        } catch (ValidationException $exception) {
            $this->addSettingsErrors($exception);

            return;
        }
        $this->loadData();
        $this->loadConfiguration();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', 'Configuration saved. Redeploy to apply it.');
    }

    public function addDomain(): void
    {
        $this->authorize('update', $this->workload);
        $routes = [...($this->workload->domain_routes ?? []), $this->routeFromParts($this->newDomainParts, false)];
        if ($this->persistDomains($routes, 'newDomainParts.host')) {
            $this->resetNewDomain();
            $this->dispatch('close-modal');
            $this->dispatch('success', 'Domain added. Ingress servers apply it without a redeploy.');
        }
    }

    /** Fills the domain field of the add form, or of the edit form when $forEdit is true. */
    public function generateDomain(bool $forEdit = false): void
    {
        $this->authorize('update', $this->workload);
        $field = $forEdit ? 'editingDomainParts' : 'newDomainParts';
        $suggestedDomain = $this->suggestedDomain();
        if ($suggestedDomain === null) {
            $this->addError("{$field}.host", 'Turn on ingress for a server of the cluster to generate a domain.');

            return;
        }
        $this->{$field}['host'] = $suggestedDomain;
        $this->{$field}['scheme'] = $this->node->cluster->generatedDomainScheme();
    }

    public function editDomain(string $host, string $path = ''): void
    {
        $this->authorize('update', $this->workload);
        $route = collect($this->workload->domain_routes ?? [])->first(fn (array $route): bool => $route['host'] === $host && $route['path'] === $path);
        if ($route === null) {
            return;
        }
        $this->resetErrorBag();
        $this->editingRoute = ['host' => $host, 'path' => $path];
        $this->editingDomainParts = ['scheme' => $route['scheme'], 'host' => $host, 'port' => (string) $route['port'], 'path' => $path];
        $this->editingIndexing = ($route['noindex'] ?? false) ? 'noindex' : 'index';
        $this->editingRedirect = $this->workload->www_redirect;
        $this->showEditDomainModal = true;
    }

    public function updateDomain(): void
    {
        $this->authorize('update', $this->workload);
        $routes = collect($this->workload->domain_routes ?? [])
            ->map(fn (array $route): array => $route['host'] === ($this->editingRoute['host'] ?? null) && $route['path'] === ($this->editingRoute['path'] ?? null)
                ? $this->routeFromParts($this->editingDomainParts, $this->editingIndexing === 'noindex')
                : $route)
            ->all();
        if ($this->persistDomains($routes, 'editingDomainParts.host', ['www_redirect' => $this->editingRedirect])) {
            $this->showEditDomainModal = false;
            $this->dispatch('success', 'Domain saved. Ingress servers apply it without a redeploy.');
        }
    }

    public function removeDomain(string $host, string $path = ''): void
    {
        $this->authorize('update', $this->workload);
        $routes = collect($this->workload->domain_routes ?? [])
            ->reject(fn (array $route): bool => $route['host'] === $host && $route['path'] === $path)
            ->values()
            ->all();
        if ($this->persistDomains($routes, 'newDomainParts.host')) {
            $this->dispatch('success', 'Domain removed.');
        }
    }

    public function updateForceHttps(): void
    {
        $this->authorize('update', $this->workload);
        if ($this->persistDomains($this->workload->domain_routes ?? [], 'forceHttps', ['force_https' => $this->forceHttps])) {
            $this->dispatch('success', 'Redirect saved. Ingress servers apply it without a redeploy.');
        }
    }

    public function updatePermanentRedirect(): void
    {
        $this->authorize('update', $this->workload);
        if ($this->persistDomains($this->workload->domain_routes ?? [], 'permanentRedirect', ['permanent_redirect' => $this->permanentRedirect])) {
            $this->dispatch('success', 'Redirect saved. Ingress servers apply it without a redeploy.');
        }
    }

    /**
     * A full URL pasted into the domain field fills the other fields, like in v4.
     *
     * @param  array{scheme?: string, host?: string, port?: string, path?: string}  $parts
     * @return array{scheme: string, host: string, port: string, path: string, noindex: bool}
     */
    private function routeFromParts(array $parts, bool $noindex): array
    {
        $host = trim((string) ($parts['host'] ?? ''));
        if (str_contains($host, '://')) {
            $url = DomainUrlParts::split($host);
            $parts = [
                'scheme' => $url['scheme'],
                'host' => $url['host'],
                'port' => $url['port'] !== '' ? $url['port'] : ($parts['port'] ?? ''),
                'path' => $url['path'] !== '' ? $url['path'] : ($parts['path'] ?? ''),
            ];
        }

        return [
            'scheme' => (string) ($parts['scheme'] ?? 'https'),
            'host' => (string) ($parts['host'] ?? ''),
            'port' => (string) ($parts['port'] ?? ''),
            'path' => (string) ($parts['path'] ?? ''),
            'noindex' => $noindex,
        ];
    }

    /**
     * Saves the full domain list and changed redirect settings. Validation errors go to the given field.
     *
     * @param  list<array<string, mixed>>  $routes
     * @param  array{www_redirect?: string, force_https?: bool, permanent_redirect?: bool}  $redirects
     */
    private function persistDomains(array $routes, string $errorField, array $redirects = []): bool
    {
        try {
            $previousRoutes = $this->workload->domain_routes ?? [];
            $this->workload = UpdateNodeWorkloadDomains::run($this->workload, $routes, auth()->user(), $redirects);
            SyncNodeStackCompose::make()->domainsChanged($this->workload, $previousRoutes, auth()->user());
        } catch (ValidationException $exception) {
            $this->addError($errorField, collect($exception->errors())->flatten()->first());
            $this->loadDomains();

            return false;
        }
        $this->loadData();
        $this->loadDomains();
        $this->dispatch('clusterDomainsChanged')->to(DomainDns::class);

        return true;
    }

    public function publishPort(): void
    {
        $this->authorize('update', $this->workload);
        try {
            $port = PublishNodeWorkloadPort::run($this->workload, [
                'protocol' => $this->newPortProtocol,
                'container_port' => $this->newPortContainerPort,
                'host_port' => $this->newPortHostPort,
                'source_cidrs' => $this->newPortSources,
            ], auth()->user());
        } catch (ValidationException $exception) {
            $fields = ['protocol' => 'newPortProtocol', 'container_port' => 'newPortContainerPort', 'host_port' => 'newPortHostPort', 'source_cidrs' => 'newPortSources'];
            foreach ($exception->errors() as $key => $messages) {
                $this->addError($fields[$key] ?? 'newPortHostPort', $messages[0]);
            }

            return;
        }
        $this->reset('newPortProtocol', 'newPortContainerPort', 'newPortHostPort', 'newPortSources');
        $this->dispatch('close-modal');
        $this->dispatch('success', 'Port '.PublishNodeWorkloadPort::label($port->spec()).' published. The servers of the cluster open it without a redeploy.');
    }

    public function removePublishedPort(string $portUuid): void
    {
        try {
            $this->authorize('update', $this->workload);
            RemoveNodePublishedPort::run($this->workload->publishedPorts()->where('uuid', $portUuid)->firstOrFail(), auth()->user());
            $this->dispatch('success', 'Port removed. The servers of the cluster close it without a redeploy.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function addVolume(): void
    {
        $this->authorize('update', $this->workload);
        $validated = $this->validate([
            'newVolumeName' => CreateNodeVolume::nameRules(),
            'newVolumeMountPath' => ['required', 'string', 'max:4096'],
        ], [
            'newVolumeName.regex' => 'Use letters, numbers, spaces, dots, dashes, and underscores.',
        ]);
        try {
            if ($this->workload->node_stack_id !== null) {
                EditStackServiceVolumes::add($this->workload, $validated['newVolumeName'], $validated['newVolumeMountPath'], auth()->user());
            } else {
                CreateNodeVolume::run($this->workload, $validated['newVolumeName'], $validated['newVolumeMountPath']);
            }
        } catch (ValidationException $exception) {
            foreach ($exception->errors() as $field => $messages) {
                $this->addError($field === 'newVolumeName' ? 'newVolumeName' : 'newVolumeMountPath', $messages[0]);
            }

            return;
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->newVolumeName = '';
        $this->newVolumeMountPath = '';
        $this->dispatch('close-modal');
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', $this->workload->node_stack_id !== null
            ? 'Volume added to the Compose file. Deploy the stack to mount it.'
            : 'Volume added. Redeploy the application to mount it.');
    }

    public function removeVolume(string $volumeUuid): void
    {
        try {
            $this->authorize('update', $this->workload);
            $volume = $this->findVolume($volumeUuid);
            $outcome = $this->workload->node_stack_id !== null && ! $this->workload->stack->hasGitSource()
                ? EditStackServiceVolumes::remove($this->workload, $volume, auth()->user())
                : RemoveNodeVolume::run($volume, $this->workload);
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
            $this->dispatch('success', $outcome === 'deleted'
                ? 'Volume removed.'
                : 'Volume removed from the configuration. Redeploy the application to unmount it. Its data stays until you delete it.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function deleteVolumeData(string $volumeUuid): void
    {
        try {
            $this->authorize('delete', $this->workload);
            DeleteNodeVolumeData::run($this->findVolume($volumeUuid));
            $this->dispatch('success', 'Volume data deleted.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function deleteVolumeCopy(string $copyUuid): void
    {
        try {
            $this->authorize('delete', $this->workload);
            $copy = NodeVolumeCopy::query()
                ->where('uuid', $copyUuid)
                ->where('state', NodeVolumeCopyState::RETAINED)
                ->whereHas('volume', fn (Builder $volume) => $volume
                    ->where(fn (Builder $query) => $query
                        ->where('node_workload_id', $this->workload->id)
                        ->orWhereHas('mounts', fn (Builder $mounts) => $mounts->where('node_workload_id', $this->workload->id)))
                    ->where('team_id', $this->workload->team_id))
                ->firstOrFail();
            DeleteNodeVolumeCopy::run($copy);
            $this->dispatch('success', 'Retained copy deleted.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    private function findVolume(string $volumeUuid): NodeVolume
    {
        return NodeVolume::query()
            ->where(fn (Builder $query) => $query
                ->where('node_workload_id', $this->workload->id)
                ->orWhereHas('mounts', fn (Builder $mounts) => $mounts->where('node_workload_id', $this->workload->id)))
            ->where('team_id', $this->workload->team_id)
            ->where('uuid', $volumeUuid)
            ->firstOrFail();
    }

    /**
     * @return array{volumes: list<array<string, mixed>>, retainedCopies: list<array<string, mixed>>, multipleServers: bool, stackFromGit: bool, fileMountCount: int, backupsUrl: string}
     */
    private function storageData(): array
    {
        $own = $this->workload->volumes()->with(['node', 'copies.node'])->get();
        // Stack volumes (decision 0024) show the path and mode of this service and the services that share them.
        $shared = $this->workload->stackVolumes()->with(['node', 'copies.node', 'mountingWorkloads' => fn ($workloads) => $workloads->withoutGlobalScopes()])->get()
            ->each(fn (NodeVolume $volume) => $volume->setAttribute('mount_path', $volume->pivot->mount_path));
        $volumes = $own->concat($shared)->sortBy([['mount_path', 'asc'], ['id', 'asc']])->values();
        $backups = ManageNodeVolumeBackups::schedulesOf($this->workload)->where('enabled', true)->get(['uuid', 'backupable_id'])->keyBy('backupable_id');
        $routeParameters = ['project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid, 'workload_uuid' => $this->workload->uuid];

        return [
            'volumes' => $volumes->map(fn (NodeVolume $volume): array => [
                'uuid' => $volume->uuid,
                // Volume backups go to S3 only (decision 0009).
                'backupUrl' => isset($backups[$volume->id])
                    ? route('project.cluster-application.backup.show', [...$routeParameters, 'backup_uuid' => $backups[$volume->id]->uuid])
                    : null,
                'name' => $volume->name,
                'mountPath' => $volume->mount_path,
                'server' => $volume->node?->name,
                'detached' => $volume->isDetached(),
                'status' => $volume->inventoryStatus($volume->node?->freshVolumeInventory()),
                'receiving' => $volume->copies->contains('state', NodeVolumeCopyState::RECEIVING),
                'readOnly' => $volume->isStackVolume() && (bool) $volume->pivot?->read_only,
                'sharedWith' => $volume->isStackVolume()
                    ? $volume->mountingWorkloads->reject(fn (NodeWorkload $workload): bool => $workload->is($this->workload))->pluck('stack_service')->values()->all()
                    : null,
            ])->values()->all(),
            'retainedCopies' => $volumes->flatMap(fn (NodeVolume $volume) => $volume->copies
                ->where('state', NodeVolumeCopyState::RETAINED)
                ->map(fn (NodeVolumeCopy $copy): array => [
                    'uuid' => $copy->uuid,
                    'volume' => $volume->name,
                    'mountPath' => $volume->mount_path,
                    'server' => $copy->node?->name,
                    'deleteAfter' => $copy->delete_after,
                ]))->values()->all(),
            // More than one replica, also on one server: a volume has one writer.
            'multipleServers' => $this->workload->nodes->count() > 1,
            'stackFromGit' => $this->workload->node_stack_id !== null && $this->workload->stack?->hasGitSource(),
            'fileMountCount' => count($this->workload->file_mounts ?? []) + count(EditStackServiceVolumes::files($this->workload)),
            'backupsUrl' => route('project.cluster-application.backups', $routeParameters),
        ];
    }

    /** FileMounts saved a change: show the new count on the Files tab. */
    #[On('fileMountsChanged')]
    public function refreshFileMounts(): void
    {
        $this->workload->refresh();
    }

    /** Changes the internal DNS name in the mesh. A new network revision applies it without a redeploy. */
    public function saveInternalDnsName(): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->resetErrorBag('internalDnsName');
            $changed = RenameNodeWorkloadDnsName::run($this->workload, $this->internalDnsName, auth()->user(), 'internalDnsName');
            $this->workload->refresh();
            $this->loadDetails();
            $this->showInternalDnsModal = false;
            $this->dispatch('success', $changed ? 'Internal DNS name updated. Update the applications that use the old name.' : 'The internal DNS name did not change.');
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function saveDetails(): void
    {
        $this->authorize('update', $this->workload);
        $this->resetErrorBag();
        UpdateNodeWorkloadSettings::make()->details($this->workload, $this->name, $this->description);
        $this->loadDetails();
        $this->dispatch('success', 'Application updated.');
    }

    /**
     * Saves the General page of a database, like the v4 database General page. Credentials are
     * environment variables, so the container gets new values at the next deployment.
     */
    public function saveDatabase(): void
    {
        $this->authorize('update', $this->workload);
        $this->resetErrorBag();
        $type = $this->workload->database_type;
        abort_if($type === null, 404);
        $credentials = collect($type->credentials())
            ->reject(fn (array $credential): bool => in_array($credential['key'], $this->lockedDatabaseCredentials, true))
            ->mapWithKeys(fn (array $credential): array => [$credential['key'] => $this->databaseCredentials[$credential['key']] ?? null])
            ->all();
        try {
            UpdateNodeWorkloadSettings::make()->database($this->workload, $this->name, $this->description, $this->databaseImage, $credentials);
        } catch (ValidationException $exception) {
            $this->addSettingsErrors($exception);

            return;
        }
        $this->loadData();
        $this->loadDetails();
        $this->loadDatabase();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', 'Database updated. Redeploy the database to apply the changes.');
    }

    /** A stack service deploys with its whole stack, like a v4 service application. */
    private function deployStack(): void
    {
        $stack = $this->workload->stack;
        try {
            $this->authorize('deploy', $stack);
            DeployNodeStack::run($stack, auth()->user());
        } catch (Throwable $exception) {
            handleError($exception, $this);

            return;
        }

        redirectRoute($this, 'project.cluster-stack.deployments', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'stack_uuid' => $stack->uuid,
        ]);
    }

    public function restart(): void
    {
        $this->queueLifecycle(NodeWorkloadAction::RESTART);
    }

    public function stop(): void
    {
        $this->queueLifecycle(NodeWorkloadAction::STOP);
    }

    /** Removes the exited container on every server. The application stays placed on its servers. */
    public function removeContainer(): void
    {
        $this->queueLifecycle(NodeWorkloadAction::REMOVE);
    }

    /** Moves the application from one of its servers to another server of the same cluster. */
    public function moveWorkload(): void
    {
        try {
            $this->authorize('update', $this->workload);
            $this->validate([
                'moveSource' => ['required', 'string'],
                'moveTarget' => ['required', 'string'],
            ]);
            ['operation' => $operation] = MoveNodeWorkload::run($this->workload, $this->moveSource, $this->moveTarget, auth()->user());
            $this->moveTarget = '';
            $this->dispatch('close-modal');
            // Like a deploy: open the log of the move.
            redirectRoute($this, 'project.cluster-application.deployment.show', [
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'workload_uuid' => $this->workload->uuid,
                'deployment_uuid' => $operation->uuid,
            ]);

            return;
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
        $this->loadData();
    }

    /**
     * Servers the application can move from and to. A source runs one replica of it: a server with
     * more needs a change of the replicas or the selection (decision 0042). Targets are servers of
     * the same cluster that run workloads and do not run this application yet.
     *
     * @return array{moveSourceOptions: list<array{value: string, label: string}>, moveTargetOptions: list<array{value: string, label: string, description: ?string, disabled: bool}>}
     */
    private function moveOptions(): array
    {
        $sources = $this->moveSources();
        $clusterIds = $this->workload->nodes->pluck('node_cluster_id')->filter()->unique()->values();
        $targets = $clusterIds->isEmpty() ? collect() : Node::query()
            ->where('team_id', $this->workload->team_id)
            ->whereIn('node_cluster_id', $clusterIds)
            ->whereKeyNot([...$this->workload->nodes->modelKeys(), ...$this->workload->unselectedNodeIds()])
            ->orderBy('name')
            ->get()
            ->filter(fn (Node $node): bool => $node->role->runsWorkloads() && Gate::allows('placeResource', $node));
        $architectures = $targets->isEmpty() ? null : ReadImageArchitectures::forWorkload($this->workload);

        return [
            'moveSourceOptions' => $sources->map(fn (Node $node): array => ['value' => $node->uuid, 'label' => $node->name])->all(),
            // A server of another CPU architecture is listed, but disabled with the reason (decision 0020).
            'moveTargetOptions' => $targets->map(fn (Node $node): array => CpuArchitecture::nodeOption($node, $architectures))->values()->all(),
            'moveRecovery' => $this->moveRecovery($sources->firstWhere('uuid', $this->moveSource) ?? $sources->first()),
            // The services that share stack volumes with this one move with it (decision 0024).
            'moveGroup' => $this->workload->volumeGroup()->slice(1)->pluck('stack_service')->filter()->values()->all(),
            'moveImage' => $this->moveImage($sources->firstWhere('uuid', $this->moveSource) ?? $sources->first(), $targets->firstWhere('uuid', $this->moveTarget) ?? $targets->first()),
        ];
    }

    /**
     * The servers that run exactly one replica of the application, by name.
     *
     * @return Collection<int, Node>
     */
    private function moveSources(): Collection
    {
        return $this->workload->nodes->groupBy('id')
            ->filter(fn (Collection $placements): bool => $placements->count() === 1)
            ->map(fn (Collection $placements): Node => $placements->first())
            ->sortBy('name')
            ->values();
    }

    /**
     * The servers of the replicas, each one time with the number of replicas that it runs, and one
     * row for each replica with its label: the server, with `#n` when the server runs more than one
     * (decision 0042).
     *
     * @return array{servers: Collection<int, Node>, serverReplicas: array<string, int>, placements: list<array{node: Node, instance: int, label: string}>}
     */
    private function placementData(): array
    {
        return [
            'servers' => $this->workload->nodes->unique('id')->sortBy('name')->values(),
            'serverReplicas' => $this->workload->nodes->countBy('uuid')->all(),
            'placements' => ScaleNodeWorkload::labelledPlacements($this->workload->nodes),
            'deployingReplicas' => $this->section === 'servers' ? $this->deployingReplicaCount() : 0,
        ];
    }

    /** The replicas with an unfinished deploy, for example a new replica after a scale up. */
    private function deployingReplicaCount(): int
    {
        return NodeOperation::query()
            ->where('node_workload_id', $this->workload->id)
            ->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES)
            ->whereIn('status', array_filter(NodeOperationStatus::cases(), fn (NodeOperationStatus $status): bool => $status->isActive()))
            ->get(['node_id', 'request'])
            ->unique(fn (NodeOperation $operation): string => $operation->node_id.'#'.$operation->instance())
            ->count();
    }

    /**
     * The servers that the user can select for the replicas: workload servers of the cluster. A
     * server of another CPU architecture, or where the user may not place resources, is disabled
     * unless it is selected already (decision 0042).
     *
     * @return list<array{uuid: string, name: string, ip: ?string, replicas: int, offline: bool, description: ?string, disabled: bool}>
     */
    private function replicaServerOptions(): array
    {
        $cluster = $this->workload->cluster();
        if ($cluster === null) {
            return [];
        }
        $architectures = ReadImageArchitectures::forWorkload($this->workload);
        $selected = $this->workload->selectedNodes()->pluck('nodes.id');
        $replicas = $this->workload->nodes()->pluck('nodes.id')->countBy();

        return $cluster->nodes()
            ->where('team_id', $this->workload->team_id)
            ->orderBy('name')
            ->get()
            ->filter(fn (Node $node): bool => $node->role->runsWorkloads())
            ->map(function (Node $node) use ($architectures, $selected, $replicas): array {
                $reason = CpuArchitecture::mismatch($node, $architectures)
                    ?? (! $selected->contains($node->id) && ! Gate::allows('placeResource', $node) ? 'You may not place resources on this server.' : null);

                return [
                    'uuid' => $node->uuid,
                    'name' => $node->name,
                    'ip' => $node->ip,
                    'replicas' => (int) ($replicas[$node->id] ?? 0),
                    'offline' => NotifyNodeReachability::isOffline($node),
                    'description' => $reason,
                    'disabled' => $reason !== null,
                ];
            })
            ->values()
            ->all();
    }

    /**
     * What a move does with a local image: the target copies it from the source server (decision
     * 0030), or the reason why it cannot. Null when the image is in a registry.
     *
     * @return array{error: ?string}|null
     */
    private function moveImage(?Node $source, ?Node $target): ?array
    {
        $revision = $this->workload->revisions()->latest('id')->first();
        if ($source === null || $target === null || $revision === null || ! NodeImages::isLocalImage($revision->image)) {
            return null;
        }

        return ['error' => FetchNodeImage::moveBlockedReason($source, $target, $revision, NotifyNodeReachability::isOffline($source))];
    }

    /**
     * A move from an offline server (decision 0014): the name of the server, and the reason why
     * the move is blocked. A workload with volume data waits for its server, because Coolify never
     * restores data from a backup. Null while the source is online.
     *
     * @return array{source: string, error: ?string}|null
     */
    private function moveRecovery(?Node $source): ?array
    {
        if ($source === null || ! NotifyNodeReachability::isOffline($source)) {
            return null;
        }
        try {
            CreateMoveOperation::ensureRecoverable($this->workload->volumeGroup(), $source);
            $error = null;
        } catch (RuntimeException $exception) {
            $error = $exception->getMessage();
        }

        return ['source' => $source->name, 'error' => $error];
    }

    /**
     * The log line of a copy from a peer (decision 0030), for example "The image was copied from
     * server node-1 in 2.8 s: 12 MB of 61 MB sent. The server had the other layers already."
     *
     * @param  array<string, mixed>  $result
     */
    public static function fetchedImageLine(array $result): string
    {
        $line = 'The image was copied from server '.data_get($result, 'fetched_image');
        $seconds = data_get($result, 'fetched_image_seconds');
        if (is_numeric($seconds)) {
            $line .= ' in '.rtrim(rtrim(number_format((float) $seconds, 1, '.', ''), '0'), '.').' s';
        }
        $size = (int) data_get($result, 'fetched_image_size', 0);
        $sent = (int) data_get($result, 'fetched_image_sent', 0);
        if ($size > 0 && $sent === 0) {
            return $line.'. The server had every layer already, so nothing was sent.';
        }
        if ($size > 0) {
            return $line.': '.formatBytes($sent).' of '.formatBytes($size).' sent.'
                .($sent < $size * 0.95 ? ' The server had the other layers already.' : '');
        }

        return $line.'.';
    }

    /**
     * The deployment log of an active deployment, for the "Deploying… View log" indicator.
     */
    public function getRunningDeploymentUrlProperty(): ?string
    {
        $uuid = $this->deploymentQuery()
            ->whereIn('status', [
                NodeOperationStatus::QUEUED,
                NodeOperationStatus::DISPATCHED,
                NodeOperationStatus::RUNNING,
                NodeOperationStatus::VERIFYING,
            ])
            ->latest('id')
            ->value('uuid');

        return $uuid === null ? null : route('project.cluster-application.deployment.show', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'workload_uuid' => $this->workload->uuid,
            'deployment_uuid' => $uuid,
        ]);
    }

    public function updatedDeploymentSearch(): void
    {
        $this->deploymentPage = 1;
    }

    public function toggleDeploymentFilter(string $filter): void
    {
        $this->deploymentFilters = in_array($filter, $this->deploymentFilters, true)
            ? array_values(array_diff($this->deploymentFilters, [$filter]))
            : [...$this->deploymentFilters, $filter];
        $this->deploymentPage = 1;
    }

    public function clearDeploymentFilters(): void
    {
        $this->deploymentFilters = [];
        $this->deploymentPage = 1;
    }

    public function setDeploymentSort(string $sort): void
    {
        $this->deploymentSort = $sort === 'oldest' ? 'oldest' : 'newest';
        $this->deploymentPage = 1;
    }

    /** @return array{status: list<array{value: string, label: string}>, server: list<array{value: string, label: string}>} */
    private function deploymentFilterOptions(): array
    {
        return [
            'status' => [
                ['value' => 'status:success', 'label' => 'Success'],
                ['value' => 'status:failed', 'label' => 'Failed'],
                ['value' => 'status:active', 'label' => 'In progress'],
                ['value' => 'status:other', 'label' => 'Cancelled or uncertain'],
            ],
            'server' => $this->workload->nodes
                ->unique('id')
                ->map(fn (Node $node): array => ['value' => 'server:'.$node->uuid, 'label' => $node->name])
                ->values()
                ->all(),
        ];
    }

    /**
     * Shows the log of a deployment, or of a build that deployed nothing, without a
     * page load, like the v4 deployment page.
     */
    public function selectDeployment(string $deploymentUuid): void
    {
        $routeParameters = [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'workload_uuid' => $this->workload->uuid,
        ];
        $uuid = $this->deploymentQuery()->where('uuid', $deploymentUuid)->value('uuid');
        if ($uuid !== null) {
            $this->section = 'deployment';
            $this->deploymentUuid = $uuid;
            $this->buildUuid = null;
            $url = route('project.cluster-application.deployment.show', [...$routeParameters, 'deployment_uuid' => $uuid]);
        } else {
            $uuid = $this->buildTimelineQuery()->where('uuid', $deploymentUuid)->value('uuid');
            if ($uuid === null) {
                return;
            }
            $this->section = 'build';
            $this->buildUuid = $uuid;
            $this->deploymentUuid = null;
            $url = route('project.cluster-application.build.show', [...$routeParameters, 'build_uuid' => $uuid]);
        }
        $this->js('history.replaceState(history.state, "", '.json_encode($url).')');
    }

    public function goToPage(int $page): void
    {
        $this->deploymentPage = max(1, $page);
    }

    public function previousPage(): void
    {
        $this->goToPage($this->deploymentPage - 1);
    }

    public function nextPage(): void
    {
        $this->goToPage($this->deploymentPage + 1);
    }

    private function queueLifecycle(NodeWorkloadAction $action): void
    {
        // A stack service restarts and stops with its whole stack, like a v4 service application.
        if ($this->workload->node_stack_id !== null && $action !== NodeWorkloadAction::REMOVE) {
            $this->queueStackLifecycle($action);

            return;
        }
        try {
            $this->authorize('deploy', $this->workload);
            if (! $this->ensureHasServer()) {
                return;
            }
            ['operations' => $operations, 'failures' => $failures] = QueueNodeWorkloadLifecycle::run($this->workload, $action, auth()->user());
            if ($operations !== []) {
                match ($action) {
                    NodeWorkloadAction::STOP => $this->dispatch('info', 'Gracefully stopping '.$this->workload->kindLabel().'.<br/>It could take a while depending on the '.$this->workload->kindLabel().'.'),
                    NodeWorkloadAction::REMOVE => $this->dispatch('info', 'Removing the '.$this->workload->kindLabel().' container.'),
                    default => $this->dispatch('success', str($action->value)->title().' command queued.'),
                };
            }
            if ($failures !== []) {
                $this->dispatch('error', 'Failed to '.$action->value.' the '.$this->workload->kindLabel().' on every server.', implode('<br>', array_map('e', $failures)));
            }
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
        $this->loadData();
    }

    private function queueStackLifecycle(NodeWorkloadAction $action): void
    {
        $stack = $this->workload->stack;
        try {
            $this->authorize('deploy', $stack);
            ['queued' => $queued, 'failures' => $failures] = QueueNodeWorkloadLifecycle::forStack($stack, $action, auth()->user());
            if ($queued) {
                $this->dispatch('success', str($action->value)->title()." of {$stack->name} queued.");
            }
            if ($failures !== []) {
                $this->dispatch('error', $queued ? 'Some services refused the '.$action->value.'.' : "No service accepted the {$action->value}.", implode('<br>', array_map('e', $failures)));
            }
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
        $this->loadData();
    }

    /** Shows an error toast and returns false when no server runs the application. */
    private function ensureHasServer(): bool
    {
        if ($this->workload->nodes()->exists()) {
            return true;
        }
        $this->dispatch('error', 'This '.$this->workload->kindLabel().' is not placed on any server.', 'Delete it from the Danger Zone and create it again on a cluster.');
        $this->loadData();

        return false;
    }

    /** The SSL settings changed the connection URL and the pending configuration (decision 0034). */
    #[On('databaseSslUpdated')]
    public function refreshAfterSslChange(): void
    {
        $this->workload->refresh();
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.show', [
            'image' => $this->workload->revisions->first()?->image,
            'internalHostname' => $this->workload->internal_dns_name
                ? $this->workload->internal_dns_name.'.default.coolify.internal'
                : null,
            'databaseUrl' => $this->section === 'general' ? $this->databaseInternalUrl($this->workload->internal_dns_name ? $this->workload->internal_dns_name.'.default.coolify.internal' : null) : null,
            ...($this->section === 'domains' ? $this->ingressData() : []),
            ...($this->section === 'storage' ? $this->storageData() : []),
            ...($this->section === 'ports' ? $this->publishedPortsData() : []),
            ...$this->moveOptions(),
            ...$this->placementData(),
            'replicaServerOptions' => $this->section === 'servers' ? $this->replicaServerOptions() : [],
            'stickySessionUnsupportedServers' => $this->section === 'servers' && ! $this->workload->isPreview() ? $this->stickySessionUnsupportedServers() : [],
            'maintenanceUnsupportedServers' => $this->section === 'maintenance' ? $this->maintenanceUnsupportedServers() : [],
            'imageArchitectureWarning' => ReadImageArchitectures::warning($this->workload),
            'containerSocketServers' => $this->workload->node_stack_id !== null && $this->workload->mountsContainerSocket() ? $this->workload->nodes->pluck('name')->unique()->sort()->values()->all() : null,
            'registryCredentialOptions' => $this->section === 'general' ? $this->registryCredentialOptions() : [],
            'deploymentHistory' => in_array($this->section, ['deployments', 'deployment', 'build'], true) ? $this->deploymentHistory() : null,
            'deploymentFilterOptions' => in_array($this->section, ['deployments', 'deployment', 'build'], true) ? $this->deploymentFilterOptions() : null,
            'selectedDeployment' => in_array($this->section, ['deployment', 'build'], true) ? $this->selectedDeployment() : null,
            'routeParameters' => [
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'workload_uuid' => $this->workload->uuid,
            ],
        ]);
    }

    /**
     * The servers of the clusters of this application without `ingress.sticky_sessions.v1`.
     *
     * @return list<string>
     */
    private function stickySessionUnsupportedServers(): array
    {
        return NodeCluster::query()->whereKey($this->workload->clusterIds())->get()
            ->flatMap(fn (NodeCluster $cluster): array => $cluster->nodesWithoutIngressStickySessions())
            ->unique()
            ->values()
            ->all();
    }

    /**
     * The servers of the clusters of this application without `ingress.maintenance.v1`.
     *
     * @return list<string>
     */
    private function maintenanceUnsupportedServers(): array
    {
        return NodeCluster::query()->whereKey($this->workload->clusterIds())->get()
            ->flatMap(fn (NodeCluster $cluster): array => $cluster->nodesWithoutIngressMaintenance())
            ->unique()
            ->values()
            ->all();
    }

    /** @return array{ingressAddresses: list<string>, ingressCluster: ?NodeCluster, ingressTls: bool, ingressRoutesV2: bool, domainCertificates: array<string, array<string, mixed>>, suggestedDomain: ?string} */
    private function ingressData(): array
    {
        $ingressAddresses = $this->ingressAddresses();

        return [
            'ingressAddresses' => $ingressAddresses,
            'ingressCluster' => $this->node?->cluster,
            'ingressTls' => (bool) $this->node?->cluster?->supportsIngressTls(),
            'ingressRoutesV2' => $this->node?->cluster === null || $this->node->cluster->supportsIngressRoutesV2(),
            'domainCertificates' => $this->workload->domainCertificates(),
            'suggestedDomain' => $this->suggestedDomain(),
        ];
    }

    /**
     * The published ports, and the servers whose addresses serve them: every server of the cluster.
     *
     * @return array{publishedPorts: list<array{uuid: string, label: string, protocol: string, hostPort: int, containerPort: int, sources: list<string>}>, publishedPortServers: list<array{name: string, ip: string, runsApplication: bool}>, publishedPortsSupported: bool, outboundBlockingSupported: bool}
     */
    private function publishedPortsData(): array
    {
        $cluster = $this->workload->cluster();
        $placements = $this->workload->nodes->pluck('id')->all();

        return [
            'publishedPorts' => $this->workload->publishedPorts()->get()->map(fn (NodePublishedPort $port): array => [
                'uuid' => $port->uuid,
                'label' => PublishNodeWorkloadPort::label($port->spec()),
                'protocol' => strtoupper($port->protocol),
                'hostPort' => $port->host_port,
                'containerPort' => $port->container_port,
                'sources' => array_values($port->source_cidrs ?? []),
            ])->all(),
            'publishedPortServers' => $cluster === null ? [] : $cluster->nodes()
                ->where('team_id', $this->workload->team_id)
                ->orderBy('name')
                ->get()
                ->filter(fn (Node $node): bool => filter_var($node->ip, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4) !== false)
                ->map(fn (Node $node): array => ['name' => $node->name, 'ip' => $node->ip, 'runsApplication' => in_array($node->id, $placements, true)])
                ->values()
                ->all(),
            'publishedPortsSupported' => $cluster?->supportsPublishedPorts() ?? false,
            'outboundBlockingSupported' => $cluster?->supportsOutboundBlocking() ?? false,
        ];
    }

    /** @return list<string> */
    private function ingressAddresses(): array
    {
        $cluster = $this->node?->cluster;

        return $cluster === null ? [] : Node::query()
            ->where('team_id', $this->workload->team_id)
            ->where('node_cluster_id', $cluster->id)
            ->where('is_ingress', true)
            ->orderBy('name')
            ->pluck('ip')
            ->filter()
            ->values()
            ->all();
    }

    /** A generated domain for this application, like the generated domains of v4 (NodeCluster::generatedDomainBase()). */
    private function suggestedDomain(): ?string
    {
        $base = $this->node?->cluster?->generatedDomainBase();

        return $base === null ? null : $this->workload->uuid.'.'.$base;
    }

    /**
     * One timeline of deployments and builds. A deployment of a built image shows the
     * commit of its build; a build is a row of its own only while no deployment uses
     * its image (it failed, was cancelled, still runs, or had no server).
     *
     * @return array{rows: list<array<string, mixed>>, total: int, currentPage: int, lastPage: int, from: int, to: int}
     */
    private function deploymentHistory(): array
    {
        $deployments = $this->deploymentQuery()->toBase()->select(['id', 'created_at'])->selectRaw("'deployment' as kind");
        $builds = $this->buildTimelineQuery()->toBase()->select(['id', 'created_at'])->selectRaw("'build' as kind");
        $events = $this->eventTimelineQuery()->toBase()->select(['id', 'observed_at as created_at'])->selectRaw("'event' as kind");
        $timeline = fn () => $deployments->newQuery()->fromSub($deployments->clone()->unionAll($builds)->unionAll($events), 'timeline');

        $total = $timeline()->count();
        $lastPage = max(1, (int) ceil($total / self::DEPLOYMENTS_PER_PAGE));
        $this->deploymentPage = min(max(1, $this->deploymentPage), $lastPage);
        $skip = ($this->deploymentPage - 1) * self::DEPLOYMENTS_PER_PAGE;
        $direction = $this->deploymentSort === 'oldest' ? 'asc' : 'desc';
        $page = $timeline()
            ->orderBy('created_at', $direction)
            ->orderBy('kind', $direction)
            ->orderBy('id', $direction)
            ->skip($skip)
            ->take(self::DEPLOYMENTS_PER_PAGE)
            ->get();
        $operations = NodeOperation::query()->with(['node', 'revision.build'])
            ->findMany($page->where('kind', 'deployment')->pluck('id'))->keyBy('id');
        $buildRows = NodeBuild::query()
            ->findMany($page->where('kind', 'build')->pluck('id'))->keyBy('id');
        $eventRows = NodeWorkloadEvent::query()->with(['node', 'revision'])
            ->findMany($page->where('kind', 'event')->pluck('id'))->keyBy('id');
        $runningImages = RollbackNodeWorkload::runningImages($this->workload);
        $rows = $page
            ->map(fn (object $row): array => match ($row->kind) {
                'build' => $this->buildTimelineRow($buildRows[$row->id]),
                'event' => $this->eventTimelineRow($eventRows[$row->id]),
                default => $this->deploymentTimelineRow($operations[$row->id], $runningImages),
            })
            ->values()
            ->all();

        return [
            'rows' => $rows,
            'total' => $total,
            'currentPage' => $this->deploymentPage,
            'lastPage' => $lastPage,
            'from' => $total === 0 ? 0 : $skip + 1,
            'to' => min($skip + count($rows), $total),
        ];
    }

    /**
     * The deploy that the log viewer shows: a deployment with the build that made its
     * image, or a build that has deployed nothing (yet). On the build page of a build
     * that deployed, the view follows its deployment.
     *
     * @return array{uuid: string, status: string, statusType: string, isActive: bool, duration: ?string, build: ?array<string, mixed>, deployStarted: bool, deployOpen: bool, deployNote: ?string, lines: list<array{timestamp: string, line: string, stderr: bool}>}
     */
    private function selectedDeployment(): array
    {
        if ($this->section === 'build') {
            $build = $this->workload->builds()->where('uuid', $this->buildUuid)->firstOrFail();
            $operation = $build->node_workload_revision_id === null ? null : NodeOperation::query()
                ->with(['node', 'revision'])
                ->where('node_workload_id', $this->workload->id)
                ->whereIn('command_type', self::DEPLOYMENT_COMMAND_TYPES)
                ->where('node_workload_revision_id', $build->node_workload_revision_id)
                ->latest('id')
                ->first();
        } else {
            // The deploy on the target of a move has no row of its own: its link shows the move.
            $moveUuid = NodeOperation::query()
                ->where('node_workload_id', $this->workload->id)
                ->where('command_type', 'workload.move.v1')
                ->where('result->deployment_operation_uuid', $this->deploymentUuid)
                ->value('uuid');
            $operation = $this->deploymentQuery()
                ->with(['node', 'revision.build'])
                ->where('uuid', $moveUuid ?? $this->deploymentUuid)
                ->firstOrFail();
            $build = $operation->revision?->build;
        }

        return [
            'uuid' => $operation?->uuid ?? $build->uuid,
            'build' => $build ? [
                'uuid' => $build->uuid,
                'status' => $build->status->deploymentLabel(),
                'statusType' => $build->status->badgeType(),
                'isActive' => ! $build->status->isFinal(),
                // Only the current step is open: the build until its deploy starts.
                'open' => $operation === null,
                'duration' => $build->started_at && $build->finished_at ? calculateDuration($build->started_at, $build->finished_at) : null,
                'lines' => $this->buildLogLines($build),
            ] : null,
            'status' => $operation ? $operation->deploymentStatusLabel() : $build->status->deploymentLabel(),
            // The Deploy step shows the status of the operation itself, also while it waits in the queue.
            'deployStatus' => $operation?->status->label(),
            'statusType' => $operation?->status->badgeType() ?? $build->status->badgeType(),
            'isActive' => $operation ? $operation->status->isActive() : ! $build->status->isFinal(),
            'duration' => match (true) {
                $operation === null => null,
                $operation->completed_at !== null => calculateDuration($operation->created_at, $operation->completed_at),
                $operation->status->isActive() => calculateDuration($operation->created_at, now()),
                default => null,
            },
            // Without an operation the deploy never started: its step shows no status, only the note.
            'deployStarted' => $operation !== null,
            'deployOpen' => $operation !== null || $build === null,
            'deployNote' => $operation ? null : match ($build->status) {
                NodeBuildStatus::QUEUED, NodeBuildStatus::RUNNING => 'The deploy starts when the build succeeds.',
                NodeBuildStatus::FAILED => 'The deploy did not start because the build failed.',
                NodeBuildStatus::CANCELLED => 'The deploy did not start because the build was cancelled.',
                NodeBuildStatus::SUCCEEDED => 'Nothing was deployed. The application has no server.',
            },
            'lines' => $operation ? $this->deploymentLogLines($operation) : [],
        ];
    }

    /**
     * The build log like the v4 deployment log: error lines of the builder and BuildKit are red, and a failed
     * build ends with its reason.
     *
     * @return list<array{timestamp: string, line: string, stderr: bool}>
     */
    private function buildLogLines(NodeBuild $build): array
    {
        $lines = $build->logLines()->orderBy('id')->get()
            ->map(fn (NodeBuildLogLine $line): array => [
                'timestamp' => $line->logged_at->format('Y-M-d H:i:s'),
                'line' => $line->line,
                'stderr' => preg_match('/^(error: |#\d+ ERROR: | ERRO )/', $line->line) === 1,
            ])->all();
        if ($build->status === NodeBuildStatus::FAILED && filled($build->error)) {
            $lines[] = [
                'timestamp' => ($build->finished_at ?? $build->updated_at)->format('Y-M-d H:i:s'),
                'line' => 'Build failed: '.$build->error,
                'stderr' => true,
            ];
        }

        return $lines;
    }

    /**
     * Operations do not store raw command output, so the log is built from the
     * recorded lifecycle timestamps, the Sentinel verification, and the error.
     *
     * @return list<array{timestamp: string, line: string, stderr: bool}>
     */
    /**
     * @param  bool  $nested  The lines of the target deploy inside a move log: without the lines that the move
     *                        shows itself (queue, revision, end status, error).
     */
    /**
     * A status event of Sentinel as a log line for the user. The reason texts come from the
     * Sentinel binary; known ones get plain wording, others lose their "Sentinel" subject. Null
     * for an event that repeats what the line before it said.
     */
    public static function sentinelEventLine(string $status, string $reason, bool $hasHealthCheck): ?string
    {
        $healthy = $hasHealthCheck ? 'healthy' : 'running';
        $known = [
            'Sentinel deploys the revision.' => 'Deploying the new version.',
            'Sentinel started the new container and waits until it is healthy.' => $hasHealthCheck
                ? 'Started the new container. Waiting until it is healthy.'
                : 'Started the new container. Waiting until it keeps running, because no health check is set.',
            'Sentinel waits until the new container is healthy.' => null,
            'Sentinel started the container.' => 'Started the container.',
            'Sentinel started the container again, and it runs.' => 'Started the container again. It is running.',
            'Sentinel waits for Coolify before it deploys the revision.' => 'Waiting for Coolify before the deployment starts.',
            'Sentinel waits for Coolify to send the revision again.' => 'Waiting for Coolify to send the deployment again.',
            'The container stopped again. Sentinel starts it again after a backoff.' => 'The container stopped again. It starts again after a short wait.',
            'The container stopped. Sentinel started it again.' => 'The container stopped and was started again.',
        ];
        if (array_key_exists($reason, $known)) {
            $text = $known[$reason];
        } elseif (preg_match('/^Sentinel waits for network revision \d+\.$/', $reason)) {
            $text = 'Waiting for the cluster network to update.';
        } else {
            $text = preg_replace_callback('/^Sentinel (\w)/', fn (array $match): string => strtoupper($match[1]), $reason);
            $text = $text === '' ? null : $text;
        }
        $outcome = match ($status) {
            'healthy' => "The container is {$healthy}.",
            'failed' => 'The deployment failed.',
            'stopped' => 'The container is stopped.',
            'removed' => 'The containers are removed.',
            default => null,
        };
        if ($outcome === null) {
            return $text ?? ($reason === '' ? 'Deployment in progress.' : null);
        }

        return $text === null || $outcome === $text ? $outcome : "{$outcome} {$text}";
    }

    private function deploymentLogLines(NodeOperation $operation, bool $nested = false): array
    {
        $lines = [];
        $add = function ($at, string $line, bool $stderr = false) use (&$lines): void {
            $lines[] = ['timestamp' => Carbon::parse($at)->format('Y-M-d H:i:s'), 'line' => $line, 'stderr' => $stderr];
        };
        $nodeName = $operation->node?->name ?? 'the server';
        // The log names only an automatic trigger, not the user who queued the operation.
        $queuedBy = $operation->isAutomaticFailover() ? ' by automatic failover.' : '.';

        $isMove = $operation->command_type === 'workload.move.v1';
        $targetName = null;
        $inner = null;
        if ($isMove) {
            $targetName = Node::query()->where('team_id', $this->workload->team_id)
                ->where('uuid', data_get($operation->request, 'target_node_uuid'))->value('name');
            $add($operation->created_at, 'Move to '
                .($targetName ?? 'another server').' queued'.$queuedBy);
            // The deploy on the target that the move runs; its steps are part of this log.
            $innerUuid = data_get($operation->result, 'deployment_operation_uuid');
            $inner = is_string($innerUuid) ? NodeOperation::query()->with(['node', 'revision'])
                ->where('node_workload_id', $operation->node_workload_id)
                ->where('uuid', $innerUuid)
                ->first() : null;
        } elseif (! $nested) {
            $add($operation->created_at, 'Deployment queued'.$queuedBy);
        }
        if ($operation->revision && ! $nested) {
            $add($operation->created_at, "Revision {$operation->revision->uuid} uses image {$operation->revision->image}.");
            if ($build = $operation->revision->build) {
                $add($operation->created_at, $build->source_type->usesGit()
                    ? 'The image was built from '.($build->commit_sha ? "commit {$build->commit_sha} of " : '')."branch {$build->git_branch}."
                    : 'The image was built from the Dockerfile of the application.');
            }
        }
        $pullPolicy = data_get($operation->request, 'pull_policy');
        if ($pullPolicy && ! $nested) {
            $add($operation->created_at, $pullPolicy === 'newer' ? 'The image is pulled when a newer version exists.' : 'The image is pulled only when it is missing on the server.');
        }
        if (filled(data_get($operation->result, 'fetched_image')) && $inner === null) {
            // The copy from a peer runs before the command goes to Sentinel (decision 0030).
            $add($operation->dispatched_at ?? $operation->updated_at, self::fetchedImageLine((array) $operation->result));
        } elseif (filled($copyUuid = data_get($operation->result, 'image_copy_operation_uuid'))) {
            // A copy that runs now: its progress, written every few seconds.
            $copy = NodeOperation::query()->where('node_workload_id', $operation->node_workload_id)->where('uuid', $copyUuid)->first();
            if ($copy !== null && ! $copy->status->isFinal()) {
                $size = (int) data_get($copy->result, 'size_bytes', 0);
                $add($copy->updated_at, 'Copying the image from server '.data_get($copy->result, 'source', 'another server')
                    .($size > 0 ? ': '.formatBytes((int) data_get($copy->result, 'bytes_sent', 0)).' of '.formatBytes($size).' sent.' : '.'));
            }
        }
        foreach (RunNodeDeploymentCommand::logLines((array) $operation->result, 'pre') as [$line, $stderr]) {
            $add($operation->dispatched_at ?? $operation->updated_at, $line, $stderr);
        }
        if ($isMove) {
            if ($operation->started_at) {
                $add($operation->started_at, "Move started. The {$this->workload->kindLabel()} keeps running on {$nodeName} until it is ready on ".($targetName ?? 'the target server').'.');
            }
        } else {
            if ($operation->dispatched_at) {
                $attempt = $operation->attempt_count > 1 ? " (attempt {$operation->attempt_count})" : '';
                $add($operation->dispatched_at, "Sent the deployment to {$nodeName}{$attempt}.");
            }
            if ($operation->started_at) {
                $add($operation->started_at, 'Deployment started.');
            }
        }
        if ($operation->command_type === 'workload.move.v1' && data_get($operation->result, 'stateful')) {
            // Moves before per-pass progress stored only the last pass under `transfer`.
            $legacy = data_get($operation->result, 'transfer');
            $transfers = data_get($operation->result, 'transfers')
                ?? (is_array($legacy) ? [data_get($legacy, 'pass', 'warm') => $legacy] : []);
            foreach (['warm', 'final', 'verify'] as $pass) {
                $transfer = $transfers[$pass] ?? null;
                if (! is_array($transfer)) {
                    continue;
                }
                if ($pass === 'verify') {
                    $add($operation->updated_at, match ((string) data_get($transfer, 'state')) {
                        'succeeded' => 'Volume check: every file matches the source.',
                        'failed' => 'Volume check: the copy does not match the source.',
                        default => 'Volume check: comparing every file with the source.',
                    });

                    continue;
                }
                $done = (int) data_get($transfer, 'bytes_done', 0);
                $state = (string) data_get($transfer, 'state', 'running');
                $add($operation->updated_at, match (true) {
                    $state === 'succeeded' && $done === 0 => "Volume copy, {$pass} pass: no changes to copy.",
                    $state === 'succeeded' => "Volume copy, {$pass} pass: ".formatBytes($done).' copied.',
                    default => "Volume copy, {$pass} pass: ".formatBytes($done).' of '.formatBytes((int) data_get($transfer, 'bytes_total', 0))." ({$state}).",
                });
            }
            if (data_get($operation->result, 'source_stopped')) {
                $add($operation->updated_at, 'The source container was stopped for the final copy.');
            }
            if (data_get($operation->result, 'switched')) {
                $add($operation->updated_at, data_get($operation->result, 'switched_back')
                    ? 'The volumes were switched back to the source server.'
                    : 'The volumes were switched to the target server.');
            }
        }
        // The status events of Sentinel when it converges the workload (decision 0026).
        $hasHealthCheck = filled(data_get($operation->revision?->configuration, 'health_check'));
        $previous = null;
        foreach ((array) data_get($operation->result, 'sentinel_events', []) as $event) {
            $line = self::sentinelEventLine((string) data_get($event, 'status'), trim((string) data_get($event, 'reason')), $hasHealthCheck);
            if ($line === null || $line === $previous) {
                continue;
            }
            $previous = $line;
            $add(data_get($event, 'at') ?? $operation->updated_at, $line, data_get($event, 'status') === 'failed');
        }
        $verification = data_get($operation->result, 'verification');
        if (is_array($verification)) {
            $containerName = data_get($operation->result, 'name', 'The container');
            $state = data_get($verification, 'state', 'unknown');
            $add(
                data_get($verification, 'observed_at') ?? $operation->completed_at ?? $operation->updated_at,
                data_get($verification, 'converged')
                    ? "Container {$containerName} is {$state}."
                    : "Container {$containerName} did not reach the desired state. Current state: {$state}.",
                ! data_get($verification, 'converged'),
            );
        }

        if ($inner !== null) {
            $add($inner->created_at, 'The '.$this->workload->kindLabel().' starts on '.($inner->node?->name ?? $targetName ?? 'the target server').'.');
            foreach ($this->deploymentLogLines($inner, nested: true) as $line) {
                $lines[] = $line;
            }
            $removalUuid = data_get($operation->result, 'removal_operation_uuid');
            $removal = is_string($removalUuid) ? NodeOperation::query()->where('node_workload_id', $operation->node_workload_id)->where('uuid', $removalUuid)->first() : null;
            if ($removal !== null) {
                $add($removal->completed_at ?? $removal->updated_at, match ($removal->status) {
                    NodeOperationStatus::SUCCEEDED => "The old container on {$nodeName} was removed.",
                    NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT, NodeOperationStatus::UNCERTAIN => "The old container on {$nodeName} could not be removed. ".$removal->error,
                    default => "Coolify removes the old container on {$nodeName}.",
                }, in_array($removal->status, [NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT, NodeOperationStatus::UNCERTAIN], true));
            }
        }
        if ($nested) {
            return $lines;
        }

        $finishedAt = $operation->completed_at ?? $operation->updated_at;
        $action = $isMove ? 'Move' : 'Deployment';
        match ($operation->status) {
            NodeOperationStatus::SUCCEEDED => $add($finishedAt, "{$action} finished successfully."),
            NodeOperationStatus::FAILED => $add($finishedAt, "{$action} failed.", true),
            NodeOperationStatus::TIMED_OUT => $add($finishedAt, 'The server did not report a result in time.', true),
            NodeOperationStatus::UNCERTAIN => $add($finishedAt, 'The result is uncertain. Recover the operation from the Activity page of the server.', true),
            NodeOperationStatus::CANCELLED => $add($finishedAt, "{$action} cancelled."),
            default => null,
        };
        foreach (preg_split('/\r\n|\r|\n/', trim((string) $operation->error)) as $errorLine) {
            if ($errorLine !== '') {
                $add($finishedAt, $errorLine, true);
            }
        }
        foreach (RunNodeDeploymentCommand::logLines((array) $operation->result, 'post') as [$line, $stderr]) {
            $add($finishedAt, $line, $stderr);
        }

        return $lines;
    }

    /**
     * @param  list<string>  $runningImages
     * @return array<string, mixed>
     */
    private function deploymentTimelineRow(NodeOperation $operation, array $runningImages): array
    {
        $build = $operation->revision?->build;
        // A rollback target: an earlier image that deployed successfully, also the same tag with another digest. A database is not rolled back.
        $canRollBack = $operation->command_type === 'workload.deploy.v1'
            && $operation->status === NodeOperationStatus::SUCCEEDED
            && $operation->revision !== null
            && ! $this->workload->isDatabase()
            && $runningImages !== []
            && ! in_array(RollbackNodeWorkload::targetImage($operation->revision, $operation), $runningImages, true);

        return [
            'kind' => 'deployment',
            'uuid' => $operation->uuid,
            'href' => route('project.cluster-application.deployment.show', [
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'workload_uuid' => $this->workload->uuid,
                'deployment_uuid' => $operation->uuid,
            ]),
            'status' => $operation->deploymentStatusLabel(),
            'statusType' => $operation->status->badgeType(),
            'source' => match (true) {
                $operation->command_type === 'workload.move.v1' => 'Move',
                $operation->requested_by_id !== null => 'Manual',
                default => 'Automatic',
            },
            'revision' => $build?->commit_sha
                ? substr($build->commit_sha, 0, 8)
                : ($operation->revision ? substr($operation->revision->uuid, 0, 7) : null),
            'commitUrl' => $build?->commitUrl(),
            'image' => $build ? $build->sourceLabel() : $operation->revision?->image,
            'imageTitle' => $operation->deployedImage(),
            'createdAt' => $operation->created_at,
            'duration' => match ($operation->status) {
                NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED => 'Waiting',
                NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING => calculateDuration($operation->created_at, now()),
                default => $operation->completed_at ? calculateDuration($operation->created_at, $operation->completed_at) : '-',
            },
            'node' => $operation->node?->name,
            'rollbackDeploymentUuid' => $canRollBack ? $operation->uuid : null,
        ];
    }

    /** @return array<string, mixed> */
    private function buildTimelineRow(NodeBuild $build): array
    {
        return [
            'kind' => 'build',
            'uuid' => $build->uuid,
            'href' => route('project.cluster-application.build.show', [
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'workload_uuid' => $this->workload->uuid,
                'build_uuid' => $build->uuid,
            ]),
            'status' => $build->status->deploymentLabel(),
            'statusType' => $build->status->badgeType(),
            'source' => $build->requested_by_user_id !== null ? 'Manual' : 'Automatic',
            'revision' => $build->commit_sha ? substr($build->commit_sha, 0, 8) : null,
            'commitUrl' => $build->commitUrl(),
            'image' => $build->sourceLabel(),
            'imageTitle' => $build->git_repository,
            'createdAt' => $build->created_at,
            'duration' => match (true) {
                // The live place in the build queue of the cluster, as in the build log (decision 0035).
                $build->started_at === null => $build->status->isFinal() ? '-' : (($position = $build->builderQueuePosition()) === null ? 'Waiting' : "Waiting {$position['position']} of {$position['total']}"),
                ! $build->status->isFinal() => calculateDuration($build->started_at, now()),
                default => $build->finished_at ? calculateDuration($build->started_at, $build->finished_at) : '-',
            },
            'node' => null,
        ];
    }

    /**
     * A change that Sentinel made alone, such as a start after a crash or a reboot (decision 0026).
     *
     * @return array<string, mixed>
     */
    private function eventTimelineRow(NodeWorkloadEvent $event): array
    {
        return [
            'kind' => 'event',
            'uuid' => $event->event_id,
            'href' => null,
            'status' => ($event->reason ?: ucfirst($event->status)),
            'statusType' => match ($event->status) {
                'healthy' => 'success',
                'failed' => 'error',
                default => 'warning',
            },
            'source' => 'Sentinel',
            'revision' => $event->revision ? substr($event->revision->uuid, 0, 7) : null,
            'image' => $event->revision?->image,
            'imageTitle' => $event->reason,
            'createdAt' => $event->observed_at,
            'duration' => '-',
            'node' => $event->node?->name,
        ];
    }

    /**
     * The events of Sentinel for this application. A status filter or a search hides them; a server
     * filter shows the events of those servers.
     *
     * @return Builder<NodeWorkloadEvent>
     */
    private function eventTimelineQuery(): Builder
    {
        $filtered = collect($this->deploymentFilters)->contains(fn (string $filter): bool => str_starts_with($filter, 'status:'))
            || trim($this->deploymentSearch) !== '';
        $serverUuids = collect($this->deploymentFilters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'server:'))
            ->map(fn (string $filter): string => substr($filter, 7))
            ->values();

        return NodeWorkloadEvent::query()
            ->where('node_workload_id', $this->workload->id)
            ->when($filtered, fn (Builder $query) => $query->whereRaw('1 = 0'))
            ->when($serverUuids->isNotEmpty(), fn (Builder $query) => $query->whereHas('node', fn (Builder $node) => $node->whereIn('uuid', $serverUuids->all())));
    }

    /**
     * The builds that no deployment of this application uses. A build that a deployment
     * uses is shown in the row of that deployment.
     *
     * @return Builder<NodeBuild>
     */
    private function buildTimelineQuery(): Builder
    {
        $statuses = collect($this->deploymentFilters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'status:'))
            ->flatMap(fn (string $filter): array => match (substr($filter, 7)) {
                'success' => [NodeBuildStatus::SUCCEEDED],
                'failed' => [NodeBuildStatus::FAILED],
                'active' => [NodeBuildStatus::QUEUED, NodeBuildStatus::RUNNING],
                'other' => [NodeBuildStatus::CANCELLED],
                default => [],
            })
            ->map(fn (NodeBuildStatus $status): string => $status->value)
            ->unique()
            ->values();
        $serverUuids = collect($this->deploymentFilters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'server:'))
            ->map(fn (string $filter): string => substr($filter, 7))
            ->values();
        $search = trim($this->deploymentSearch);

        return NodeBuild::query()
            ->where('node_workload_id', $this->workload->id)
            ->whereDoesntHave('revision.operations', fn (Builder $operation) => $operation->whereIn('command_type', self::DEPLOYMENT_COMMAND_TYPES))
            ->when($statuses->isNotEmpty(), fn (Builder $query) => $query->whereIn('status', $statuses->all()))
            // These builds deployed to no server, so a server filter hides them.
            ->when($serverUuids->isNotEmpty(), fn (Builder $query) => $query->whereRaw('1 = 0'))
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $match) => $match
                ->where('uuid', 'like', $search.'%')
                ->orWhere('commit_sha', 'like', $search.'%')
                ->orWhere('git_branch', 'like', '%'.$search.'%')));
    }

    private function deploymentQuery(): Builder
    {
        $statuses = collect($this->deploymentFilters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'status:'))
            ->flatMap(fn (string $filter): array => match (substr($filter, 7)) {
                'success' => [NodeOperationStatus::SUCCEEDED],
                'failed' => [NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT],
                'active' => [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED, NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING],
                'other' => [NodeOperationStatus::CANCELLED, NodeOperationStatus::UNCERTAIN],
                default => [],
            })
            ->map(fn (NodeOperationStatus $status): string => $status->value)
            ->unique()
            ->values();
        $serverUuids = collect($this->deploymentFilters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'server:'))
            ->map(fn (string $filter): string => substr($filter, 7))
            ->values();
        $search = trim($this->deploymentSearch);

        return NodeOperation::query()
            ->where('node_workload_id', $this->workload->id)
            ->whereIn('command_type', self::DEPLOYMENT_COMMAND_TYPES)
            // The deploy on the target of a move is part of the move row, not a row of its own.
            ->where(fn (Builder $query) => $query->whereNull('request->part_of_move')->orWhere('request->part_of_move', false))
            ->whereNotIn('uuid', NodeOperation::query()
                ->where('node_workload_id', $this->workload->id)
                ->where('command_type', 'workload.move.v1')
                ->whereNotNull('result->deployment_operation_uuid')
                ->select('result->deployment_operation_uuid'))
            ->when($statuses->isNotEmpty(), fn (Builder $query) => $query->whereIn('status', $statuses->all()))
            ->when($serverUuids->isNotEmpty(), fn (Builder $query) => $query->whereHas('node', fn (Builder $node) => $node->whereIn('uuid', $serverUuids->all())))
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $match) => $match
                ->where('uuid', 'like', $search.'%')
                ->orWhereHas('revision', fn (Builder $revision) => $revision
                    ->where('uuid', 'like', $search.'%')
                    ->orWhere('image', 'like', '%'.$search.'%')
                    ->orWhereHas('build', fn (Builder $build) => $build
                        ->where('commit_sha', 'like', $search.'%')
                        ->orWhere('git_branch', 'like', '%'.$search.'%')))
                ->orWhereHas('node', fn (Builder $node) => $node->where('name', 'like', '%'.$search.'%'))));
    }

    private function resolveSection(?string $routeName): string
    {
        if ($routeName === 'project.cluster-application.deployment.show') {
            return 'deployment';
        }
        if ($routeName === 'project.cluster-application.backup.show') {
            return 'backups';
        }
        if ($routeName === 'project.cluster-application.build.show') {
            return 'build';
        }
        $section = str($routeName ?? '')->after('project.cluster-application.')->toString();

        return in_array($section, self::SECTIONS, true) ? $section : 'general';
    }

    private function loadData(): void
    {
        $this->workload->load([
            'revisions' => fn ($query) => $query->latest('id')->limit(1),
            'nodes.cluster',
            'operations' => fn ($query) => $query->latest('id')->limit(20),
        ]);
        $this->node = $this->workload->nodes->first();
        $sources = $this->moveSources();
        if ($sources->where('uuid', $this->moveSource)->isEmpty()) {
            $this->moveSource = $sources->first()?->uuid ?? '';
        }
        [$state, $health] = array_pad(explode(':', $this->workload->statusSummary(), 2), 2, null);
        // Like v4: "Running (healthy)".
        $this->status = str($state)->title()->toString().($health === null ? '' : " ({$health})");
        $this->containerPresent = NodeContainer::query()
            ->where('node_workload_id', $this->workload->id)
            ->whereIn('node_id', $this->workload->nodes->modelKeys())
            ->where('is_managed', true)
            ->exists();
    }

    private function loadDatabase(): void
    {
        $type = $this->workload->database_type;
        if ($type === null) {
            return;
        }
        $this->databaseImage = (string) $this->workload->revisions()->latest('id')->value('image');
        $variables = $this->workload->environment_variables()->whereIn('key', array_column($type->credentials(), 'key'))->get()->keyBy('key');
        $this->lockedDatabaseCredentials = $variables->filter(fn ($variable): bool => (bool) $variable->is_shown_once)->keys()->values()->all();
        // Livewire sends public properties to the browser, so only users who can read its secrets get the values.
        $this->databaseCredentials = auth()->user()?->can('viewSensitive', $this->workload)
            ? collect($type->credentials())
                ->mapWithKeys(fn (array $credential): array => [$credential['key'] => in_array($credential['key'], $this->lockedDatabaseCredentials, true) ? '' : (string) $variables->get($credential['key'])?->value])
                ->all()
            : [];
    }

    /** The internal connection URL of a database, or null when the user cannot see the credentials or one is locked. */
    private function databaseInternalUrl(?string $internalHostname): ?string
    {
        $type = $this->workload->database_type;
        if ($type === null || $internalHostname === null || $this->databaseCredentials === [] || $this->lockedDatabaseCredentials !== []) {
            return null;
        }
        $values = $this->workload->environment_variables()->whereIn('key', array_column($type->credentials(), 'key'))->get()
            ->mapWithKeys(fn ($variable): array => [$variable->key => (string) $variable->value])
            ->all();

        return $type->connectionUrl($values, $internalHostname, $this->workload->usesDatabaseSsl(), $this->workload->databaseSslMode());
    }

    private function loadDetails(): void
    {
        $this->name = $this->workload->name;
        $this->description = $this->workload->description;
        $this->internalDnsName = (string) $this->workload->internal_dns_name;
    }

    /**
     * Saves the Git source of a built application. The next build uses it; the start command
     * goes into a new revision like for an image application.
     */
    private function saveSourceConfiguration(): void
    {
        try {
            UpdateNodeWorkloadSettings::make()->source($this->workload, [
                // The Git Source page edits the branch.
                'git_branch' => $this->workload->git_branch,
                'build_pack' => $this->buildPack,
                'dockerfile' => $this->dockerfile,
                'base_directory' => $this->baseDirectory,
                'dockerfile_location' => $this->dockerfileLocation,
                'publish_directory' => $this->publishDirectory,
                'start_command' => $this->startCommand,
                'docker_registry_image_name' => $this->dockerRegistryImageName,
                'docker_registry_image_tag' => $this->dockerRegistryImageTag,
                'registry_credential_uuid' => $this->registryCredentialUuid,
            ], auth()->user());
            // Saved with the source, like the v4 General page.
            if ($this->workload->canHavePreviews()) {
                UpdateNodeWorkloadSettings::make()->watchPaths($this->workload, $this->watchPaths);
            }
        } catch (ValidationException $exception) {
            $this->addSettingsErrors($exception);

            return;
        }
        $this->loadData();
        $this->loadConfiguration();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', 'Configuration saved. Deploy to build the new source.');
    }

    /** @return list<array{value: string, label: string, description: string}> */
    private function registryCredentialOptions(): array
    {
        return RegistryCredential::query()
            ->where('team_id', $this->workload->team_id)
            ->orderBy('name')
            ->get()
            ->map(fn (RegistryCredential $credential): array => [
                'value' => $credential->uuid,
                'label' => $credential->name,
                'description' => $credential->registry.' · '.$credential->username,
            ])
            ->prepend(['value' => '', 'label' => 'None', 'description' => 'Public image, or a registry without a login'])
            ->values()
            ->all();
    }

    private function loadConfiguration(): void
    {
        $this->registryCredentialUuid = (string) $this->workload->registryCredential?->uuid;
        $this->dockerRegistryImageName = (string) $this->workload->docker_registry_image_name;
        $this->dockerRegistryImageTag = (string) $this->workload->docker_registry_image_tag;
        // Saved relative to the repository root; shown from the root with a leading slash, like v4.
        $this->baseDirectory = '/'.ltrim((string) $this->workload->base_directory, '/');
        $this->dockerfileLocation = (string) $this->workload->dockerfile_location;
        $this->publishDirectory = (string) $this->workload->publish_directory;
        $this->isAutoDeployEnabled = (bool) $this->workload->is_auto_deploy_enabled;
        $this->isFailoverEnabled = $this->workload->is_failover_enabled !== false;
        $this->replicas = max(1, (int) $this->workload->replicas);
        $this->selectedServerUuids = $this->workload->selectedNodes()->pluck('nodes.uuid')->all();
        $this->isOutboundEnabled = $this->workload->is_outbound_enabled !== false;
        $this->isStickySessionEnabled = (bool) $this->workload->is_sticky_session_enabled;
        $this->stickySessionCookieName = (string) $this->workload->sticky_session_cookie_name;
        $this->stickySessionMaxAge = (string) $this->workload->sticky_session_max_age;
        $this->isMaintenanceEnabled = (bool) $this->workload->is_maintenance_enabled;
        $this->maintenancePage = $this->workload->maintenance_page;
        $this->isAutoCancelQueuedDeploymentsEnabled = (bool) $this->workload->is_auto_cancel_queued_deployments_enabled;
        $this->isAutoCancelBuildingDeploymentsEnabled = (bool) $this->workload->is_auto_cancel_building_deployments_enabled;
        $this->watchPaths = (string) $this->workload->watch_paths;
        $this->isGitSubmodulesEnabled = (bool) $this->workload->is_git_submodules_enabled;
        $this->isGitLfsEnabled = (bool) $this->workload->is_git_lfs_enabled;
        $this->isGitShallowCloneEnabled = (bool) $this->workload->is_git_shallow_clone_enabled;
        $this->dockerfile = auth()->user()?->can('viewSensitive', $this->workload) ? (string) $this->workload->dockerfile : '';
        $this->buildPack = (string) $this->workload->source_type?->value;
        $revision = $this->workload->revisions->first();
        $configuration = $revision?->configuration ?? [];
        $image = (new DockerImageParser)->parse($revision?->image ?? '');
        $this->imageName = $image->getFullImageNameWithoutTag();
        $this->imageTag = $image->getTag();
        // Livewire sends public properties to the browser, and a command can contain secrets (a stack command has generated passwords).
        $this->startCommand = auth()->user()?->can('viewSensitive', $this->workload)
            ? collect($configuration['command'] ?? [])
                ->map(fn (string $argument): string => preg_match('/[\s"]/', $argument) === 1 ? '"'.str_replace('"', '""', $argument).'"' : $argument)
                ->implode(' ')
            : '';
    }

    /** Shows the errors of UpdateNodeWorkloadSettings on the fields of this page. */
    private function addSettingsErrors(ValidationException $exception): void
    {
        $fields = [
            'image_name' => 'imageName', 'image_tag' => 'imageTag', 'start_command' => 'startCommand',
            'registry_credential_uuid' => 'registryCredentialUuid', 'build_pack' => 'buildPack',
            'base_directory' => 'baseDirectory', 'dockerfile_location' => 'dockerfileLocation', 'publish_directory' => 'publishDirectory',
            'docker_registry_image_name' => 'dockerRegistryImageName', 'docker_registry_image_tag' => 'dockerRegistryImageTag',
            'image' => 'databaseImage', 'watch_paths' => 'watchPaths',
        ];
        foreach ($exception->errors() as $key => $messages) {
            $field = str_starts_with($key, 'credentials.') ? 'databaseCredentials.'.substr($key, 12) : ($fields[$key] ?? $key);
            $this->addError($field, $messages[0]);
        }
    }

    private function loadDomains(): void
    {
        $this->forceHttps = $this->workload->force_https;
        $this->permanentRedirect = $this->workload->permanent_redirect;
    }

    private function resetNewDomain(): void
    {
        $this->newDomainParts = [
            'scheme' => 'https',
            'host' => '',
            'port' => (string) ($this->workload->domain_routes[0]['port'] ?? 80),
            'path' => '',
        ];
    }

    private function loadResourceSettings(): void
    {
        $resources = $this->workload->revisions->first()?->configuration['resources'] ?? [];
        $this->cpuLimit = isset($resources['cpu_limit']) ? (string) $resources['cpu_limit'] : '';
        $this->cpuReservation = isset($resources['cpu_reservation']) ? (string) $resources['cpu_reservation'] : '';
        $this->memoryLimitMb = isset($resources['memory_limit_bytes']) ? (string) ((int) $resources['memory_limit_bytes'] / 1_048_576) : '';
        $this->memoryReservationMb = isset($resources['memory_reservation_bytes']) ? (string) ((int) $resources['memory_reservation_bytes'] / 1_048_576) : '';
    }
}
