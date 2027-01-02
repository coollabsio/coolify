<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\DeployStaticArchiveVersion;
use App\Actions\Application\FillApplicationGeneralSettings;
use App\Actions\Application\GenerateApplicationLabels;
use App\Actions\Application\ReadApplicationGeneralSettings;
use App\Actions\Application\ValidateApplicationGeneralSettings;
use App\Enums\HttpBasicAuthHashAlgorithm;
use App\Livewire\Project\Service\Storage;
use App\Livewire\Project\Shared\EnvironmentVariable\All;
use App\Models\Application;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Services\Dns\ResourceDnsRecords;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\ValidationPatterns;
use App\Traits\AuditsApplicationSettings;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Validation\ValidationException;
use Livewire\Component;
use Livewire\Features\SupportEvents\Event;

class General extends Component
{
    use AuditsApplicationSettings;
    use AuthorizesRequests;

    public string $applicationId;

    public Application $application;

    public Collection $services;

    public string $name;

    public ?string $description = null;

    public ?string $fqdn = null;

    public string $gitRepository;

    public string $gitBranch;

    public ?string $gitCommitSha = null;

    public ?string $installCommand = null;

    public ?string $buildCommand = null;

    public ?string $startCommand = null;

    public string $buildPack;

    public string $staticImage;

    public string $baseDirectory;

    public ?string $publishDirectory = null;

    public ?string $portsExposes = null;

    public ?string $portsMappings = null;

    public ?string $customNetworkAliases = null;

    public ?string $dockerfile = null;

    public ?string $dockerfileLocation = null;

    public ?string $dockerfileTargetBuild = null;

    public ?string $dockerRegistryImageName = null;

    public ?string $dockerRegistryImageTag = null;

    public ?string $dockerComposeLocation = null;

    public ?string $dockerCompose = null;

    public ?string $dockerComposeRaw = null;

    public ?string $dockerComposeCustomStartCommand = null;

    public ?string $dockerComposeCustomBuildCommand = null;

    public ?string $customDockerRunOptions = null;

    public ?string $customDockerBuildOptions = null;

    // Security: pre/post deployment commands are intentionally arbitrary shell — users need full
    // flexibility (e.g. "php artisan migrate"). Access is gated by team authentication/authorization.
    // Commands execute inside the application's own container, not on the host.
    public ?string $preDeploymentCommand = null;

    public ?string $preDeploymentCommandContainer = null;

    public ?string $postDeploymentCommand = null;

    public ?string $postDeploymentCommandContainer = null;

    public ?string $customNginxConfiguration = null;

    public bool $isStatic = false;

    public bool $isSpa = false;

    /** UI-only aggregate of isStatic/isSpa: dynamic | static | spa */
    public string $siteType = 'dynamic';

    public bool $isBuildServerEnabled = false;

    public bool $isPreserveRepositoryEnabled = false;

    public bool $isContainerLabelEscapeEnabled = true;

    public bool $isContainerLabelReadonlyEnabled = false;

    /**
     * Hosts of the manual labels that are not in the domains. Not empty while the switch to Coolify-managed labels waits for a confirmation.
     *
     * @var array<int, string>
     */
    public array $labelHostsLostOnManagedLabels = [];

    private bool $managedLabelsSwitchConfirmed = false;

    public bool $isHttpBasicAuthEnabled = false;

    public ?string $httpBasicAuthUsername = null;

    public ?string $httpBasicAuthPassword = null;

    public string $httpBasicAuthHashAlgorithm = HttpBasicAuthHashAlgorithm::BCRYPT->value;

    public int $httpBasicAuthBcryptCost = 10;

    public int $httpBasicAuthArgon2idMemoryCost = 65536;

    public int $httpBasicAuthArgon2idTimeCost = 4;

    public ?string $ipAllowlist = null;

    public ?string $watchPaths = null;

    public string $redirect;

    public $customLabels;

    public bool $labelsChanged = false;

    public bool $initLoadingCompose = false;

    public bool $networkingModalOpen = false;

    public ?string $initialDockerComposeLocation = null;

    public ?Collection $parsedServices;

    public $parsedServiceDomains = [];

    public $domainConflicts = [];

    public $showDomainConflictModal = false;

    public $forceSaveDomains = false;

    protected $listeners = [
        'resetDefaultLabels',
        'configurationChanged' => '$refresh',
        'confirmDomainUsage',
        'composeFileLoaded' => 'syncLoadedComposeFile',
    ];

    protected function rules(): array
    {
        return ValidateApplicationGeneralSettings::rules($this->application ?? null, [
            'fqdn' => $this->fqdn,
            'gitRepository' => $this->gitRepository ?? null,
            'installCommand' => $this->installCommand,
            'buildCommand' => $this->buildCommand,
            'startCommand' => $this->startCommand,
            'isHttpBasicAuthEnabled' => $this->isHttpBasicAuthEnabled,
        ]);
    }

    protected function messages(): array
    {
        return ValidateApplicationGeneralSettings::messages();
    }

    protected function validationAttributes(): array
    {
        return ValidateApplicationGeneralSettings::attributes();
    }

    public function mount()
    {
        try {
            $this->parsedServices = $this->application->parse();
            if (is_null($this->parsedServices) || empty($this->parsedServices)) {
                $this->dispatch('error', 'Failed to parse your docker-compose file. Please check the syntax and try again.');
                // Still sync data even if parse fails, so form fields are populated
                $this->syncData();

                return;
            }
        } catch (\Throwable $e) {
            $this->dispatch('error', $e->getMessage());
            // Still sync data even on error, so form fields are populated
            $this->syncData();
        }
        if (isset($this->parsedServices) && ! ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->application)) {
            $this->parsedServices = collect([
                'services' => collect(data_get($this->parsedServices, 'services', []))->map(fn () => []),
            ]);
        } elseif (isset($this->parsedServices)) {
            $this->parsedServices = redactLockedValuesInGeneratedCompose($this->parsedServices, $this->application);
        }
        if ($this->application->build_pack === 'dockercompose') {
            // Only update if user has permission
            try {
                $this->authorize('update', $this->application);
                $this->application->fqdn = null;
                $this->application->settings->save();
            } catch (AuthorizationException $e) {
                // User doesn't have update permission, just continue without saving
            }
        }
        $this->parsedServiceDomains = $this->application->docker_compose_domains ? json_decode($this->application->docker_compose_domains, true) : [];
        // Convert service names with dots and dashes to use underscores for HTML form binding
        $this->parsedServiceDomains = $this->sanitizeParsedServiceDomainsForForm($this->parsedServiceDomains);

        $this->customLabels = $this->application->parseContainerLabels();
        if (! $this->customLabels && $this->application->destination->server->proxyType() !== 'NONE' && $this->application->settings->is_container_label_readonly_enabled === true) {
            // Only update custom labels if user has permission
            try {
                $this->authorize('update', $this->application);
                $this->customLabels = GenerateApplicationLabels::run($this->application);
            } catch (AuthorizationException $e) {
                // User doesn't have update permission, just use existing labels
                // $this->customLabels = str(implode('|coolify|', generateLabelsApplication($this->application)))->replace('|coolify|', "\n");
            }
        }
        $this->initialDockerComposeLocation = $this->application->docker_compose_location;
        if (str($this->application->status)->startsWith('running') && is_null($this->application->config_hash)) {
            $this->dispatch('configurationChanged');
        }

        // Sync data from model to properties at the END, after all business logic
        // This ensures any modifications to $this->application during mount() are reflected in properties
        $this->syncData();
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            try {
                FillApplicationGeneralSettings::run($this->application, $this->formValues(), auth()->user());
            } catch (ValidationException $e) {
                foreach ($e->validator->errors()->messages() as $field => $messages) {
                    $this->addError($field, $messages[0]);
                }

                throw $e;
            }
        } else {
            // From model to properties. Commands, configuration, and secrets can embed credentials, so only users who can update the application get them.
            foreach (ReadApplicationGeneralSettings::run($this->application, auth()->user()) as $property => $value) {
                $this->{$property} = $value;
            }
        }
    }

    /**
     * The form values, keyed by the property names (FillApplicationGeneralSettings).
     *
     * @return array<string, mixed>
     */
    private function formValues(): array
    {
        return [
            'name' => $this->name,
            'description' => $this->description,
            'fqdn' => $this->fqdn,
            'gitRepository' => $this->gitRepository,
            'gitBranch' => $this->gitBranch,
            'gitCommitSha' => $this->gitCommitSha,
            'installCommand' => $this->installCommand,
            'buildCommand' => $this->buildCommand,
            'startCommand' => $this->startCommand,
            'buildPack' => $this->buildPack,
            'staticImage' => $this->staticImage,
            'baseDirectory' => $this->baseDirectory,
            'publishDirectory' => $this->publishDirectory,
            'portsExposes' => $this->portsExposes,
            'portsMappings' => $this->portsMappings,
            'customNetworkAliases' => $this->customNetworkAliases,
            'dockerfile' => $this->dockerfile,
            'dockerfileLocation' => $this->dockerfileLocation,
            'dockerfileTargetBuild' => $this->dockerfileTargetBuild,
            'dockerRegistryImageName' => $this->dockerRegistryImageName,
            'dockerRegistryImageTag' => $this->dockerRegistryImageTag,
            'dockerComposeLocation' => $this->dockerComposeLocation,
            'dockerComposeRaw' => $this->dockerComposeRaw,
            'dockerComposeCustomStartCommand' => $this->dockerComposeCustomStartCommand,
            'dockerComposeCustomBuildCommand' => $this->dockerComposeCustomBuildCommand,
            'customLabels' => is_null($this->customLabels) ? null : (string) $this->customLabels,
            'customDockerRunOptions' => $this->customDockerRunOptions,
            'customDockerBuildOptions' => $this->customDockerBuildOptions,
            'preDeploymentCommand' => $this->preDeploymentCommand,
            'preDeploymentCommandContainer' => $this->preDeploymentCommandContainer,
            'postDeploymentCommand' => $this->postDeploymentCommand,
            'postDeploymentCommandContainer' => $this->postDeploymentCommandContainer,
            'customNginxConfiguration' => $this->customNginxConfiguration,
            'isHttpBasicAuthEnabled' => $this->isHttpBasicAuthEnabled,
            'httpBasicAuthUsername' => $this->httpBasicAuthUsername,
            'httpBasicAuthPassword' => $this->httpBasicAuthPassword,
            'httpBasicAuthHashAlgorithm' => $this->httpBasicAuthHashAlgorithm,
            'httpBasicAuthBcryptCost' => $this->httpBasicAuthBcryptCost,
            'httpBasicAuthArgon2idMemoryCost' => $this->httpBasicAuthArgon2idMemoryCost,
            'httpBasicAuthArgon2idTimeCost' => $this->httpBasicAuthArgon2idTimeCost,
            'ipAllowlist' => $this->ipAllowlist,
            'watchPaths' => $this->watchPaths,
            'redirect' => $this->redirect,
            'isStatic' => $this->isStatic,
            'isSpa' => $this->isSpa,
            'isBuildServerEnabled' => $this->isBuildServerEnabled,
            'isPreserveRepositoryEnabled' => $this->isPreserveRepositoryEnabled,
            'isContainerLabelEscapeEnabled' => $this->isContainerLabelEscapeEnabled,
            'isContainerLabelReadonlyEnabled' => $this->isContainerLabelReadonlyEnabled,
        ];
    }

    public function setSiteType(): void
    {
        $this->isStatic = $this->siteType !== 'dynamic';
        $this->isSpa = $this->siteType === 'spa';
        $this->instantSave();
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->application);

            if ($this->switchToManagedLabelsNeedsConfirmation()) {
                return;
            }
            $this->labelHostsLostOnManagedLabels = [];

            // The credential fields appear only now. Without credentials the proxy gets no authentication labels, so a saved
            // setting would show a public application as protected.
            if ($this->isHttpBasicAuthEnabled && ! $this->application->is_http_basic_auth_enabled && (blank($this->httpBasicAuthUsername) || blank($this->httpBasicAuthPassword))) {
                $this->dispatch('info', 'Enter a username and a password, then save to turn on HTTP basic authentication.');

                return;
            }

            $oldPortsExposes = $this->application->ports_exposes;
            $oldIsContainerLabelEscapeEnabled = $this->application->settings->is_container_label_escape_enabled;
            $oldIsPreserveRepositoryEnabled = $this->application->settings->is_preserve_repository_enabled;
            $oldIsSpa = $this->application->settings->is_spa;
            $oldIsHttpBasicAuthEnabled = $this->application->is_http_basic_auth_enabled;

            $this->syncData(toModel: true);

            if ($oldIsSpa !== $this->isSpa) {
                $this->generateNginxConfiguration($this->isSpa ? 'spa' : 'static');
            }
            if ($oldIsHttpBasicAuthEnabled !== $this->isHttpBasicAuthEnabled || $this->application->isDirty(['http_basic_auth_hash_algorithm', 'http_basic_auth_bcrypt_cost', 'http_basic_auth_argon2id_memory_cost', 'http_basic_auth_argon2id_time_cost'])) {
                $this->application->save();
            }

            $this->dispatch('success', 'Settings saved.');
            $this->application->refresh();

            $this->syncData();

            // If port_exposes changed, reset default labels
            if ($oldPortsExposes !== $this->portsExposes || $oldIsContainerLabelEscapeEnabled !== $this->isContainerLabelEscapeEnabled) {
                $this->resetDefaultLabels(false);
            }
            if ($oldIsPreserveRepositoryEnabled !== $this->isPreserveRepositoryEnabled) {
                if ($this->isPreserveRepositoryEnabled === false) {
                    $this->application->fileStorages->each(function ($storage) {
                        $storage->is_based_on_git = $this->isPreserveRepositoryEnabled;
                        $storage->save();
                    });
                }
            }
            if ($this->isContainerLabelReadonlyEnabled) {
                $this->resetDefaultLabels(false);
            }
            if ($oldPortsExposes !== $this->portsExposes) {
                $this->dispatch('applicationNetworkingUpdated')->to(InternalAccess::class);
            }
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            // Remove rejected values from the model, so a later action cannot save them. The form keeps the typed values.
            $this->application->refresh();

            return handleError($e, $this);
        }
    }

    public function loadComposeFile($isInit = false, $showToast = true, ?string $restoreBaseDirectory = null, ?string $restoreDockerComposeLocation = null)
    {
        try {
            $this->authorize('update', $this->application);

            if ($isInit && $this->application->docker_compose_raw) {
                return;
            }

            ['parsedServices' => $this->parsedServices, 'initialDockerComposeLocation' => $this->initialDockerComposeLocation] = $this->application->loadComposeFile($isInit, $restoreBaseDirectory, $restoreDockerComposeLocation);
            if (is_null($this->parsedServices)) {
                $showToast && $this->dispatch('error', 'Failed to parse your docker-compose file. Please check the syntax and try again.');

                return;
            }
            $this->showLoadedComposeFile();

            $showToast && $this->dispatch('success', 'Docker compose file loaded.');
            $this->dispatch('compose_loaded');
            $this->dispatch('storageCountsChanged')->to(Storage::class);
            $this->dispatch('refreshEnvs')->to(All::class);
        } catch (\Throwable $e) {
            // Refresh model to get restored values from Application::loadComposeFile
            $this->application->refresh();
            // Sync restored values back to component properties for UI update

            $this->syncData();

            return handleError($e, $this);
        } finally {
            $this->initLoadingCompose = false;
        }
    }

    /**
     * Shows a Compose file that the heading loaded while this form is open.
     */
    public function syncLoadedComposeFile(): void
    {
        $this->authorize('update', $this->application);

        $this->application->refresh();
        $this->parsedServices = $this->application->parse();
        $this->showLoadedComposeFile();
    }

    private function showLoadedComposeFile(): void
    {
        $this->parsedServices = redactLockedValuesInGeneratedCompose($this->parsedServices, $this->application);

        // Refresh parsedServiceDomains to reflect any changes in docker_compose_domains
        $this->application->refresh();

        // Sync the docker_compose_raw from the model to the component property
        // This ensures the Monaco editor displays the loaded compose file
        $this->syncData();

        $this->parsedServiceDomains = $this->application->docker_compose_domains ? json_decode($this->application->docker_compose_domains, true) : [];
        // Convert service names with dots and dashes to use underscores for HTML form binding
        $this->parsedServiceDomains = $this->sanitizeParsedServiceDomainsForForm($this->parsedServiceDomains);
    }

    public function updatedIsStatic($value)
    {
        if ($value) {
            $this->generateNginxConfiguration();
        }
    }

    public function updatedBuildPack()
    {
        // Check if user has permission to update
        try {
            $this->authorize('update', $this->application);
        } catch (AuthorizationException $e) {
            // User doesn't have permission, revert the change and return
            $this->application->refresh();
            $this->syncData();

            return;
        }

        // Sync property to model before checking/modifying
        try {
            $this->syncData(toModel: true);
        } catch (\Throwable $e) {
            $this->application->refresh();
            $this->syncData();

            return handleError($e, $this);
        }

        if ($this->buildPack !== 'nixpacks' && $this->buildPack !== 'railpack') {
            $this->isStatic = false;
            $this->application->settings->is_static = false;
            $this->saveApplicationSettingsWithAudit($this->application);
        } else {
            $this->resetDefaultLabels(false);
        }
        if ($this->buildPack === 'dockercompose') {
            if (blank($this->dockerComposeLocation)) {
                $this->dockerComposeLocation = '/docker-compose.yaml';
                $this->application->docker_compose_location = $this->dockerComposeLocation;
            }
        }
        if ($this->buildPack === 'static') {
            $this->portsExposes = '80';
            $this->application->ports_exposes = '80';
            $this->resetDefaultLabels(false);
            $this->generateNginxConfiguration();
        }
        $this->submit();
        $this->dispatch('buildPackUpdated');
    }

    public function getWildcardDomain()
    {
        try {
            $this->authorize('update', $this->application);

            $server = data_get($this->application, 'destination.server');
            if ($server) {
                $fqdn = generateUrl(server: $server, random: $this->application->uuid);
                $this->fqdn = $fqdn;
                $this->syncData(toModel: true);
                $this->application->save();
                $this->application->refresh();
                $this->syncData();
                $this->resetDefaultLabels();
                $this->dispatch('success', 'Wildcard domain generated.');
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Returns a presigned URL that uploads a new version of this archive site straight to the upload storage of the instance.
     *
     * @return array{upload_id: string, url: string, headers: array<string, string>, expires_at: string}|null
     */
    public function prepareS3ArchiveUpload(): ?array
    {
        try {
            return DeployStaticArchiveVersion::prepareS3Upload(auth()->user(), $this->application);
        } catch (\Throwable $e) {
            handleError($e, $this);

            return null;
        }
    }

    /**
     * Deploys an archive that the dropzone staged as a new version of this archive site.
     */
    public function deployUpload(string $uploadId)
    {
        try {
            $result = DeployStaticArchiveVersion::run(auth()->user(), $this->application, $uploadId);
            if (blank($result['deployment_uuid'])) {
                $this->dispatch('error', $result['message'] ?? 'The deployment could not be queued.');

                return;
            }

            return redirectRoute($this, 'project.application.deployment.show', [
                'project_uuid' => $this->application->environment->project->uuid,
                'environment_uuid' => $this->application->environment->uuid,
                'application_uuid' => $this->application->uuid,
                'deployment_uuid' => $result['deployment_uuid'],
            ]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function generateNginxConfiguration($type = 'static')
    {
        try {
            $this->authorize('update', $this->application);

            $this->customNginxConfiguration = defaultNginxConfiguration($type);
            $this->syncData(toModel: true);
            $this->application->save();
            $this->application->refresh();
            $this->syncData();
            $this->dispatch('success', 'Nginx configuration generated.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Coolify makes the labels from the domains. Hosts that only the manual labels route stop working, so ask first.
     */
    private function switchToManagedLabelsNeedsConfirmation(): bool
    {
        if ($this->managedLabelsSwitchConfirmed || ! $this->isContainerLabelReadonlyEnabled || $this->application->settings->is_container_label_readonly_enabled) {
            return false;
        }

        $lost = ReadApplicationGeneralSettings::labelHostsLostOnManagedLabels($this->application);
        if ($lost === []) {
            return false;
        }

        $this->labelHostsLostOnManagedLabels = $lost;
        $this->isContainerLabelReadonlyEnabled = false;

        return true;
    }

    public function confirmManagedLabels(): void
    {
        $this->authorize('update', $this->application);

        $this->managedLabelsSwitchConfirmed = true;
        $this->isContainerLabelReadonlyEnabled = true;
        $this->instantSave();
    }

    public function cancelManagedLabels(): void
    {
        $this->labelHostsLostOnManagedLabels = [];
    }

    public function resetDefaultLabels($manualReset = false)
    {
        $this->authorize('update', $this->application);

        try {
            if (! $this->isContainerLabelReadonlyEnabled && ! $manualReset) {
                return;
            }
            $this->customLabels = GenerateApplicationLabels::run($this->application);
            $this->application->refresh();
            $this->syncData();
            // The labels come from the saved Compose file, so parse it again. Reading it from the repository
            // again would clone the repository on each save; `Reload Compose` reads new content.
            if ($this->buildPack === 'dockercompose' && filled($this->application->docker_compose_raw)) {
                $this->syncLoadedComposeFile();
            }
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Runs a DNS lookup for each domain. Only submit() calls it, after it authorizes and validates the domains, so it
     * is not a public Livewire action.
     */
    private function checkFqdns(bool $showToaster = true): bool
    {
        if ($this->fqdn) {
            $domains = str($this->fqdn)->trim()->explode(',');
            if ($this->application->additional_servers->count() === 0) {
                foreach ($domains as $domain) {
                    if (! validateDNSEntry($domain, $this->application->destination->server)) {
                        $server = $this->application->destination->server;
                        $target = serverDnsTargetIp($server) ?? $server->ip;
                        $guidance = dnsMismatchGuidanceMessage($target, $target);
                        $showToaster && $this->dispatch('error', 'Validating DNS failed.', "{$guidance}<br><br>Check this <a target='_blank' class='underline dark:text-white' href='https://coolify.io/docs/knowledge-base/dns-configuration'>documentation</a> for further help.");
                    }
                }
            }

            // Check for domain conflicts if not forcing save
            if (! $this->forceSaveDomains) {
                $result = checkDomainUsage(resource: $this->application);
                if ($result['hasConflicts']) {
                    $this->domainConflicts = $result['conflicts'];
                    $this->showDomainConflictModal = true;

                    return false;
                }
            } else {
                // Reset the force flag after using it
                $this->forceSaveDomains = false;
            }

            $this->fqdn = $domains->implode(',');
            $this->application->fqdn = $this->fqdn;
            $this->resetDefaultLabels(false);
        }

        return true;
    }

    public function confirmDomainUsage()
    {
        $this->forceSaveDomains = true;
        $this->showDomainConflictModal = false;
        $this->submit();
    }

    public function setRedirect()
    {
        $this->authorize('update', $this->application);

        try {
            $this->application->redirect = $this->redirect;
            $has_www = collect($this->application->fqdns)->filter(fn ($fqdn) => str($fqdn)->contains('www.'))->count();
            if ($has_www === 0 && $this->application->redirect === 'www') {
                $server = $this->application->destination?->server;
                $target = $server ? (serverDnsTargetIp($server) ?? $server->ip) : null;
                $dnsHint = dnsMismatchGuidanceMessage($target, $target);
                $this->dispatch('error', "You want to redirect to www, but you do not have a www domain set.<br><br>Please add www to your domain list ({$dnsHint}).");

                return;
            }
            $this->application->save();
            $this->resetDefaultLabels();
            $this->dispatch('success', 'Redirect updated.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function submit($showToaster = true)
    {
        try {
            $this->authorize('update', $this->application);
            $dnsCleanup = app(ManagedDnsRecordCleanup::class);
            $previousDnsHostnames = $dnsCleanup->hostnamesOf($this->application->fresh() ?? $this->application);

            $this->resetErrorBag();

            $this->portsExposes = str($this->portsExposes)->replace(' ', '')->trim()->toString() ?: null;
            if ($this->portsMappings) {
                $this->portsMappings = str($this->portsMappings)->replace(' ', '')->trim()->toString();
            }

            $this->validate();

            $oldPortsExposes = $this->application->ports_exposes;
            $oldCustomNetworkAliases = $this->application->custom_network_aliases;
            $oldIsContainerLabelEscapeEnabled = $this->application->settings->is_container_label_escape_enabled;
            $oldDockerComposeLocation = $this->initialDockerComposeLocation;
            $oldBaseDirectory = $this->application->base_directory;

            $fqdnChanged = $this->fqdn !== $this->application->fqdn;
            if ($fqdnChanged) {
                $this->fqdn = ValidationPatterns::normalizeApplicationDomains($this->fqdn);
            }

            $warning = sslipDomainWarning($this->fqdn);
            if ($warning) {
                $this->dispatch('warning', __('warning.sslipdomain'));
            }

            try {
                $this->syncData(toModel: true);
            } catch (ValidationException $e) {
                // Remove the rejected values from the model, but keep the typed values in the form, so the user can correct them.
                $this->application->refresh();
                $this->setErrorBag($e->validator->errors());

                return;
            }

            if ($this->application->isDirty('redirect')) {
                $this->setRedirect();
            }
            if ($this->application->isDirty('dockerfile')) {
                $this->application->parseHealthcheckFromDockerfile($this->application->dockerfile);
            }

            if (! $this->checkFqdns()) {
                return; // Stop if there are conflicts and user hasn't confirmed
            }

            // Normalize paths BEFORE validation
            if ($this->baseDirectory && $this->baseDirectory !== '/') {
                $this->baseDirectory = rtrim($this->baseDirectory, '/');
                $this->application->base_directory = $this->baseDirectory;
            }
            if ($this->publishDirectory && $this->publishDirectory !== '/') {
                $this->publishDirectory = rtrim($this->publishDirectory, '/');
                $this->application->publish_directory = $this->publishDirectory;
            }

            // Validate docker compose file path BEFORE saving to database
            // This prevents invalid paths from being persisted when validation fails
            if ($this->buildPack === 'dockercompose' &&
                ($oldDockerComposeLocation !== $this->dockerComposeLocation ||
                 $oldBaseDirectory !== $this->baseDirectory)) {
                // Pass original values to loadComposeFile so it can restore them on failure
                // The finally block in Application::loadComposeFile will save these original
                // values if validation fails, preventing invalid paths from being persisted
                $compose_return = $this->loadComposeFile(
                    isInit: false,
                    showToast: false,
                    restoreBaseDirectory: $oldBaseDirectory,
                    restoreDockerComposeLocation: $oldDockerComposeLocation
                );
                if ($compose_return instanceof Event) {
                    // Validation failed - restore original values to component properties
                    $this->baseDirectory = $oldBaseDirectory;
                    $this->dockerComposeLocation = $oldDockerComposeLocation;
                    // The model was saved by loadComposeFile's finally block with original values
                    // Refresh to sync component with database state
                    $this->application->refresh();

                    return;
                }
            }

            $this->application->save();
            if (! $this->customLabels && $this->application->destination->server->proxyType() !== 'NONE' && ! $this->application->settings->is_container_label_readonly_enabled) {
                $this->customLabels = GenerateApplicationLabels::run($this->application);
            }

            if ($oldPortsExposes !== $this->portsExposes || $oldIsContainerLabelEscapeEnabled !== $this->isContainerLabelEscapeEnabled) {
                $this->resetDefaultLabels();
            }
            if ($this->buildPack === 'dockerimage') {
                $this->validate([
                    'dockerRegistryImageName' => ValidationPatterns::dockerImageNameRules(required: true),
                ]);
            }

            if ($this->customDockerRunOptions) {
                $this->customDockerRunOptions = str($this->customDockerRunOptions)->trim()->toString();
                $this->application->custom_docker_run_options = $this->customDockerRunOptions;
            }
            if ($this->dockerfile) {
                $port = get_port_from_dockerfile($this->dockerfile);
                if ($port && ! $this->portsExposes) {
                    $this->portsExposes = $port;
                    $this->application->ports_exposes = $port;
                }
            }
            if ($this->buildPack === 'dockercompose') {
                foreach ($this->parsedServiceDomains as $serviceName => $service) {
                    $this->parsedServiceDomains[$serviceName]['domain'] = ValidationPatterns::normalizeApplicationDomains(data_get($service, 'domain'));
                }
                $originalDomains = $this->composeDomainsForStorage();
                $this->application->docker_compose_domains = json_encode($originalDomains);
                if ($this->application->isDirty('docker_compose_domains')) {
                    foreach ($originalDomains as $service) {
                        $domain = data_get($service, 'domain');
                        if ($domain) {
                            if (! validateDNSEntry($domain, $this->application->destination->server)) {
                                $server = $this->application->destination->server;
                                $target = serverDnsTargetIp($server) ?? $server->ip;
                                $guidance = dnsMismatchGuidanceMessage($target, $target);
                                $showToaster && $this->dispatch('error', 'Validating DNS failed.', "{$guidance}<br><br>Check this <a target='_blank' class='underline dark:text-white' href='https://coolify.io/docs/knowledge-base/dns-configuration'>documentation</a> for further help.");
                            }
                        }
                    }
                    // Check for domain conflicts if not forcing save
                    if (! $this->forceSaveDomains) {
                        $result = checkDomainUsage(resource: $this->application);
                        if ($result['hasConflicts']) {
                            $this->domainConflicts = $result['conflicts'];
                            $this->showDomainConflictModal = true;

                            return;
                        }
                    } else {
                        // Reset the force flag after using it
                        $this->forceSaveDomains = false;
                    }

                    $this->application->save();
                    $this->resetDefaultLabels();
                }
            }
            $this->application->custom_labels = base64_encode($this->customLabels);
            $this->application->save();
            $this->application->refresh();
            $this->dispatch('name-changed', uuid: $this->application->uuid, name: $this->application->name);
            $dnsCleanup->queueReleaseOfRemovedHostnames($this->application, $previousDnsHostnames, $this->application->team()->id);
            app(ResourceDnsRecords::class)->queueAutomaticRecords($this->application, $previousDnsHostnames);
            $this->syncData();
            if ($oldPortsExposes !== $this->application->ports_exposes || $oldCustomNetworkAliases !== $this->application->custom_network_aliases) {
                $this->dispatch('applicationNetworkingUpdated')->to(InternalAccess::class);
            }
            $this->networkingModalOpen = false;
            $showToaster && ! $warning && $this->dispatch('success', 'Application settings updated!');
        } catch (\Throwable $e) {
            $this->application->refresh();
            $this->syncData();

            return handleError($e, $this);
        } finally {
            $this->dispatch('configurationChanged');
        }
    }

    public function getDetectedPortInfoProperty(): ?array
    {
        return ReadApplicationGeneralSettings::detectedPortInfo($this->application);
    }

    public function getDockerComposeBuildCommandPreviewProperty(): string
    {
        return ReadApplicationGeneralSettings::composeBuildCommandPreview($this->application, $this->dockerComposeCustomBuildCommand, $this->baseDirectory, $this->dockerComposeLocation);
    }

    public function getDockerComposeStartCommandPreviewProperty(): string
    {
        return ReadApplicationGeneralSettings::composeStartCommandPreview($this->dockerComposeCustomStartCommand, $this->baseDirectory, $this->dockerComposeLocation);
    }

    private function composeDomainsForStorage(): array
    {
        return rekeyComposeDomainsToServiceNames(
            $this->parsedServiceDomains,
            collect(data_get($this->parsedServices, 'services', []))->keys(),
        );
    }

    /**
     * Collapse domain map keys to underscore form keys for Livewire/HTML binding.
     *
     * @param  array<string, mixed>  $domains
     * @return array<string, mixed>
     */
    private function sanitizeParsedServiceDomainsForForm(array $domains): array
    {
        return ReadApplicationGeneralSettings::composeDomainsForForm($domains);
    }
}
