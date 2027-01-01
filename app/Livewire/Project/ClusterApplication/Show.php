<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\PublishNodeWorkloadPort;
use App\Actions\Node\ReadImageArchitectures;
use App\Actions\Node\RemoveNodePublishedPort;
use App\Actions\Node\ScaleNodeWorkload;
use App\Actions\Node\UpdateNodeWorkloadProxyOptions;
use App\Actions\Node\UpdateNodeWorkloadResources;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Enums\NodeWorkloadAction;
use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\Environment;
use App\Models\Node;
use App\Models\NodeContainer;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Support\ClusterDeploymentHistory;
use App\Support\ClusterDeploymentLog;
use App\Support\ClusterDomains;
use App\Support\ClusterGeneral;
use App\Support\ClusterLifecycle;
use App\Support\ClusterMaintenance;
use App\Support\ClusterMoveOptions;
use App\Support\ClusterPublishedPorts;
use App\Support\ClusterScaling;
use App\Support\ClusterStorage;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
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

    public const DEPLOYMENTS_PER_PAGE = ClusterDeploymentHistory::PER_PAGE;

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
            $this->deploymentUuid = ClusterLifecycle::deployments($this->workload)->where('uuid', $deployment_uuid)->firstOrFail()->uuid;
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
        $this->applyLifecycle(fn (): array => ClusterLifecycle::deploy($this->workload, auth()->user()));
    }

    /**
     * Rolls back to the image of an earlier deployment of this application (decision 0017) and opens
     * its deployment log, or the log of the build when the image must be built again.
     */
    public function rollback(string $deploymentUuid): void
    {
        $this->authorize('deploy', $this->workload);
        $this->applyLifecycle(fn (): array => ClusterDeploymentHistory::rollback($this->workload, $deploymentUuid, auth()->user()));
    }

    /** Cancels a build of this application. The deployment page passes the build of the selected deployment. */
    public function cancelBuild(?string $buildUuid = null): void
    {
        $this->authorize('deploy', $this->workload);
        ClusterDeploymentHistory::cancelBuild($this->workload, $buildUuid ?? $this->buildUuid, auth()->user());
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
        $message = ClusterGeneral::saveConfiguration($this->workload, $this->only(ClusterGeneral::CONFIGURATION_FIELDS), auth()->user());
        $this->loadData();
        $this->loadConfiguration();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', $message);
    }

    public function addDomain(): void
    {
        $this->authorize('update', $this->workload);
        if ($this->persistDomains(fn (): NodeWorkload => ClusterDomains::add($this->workload, $this->newDomainParts, auth()->user()), 'newDomainParts.host')) {
            $this->resetNewDomain();
            $this->dispatch('close-modal');
            $this->dispatch('success', ClusterDomains::ADDED);
        }
    }

    /** Fills the domain field of the add form, or of the edit form when $forEdit is true. */
    public function generateDomain(bool $forEdit = false): void
    {
        $this->authorize('update', $this->workload);
        $field = $forEdit ? 'editingDomainParts' : 'newDomainParts';
        $generated = ClusterDomains::generated($this->workload);
        if ($generated === null) {
            $this->addError("{$field}.host", ClusterDomains::NO_INGRESS);

            return;
        }
        $this->{$field}['host'] = $generated['host'];
        $this->{$field}['scheme'] = $generated['scheme'];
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
        $save = fn (): NodeWorkload => ClusterDomains::update(
            $this->workload,
            $this->editingRoute['host'] ?? null,
            $this->editingRoute['path'] ?? null,
            $this->editingDomainParts,
            $this->editingIndexing === 'noindex',
            $this->editingRedirect,
            auth()->user(),
        );
        if ($this->persistDomains($save, 'editingDomainParts.host')) {
            $this->showEditDomainModal = false;
            $this->dispatch('success', ClusterDomains::SAVED);
        }
    }

    public function removeDomain(string $host, string $path = ''): void
    {
        $this->authorize('update', $this->workload);
        if ($this->persistDomains(fn (): NodeWorkload => ClusterDomains::remove($this->workload, $host, $path, auth()->user()), 'newDomainParts.host')) {
            $this->dispatch('success', ClusterDomains::REMOVED);
        }
    }

    public function updateForceHttps(): void
    {
        $this->authorize('update', $this->workload);
        if ($this->persistDomains(fn (): NodeWorkload => ClusterDomains::saveRedirects($this->workload, ['force_https' => $this->forceHttps], auth()->user()), 'forceHttps')) {
            $this->dispatch('success', ClusterDomains::REDIRECT_SAVED);
        }
    }

    public function updatePermanentRedirect(): void
    {
        $this->authorize('update', $this->workload);
        if ($this->persistDomains(fn (): NodeWorkload => ClusterDomains::saveRedirects($this->workload, ['permanent_redirect' => $this->permanentRedirect], auth()->user()), 'permanentRedirect')) {
            $this->dispatch('success', ClusterDomains::REDIRECT_SAVED);
        }
    }

    /**
     * Runs a change of the domains or redirects. The first validation message goes to the given field.
     *
     * @param  callable(): NodeWorkload  $save
     */
    private function persistDomains(callable $save, string $errorField): bool
    {
        try {
            $this->workload = $save();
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
        $this->resetErrorBag(['newVolumeName', 'newVolumeMountPath']);
        try {
            $message = ClusterStorage::addVolume($this->workload, $this->newVolumeName, $this->newVolumeMountPath, auth()->user());
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->newVolumeName = '';
        $this->newVolumeMountPath = '';
        $this->dispatch('close-modal');
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', $message);
    }

    public function removeVolume(string $volumeUuid): void
    {
        try {
            $this->authorize('update', $this->workload);
            $message = ClusterStorage::removeVolume($this->workload, $volumeUuid, auth()->user());
            $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
            $this->dispatch('success', $message);
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function deleteVolumeData(string $volumeUuid): void
    {
        try {
            $this->authorize('delete', $this->workload);
            $this->dispatch('success', ClusterStorage::deleteVolumeData($this->workload, $volumeUuid));
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function deleteVolumeCopy(string $copyUuid): void
    {
        try {
            $this->authorize('delete', $this->workload);
            $this->dispatch('success', ClusterStorage::deleteVolumeCopy($this->workload, $copyUuid));
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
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
            $message = ClusterGeneral::saveInternalDnsName($this->workload, $this->internalDnsName, auth()->user());
            $this->workload->refresh();
            $this->loadDetails();
            $this->showInternalDnsModal = false;
            $this->dispatch('success', $message);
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
        $message = ClusterGeneral::saveDatabase($this->workload, $this->name, $this->description, $this->databaseImage, $this->databaseCredentials);
        $this->loadData();
        $this->loadDetails();
        $this->loadDatabase();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', $message);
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
            $result = ClusterLifecycle::move($this->workload, $this->moveSource, $this->moveTarget, auth()->user());
            $this->moveTarget = '';
            $this->dispatch('close-modal');
            // Like a deploy: open the log of the move.
            redirectRoute($this, ...$result['redirect']);

            return;
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
        $this->loadData();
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
            ...ClusterScaling::placements($this->workload),
            'deployingReplicas' => $this->section === 'servers' ? ClusterScaling::deployingReplicas($this->workload) : 0,
        ];
    }

    /**
     * The deployment log of an active deployment, for the "Deploying… View log" indicator.
     */
    public function getRunningDeploymentUrlProperty(): ?string
    {
        return ClusterLifecycle::runningDeploymentUrl($this->workload);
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

    /**
     * Shows the log of a deployment, or of a build that deployed nothing, without a
     * page load, like the v4 deployment page.
     */
    public function selectDeployment(string $deploymentUuid): void
    {
        $row = $this->deploymentHistory()->find($deploymentUuid);
        if ($row === null) {
            return;
        }
        $this->section = $row['kind'];
        $this->deploymentUuid = $row['kind'] === 'deployment' ? $row['uuid'] : null;
        $this->buildUuid = $row['kind'] === 'build' ? $row['uuid'] : null;
        $this->js('history.replaceState(history.state, "", '.json_encode($row['url']).')');
    }

    private function deploymentHistory(): ClusterDeploymentHistory
    {
        return new ClusterDeploymentHistory($this->workload, $this->deploymentSearch, $this->deploymentFilters, $this->deploymentSort);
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
        $this->applyLifecycle(fn (): array => ClusterLifecycle::run($this->workload, $action, auth()->user()));
    }

    /**
     * Runs a heading action (ClusterLifecycle), then shows its toasts or opens its page.
     *
     * @param  callable(): array{toasts: list<array{0: string, 1: ?string, 2: string}>, redirect: array{0: string, 1: array<string, string>}|null}  $action
     */
    private function applyLifecycle(callable $action): void
    {
        try {
            ['toasts' => $toasts, 'redirect' => $redirect] = $action();
        } catch (Throwable $exception) {
            handleError($exception, $this);
            $this->loadData();

            return;
        }
        if ($redirect !== null) {
            redirectRoute($this, ...$redirect);

            return;
        }
        foreach ($toasts as [$type, $title, $description]) {
            $title === null ? $this->dispatch($type, $description) : $this->dispatch($type, $title, $description);
        }
        $this->loadData();
    }

    /** The SSL settings changed the connection URL and the pending configuration (decision 0034). */
    #[On('databaseSslUpdated')]
    public function refreshAfterSslChange(): void
    {
        $this->workload->refresh();
    }

    public function render(): View
    {
        $showsDeployments = in_array($this->section, ['deployments', 'deployment', 'build'], true);
        $deploymentHistory = $showsDeployments ? $this->deploymentHistory()->page($this->deploymentPage) : null;
        $this->deploymentPage = $deploymentHistory['currentPage'] ?? $this->deploymentPage;

        return view('livewire.project.cluster-application.show', [
            'image' => $this->workload->revisions->first()?->image,
            'internalHostname' => $this->workload->internal_dns_name
                ? $this->workload->internal_dns_name.'.default.coolify.internal'
                : null,
            'databaseUrl' => $this->section === 'general' ? ClusterGeneral::databaseUrl($this->workload, auth()->user()) : null,
            ...($this->section === 'domains' ? ClusterDomains::ingress($this->workload) : []),
            ...($this->section === 'storage' ? ClusterStorage::data($this->workload) : []),
            ...($this->section === 'ports' ? ClusterPublishedPorts::for($this->workload) : []),
            ...ClusterMoveOptions::for($this->workload, $this->moveSource, $this->moveTarget),
            ...$this->placementData(),
            'replicaServerOptions' => $this->section === 'servers' ? ClusterScaling::serverOptions($this->workload) : [],
            'stickySessionUnsupportedServers' => $this->section === 'servers' && ! $this->workload->isPreview() ? ClusterScaling::serversWithoutStickySessions($this->workload) : [],
            'maintenanceUnsupportedServers' => $this->section === 'maintenance' ? ClusterMaintenance::unsupportedServers($this->workload) : [],
            'imageArchitectureWarning' => ReadImageArchitectures::warning($this->workload),
            'containerSocketServers' => $this->workload->node_stack_id !== null && $this->workload->mountsContainerSocket() ? $this->workload->nodes->pluck('name')->unique()->sort()->values()->all() : null,
            'registryCredentialOptions' => $this->section === 'general' ? ClusterGeneral::registryCredentialOptions($this->workload) : [],
            'deploymentHistory' => $deploymentHistory,
            'deploymentFilterOptions' => $showsDeployments ? ClusterDeploymentHistory::filterOptions($this->workload) : null,
            'selectedDeployment' => in_array($this->section, ['deployment', 'build'], true) ? ClusterDeploymentLog::for($this->workload, $this->section, (string) ($this->section === 'build' ? $this->buildUuid : $this->deploymentUuid)) : null,
            'routeParameters' => [
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'workload_uuid' => $this->workload->uuid,
            ],
        ]);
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
        $sources = ClusterMoveOptions::sources($this->workload);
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
        if (! $this->workload->isDatabase()) {
            return;
        }
        ['image' => $this->databaseImage, 'credentials' => $this->databaseCredentials, 'locked' => $this->lockedDatabaseCredentials] = ClusterGeneral::database($this->workload, auth()->user());
    }

    private function loadDetails(): void
    {
        $this->name = $this->workload->name;
        $this->description = $this->workload->description;
        $this->internalDnsName = (string) $this->workload->internal_dns_name;
    }

    private function loadConfiguration(): void
    {
        $this->fill(ClusterGeneral::configuration($this->workload, auth()->user()));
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
        $this->isGitSubmodulesEnabled = (bool) $this->workload->is_git_submodules_enabled;
        $this->isGitLfsEnabled = (bool) $this->workload->is_git_lfs_enabled;
        $this->isGitShallowCloneEnabled = (bool) $this->workload->is_git_shallow_clone_enabled;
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
        [
            'cpu_limit' => $this->cpuLimit,
            'cpu_reservation' => $this->cpuReservation,
            'memory_limit_mb' => $this->memoryLimitMb,
            'memory_reservation_mb' => $this->memoryReservationMb,
        ] = UpdateNodeWorkloadResources::toInput($this->workload->revisions->first());
    }
}
