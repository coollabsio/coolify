<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Models\User;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Services\Dns\ResourceDnsRecords;
use App\Support\ValidationPatterns;
use App\Traits\AuditsApplicationSettings;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Throwable;

/**
 * The save flows of the General form of an application for the Svelte UI (Sections\ApplicationGeneralSection), in the
 * same order and with the same side effects as Livewire Project\Application\General: submit(), instantSave(),
 * updatedBuildPack(), generateNginxConfiguration(), resetDefaultLabels(), and loadComposeFile(). Both use the same
 * validation, read, fill, and label actions (ValidateApplicationGeneralSettings, ReadApplicationGeneralSettings,
 * FillApplicationGeneralSettings, GenerateApplicationLabels).
 *
 * `$data` mirrors the Livewire properties: after each flow it holds what the Livewire properties would hold, and
 * `$toasts` holds what Livewire would dispatch as toasts. The caller authorizes `update` first.
 */
class SaveApplicationGeneralSettings
{
    use AuditsApplicationSettings;

    /** @var list<array{0: 'success'|'error'|'info'|'warning', 1: string, 2?: string}> */
    public array $toasts = [];

    /** @var array<string, string> Field errors (Livewire addError / setErrorBag). */
    public array $fieldErrors = [];

    /** @var list<array<string, mixed>>|null The conflicts of the domain conflict dialog. */
    public ?array $domainConflicts = null;

    /** @var list<string> The hosts of the "Switch to labels managed by Coolify?" dialog. */
    public array $labelHostsLostOnManagedLabels = [];

    /** True when the Networking dialog closes (Livewire networkingModalOpen = false). */
    public bool $networkingSaved = false;

    /** @var array<string, mixed> */
    private array $parsedServiceDomains;

    private mixed $parsedServices = null;

    private ?string $initialDockerComposeLocation;

    /**
     * @param  array<string, mixed>  $data  The form values (the Livewire properties).
     */
    public function __construct(private Application $application, private User $user, public array $data)
    {
        $this->initialDockerComposeLocation = $application->docker_compose_location;
        $this->parsedServiceDomains = ReadApplicationGeneralSettings::composeDomainsForForm(
            $application->docker_compose_domains ? (json_decode($application->docker_compose_domains, true) ?? []) : []
        );
    }

    /**
     * General::submit().
     */
    public function submit(bool $forceSaveDomains = false, bool $showToaster = true): void
    {
        $application = $this->application;
        try {
            $dnsCleanup = app(ManagedDnsRecordCleanup::class);
            $previousDnsHostnames = $dnsCleanup->hostnamesOf($application->fresh() ?? $application);
            $this->fieldErrors = [];

            $this->data['portsExposes'] = str($this->data['portsExposes'])->replace(' ', '')->trim()->toString() ?: null;
            if ($this->data['portsMappings']) {
                $this->data['portsMappings'] = str($this->data['portsMappings'])->replace(' ', '')->trim()->toString();
            }

            $this->validate();

            $oldPortsExposes = $application->ports_exposes;
            $oldCustomNetworkAliases = $application->custom_network_aliases;
            $oldIsContainerLabelEscapeEnabled = $application->settings->is_container_label_escape_enabled;
            $oldDockerComposeLocation = $this->initialDockerComposeLocation;
            $oldBaseDirectory = $application->base_directory;

            if ($this->data['fqdn'] !== $application->fqdn) {
                $this->data['fqdn'] = ValidationPatterns::normalizeApplicationDomains($this->data['fqdn']);
            }

            $warning = sslipDomainWarning($this->data['fqdn']);
            if ($warning) {
                $this->toasts[] = ['warning', 'Warning', __('warning.sslipdomain')];
            }

            try {
                $this->syncToModel();
            } catch (ValidationException) {
                // Remove the rejected values from the model, but keep the typed values in the form, so the user can correct them.
                $application->refresh();

                return;
            }

            if ($application->isDirty('dockerfile')) {
                $application->parseHealthcheckFromDockerfile($application->dockerfile);
            }

            if (! $this->checkFqdns($forceSaveDomains, $showToaster)) {
                return;
            }

            // Normalize paths BEFORE validation
            if ($this->data['baseDirectory'] && $this->data['baseDirectory'] !== '/') {
                $this->data['baseDirectory'] = rtrim($this->data['baseDirectory'], '/');
                $application->base_directory = $this->data['baseDirectory'];
            }
            if ($this->data['publishDirectory'] && $this->data['publishDirectory'] !== '/') {
                $this->data['publishDirectory'] = rtrim($this->data['publishDirectory'], '/');
                $application->publish_directory = $this->data['publishDirectory'];
            }

            // Validate the Compose file path before it is saved. Application::loadComposeFile restores the original
            // values when the file cannot be loaded.
            if ($this->data['buildPack'] === 'dockercompose'
                && ($oldDockerComposeLocation !== $this->data['dockerComposeLocation'] || $oldBaseDirectory !== $this->data['baseDirectory'])) {
                $loaded = $this->loadComposeFile(
                    isInit: false,
                    showToast: false,
                    restoreBaseDirectory: $oldBaseDirectory,
                    restoreDockerComposeLocation: $oldDockerComposeLocation
                );
                if (! $loaded) {
                    $this->data['baseDirectory'] = $oldBaseDirectory;
                    $this->data['dockerComposeLocation'] = $oldDockerComposeLocation;
                    $application->refresh();

                    return;
                }
            }

            $application->save();
            if (! $this->data['customLabels'] && $application->destination->server->proxyType() !== 'NONE' && ! $application->settings->is_container_label_readonly_enabled) {
                $this->data['customLabels'] = GenerateApplicationLabels::run($application);
            }

            if ($oldPortsExposes !== $this->data['portsExposes'] || $oldIsContainerLabelEscapeEnabled !== $this->data['isContainerLabelEscapeEnabled']) {
                $this->resetDefaultLabels();
            }
            if ($this->data['buildPack'] === 'dockerimage') {
                Validator::make(
                    ['dockerRegistryImageName' => $this->data['dockerRegistryImageName']],
                    ['dockerRegistryImageName' => ValidationPatterns::dockerImageNameRules(required: true)],
                    ValidateApplicationGeneralSettings::messages(),
                    ValidateApplicationGeneralSettings::attributes(),
                )->validate();
            }

            if ($this->data['customDockerRunOptions']) {
                $this->data['customDockerRunOptions'] = str($this->data['customDockerRunOptions'])->trim()->toString();
                $application->custom_docker_run_options = $this->data['customDockerRunOptions'];
            }
            if ($this->data['dockerfile']) {
                $port = get_port_from_dockerfile($this->data['dockerfile']);
                if ($port && ! $this->data['portsExposes']) {
                    $this->data['portsExposes'] = $port;
                    $application->ports_exposes = $port;
                }
            }
            if ($this->data['buildPack'] === 'dockercompose') {
                foreach ($this->parsedServiceDomains as $serviceName => $service) {
                    $this->parsedServiceDomains[$serviceName]['domain'] = ValidationPatterns::normalizeApplicationDomains(data_get($service, 'domain'));
                }
                $originalDomains = rekeyComposeDomainsToServiceNames(
                    $this->parsedServiceDomains,
                    collect(data_get($this->parsedServices(), 'services', []))->keys(),
                );
                $application->docker_compose_domains = json_encode($originalDomains);
                if ($application->isDirty('docker_compose_domains')) {
                    foreach ($originalDomains as $service) {
                        $domain = data_get($service, 'domain');
                        if ($domain && ! validateDNSEntry($domain, $application->destination->server)) {
                            $showToaster && $this->toasts[] = $this->dnsFailedToast();
                        }
                    }
                    if (! $forceSaveDomains) {
                        $result = checkDomainUsage(resource: $application);
                        if ($result['hasConflicts']) {
                            $this->domainConflicts = $result['conflicts'];

                            return;
                        }
                    }

                    $application->save();
                    $this->resetDefaultLabels();
                }
            }
            $application->custom_labels = base64_encode((string) $this->data['customLabels']);
            $application->save();
            $application->refresh();
            $dnsCleanup->queueReleaseOfRemovedHostnames($application, $previousDnsHostnames, $application->team()->id);
            app(ResourceDnsRecords::class)->queueAutomaticRecords($application, $previousDnsHostnames);
            $this->syncFromModel();
            $this->networkingSaved = true;
            $showToaster && ! $warning && $this->toasts[] = ['success', 'Success', 'Application settings updated!'];
        } catch (Throwable $e) {
            $application->refresh();
            $this->syncFromModel();
            $this->toasts[] = $this->errorToast($e);
        }
    }

    /**
     * General::instantSave() and confirmManagedLabels() ($managedLabelsSwitchConfirmed).
     */
    public function instantSave(bool $managedLabelsSwitchConfirmed = false): void
    {
        $application = $this->application;
        try {
            if ($this->switchToManagedLabelsNeedsConfirmation($managedLabelsSwitchConfirmed)) {
                return;
            }
            $this->labelHostsLostOnManagedLabels = [];

            if ($this->data['isHttpBasicAuthEnabled'] && ! $application->is_http_basic_auth_enabled && (blank($this->data['httpBasicAuthUsername']) || blank($this->data['httpBasicAuthPassword']))) {
                $this->toasts[] = ['info', 'Info', 'Enter a username and a password, then save to turn on HTTP basic authentication.'];

                return;
            }

            $oldPortsExposes = $application->ports_exposes;
            $oldIsContainerLabelEscapeEnabled = $application->settings->is_container_label_escape_enabled;
            $oldIsPreserveRepositoryEnabled = $application->settings->is_preserve_repository_enabled;
            $oldIsSpa = $application->settings->is_spa;
            $oldIsHttpBasicAuthEnabled = $application->is_http_basic_auth_enabled;

            $this->syncToModel();

            if ($oldIsSpa !== $this->data['isSpa']) {
                $this->generateNginxConfiguration($this->data['isSpa'] ? 'spa' : 'static');
            }
            if ($oldIsHttpBasicAuthEnabled !== $this->data['isHttpBasicAuthEnabled'] || $application->isDirty(['http_basic_auth_hash_algorithm', 'http_basic_auth_bcrypt_cost', 'http_basic_auth_argon2id_memory_cost', 'http_basic_auth_argon2id_time_cost'])) {
                $application->save();
            }

            $this->toasts[] = ['success', 'Success', 'Settings saved.'];
            $application->refresh();

            $this->syncFromModel();

            if ($oldPortsExposes !== $this->data['portsExposes'] || $oldIsContainerLabelEscapeEnabled !== $this->data['isContainerLabelEscapeEnabled']) {
                $this->resetDefaultLabels();
            }
            if ($oldIsPreserveRepositoryEnabled !== $this->data['isPreserveRepositoryEnabled'] && $this->data['isPreserveRepositoryEnabled'] === false) {
                $application->fileStorages->each(function ($storage) {
                    $storage->is_based_on_git = false;
                    $storage->save();
                });
            }
            if ($this->data['isContainerLabelReadonlyEnabled']) {
                $this->resetDefaultLabels();
            }
        } catch (Throwable $e) {
            // Remove rejected values from the model, so a later action cannot save them. The form keeps the typed values.
            $application->refresh();
            $this->toasts[] = $this->errorToast($e);
        }
    }

    /**
     * General::updatedBuildPack(): the Build strategy listbox.
     */
    public function changeBuildPack(): void
    {
        $application = $this->application;
        try {
            $this->syncToModel();
        } catch (Throwable $e) {
            $application->refresh();
            $this->syncFromModel();
            $this->toasts[] = $this->errorToast($e);

            return;
        }

        if ($this->data['buildPack'] !== 'nixpacks' && $this->data['buildPack'] !== 'railpack') {
            $this->data['isStatic'] = false;
            $application->settings->is_static = false;
            $this->saveApplicationSettingsWithAudit($application);
        } else {
            $this->resetDefaultLabels();
        }
        if ($this->data['buildPack'] === 'dockercompose' && blank($this->data['dockerComposeLocation'])) {
            $this->data['dockerComposeLocation'] = '/docker-compose.yaml';
            $application->docker_compose_location = $this->data['dockerComposeLocation'];
        }
        if ($this->data['buildPack'] === 'static') {
            $this->data['portsExposes'] = '80';
            $application->ports_exposes = '80';
            $this->resetDefaultLabels();
            $this->generateNginxConfiguration();
        }
        $this->submit();
    }

    /**
     * General::generateNginxConfiguration().
     */
    public function generateNginxConfiguration(string $type = 'static'): void
    {
        try {
            $this->data['customNginxConfiguration'] = defaultNginxConfiguration($type);
            $this->syncToModel();
            $this->application->save();
            $this->application->refresh();
            $this->syncFromModel();
            $this->toasts[] = ['success', 'Success', 'Nginx configuration generated.'];
        } catch (Throwable $e) {
            $this->toasts[] = $this->errorToast($e);
        }
    }

    /**
     * General::resetDefaultLabels(): regenerates the labels when Coolify manages them, or always on a manual reset.
     */
    public function resetDefaultLabels(bool $manualReset = false): void
    {
        try {
            if (! $this->data['isContainerLabelReadonlyEnabled'] && ! $manualReset) {
                return;
            }
            $this->data['customLabels'] = GenerateApplicationLabels::run($this->application);
            $this->application->refresh();
            $this->syncFromModel();
            // The labels come from the saved Compose file, so parse it again. Reading it from the repository
            // again would clone the repository on each save; `Reload Compose` reads new content.
            if ($this->data['buildPack'] === 'dockercompose' && filled($this->application->docker_compose_raw)) {
                $this->parsedServices = $this->application->parse();
                $this->application->refresh();
                $this->syncFromModel();
                $this->parsedServiceDomains = ReadApplicationGeneralSettings::composeDomainsForForm(
                    $this->application->docker_compose_domains ? (json_decode($this->application->docker_compose_domains, true) ?? []) : []
                );
            }
        } catch (Throwable $e) {
            $this->toasts[] = $this->errorToast($e);
        }
    }

    /**
     * General::loadComposeFile(). Returns false when loading failed with an error (the Livewire Event return value).
     */
    public function loadComposeFile(bool $isInit = false, bool $showToast = true, ?string $restoreBaseDirectory = null, ?string $restoreDockerComposeLocation = null): bool
    {
        try {
            if ($isInit && $this->application->docker_compose_raw) {
                return true;
            }

            ['parsedServices' => $this->parsedServices, 'initialDockerComposeLocation' => $this->initialDockerComposeLocation] = $this->application->loadComposeFile($isInit, $restoreBaseDirectory, $restoreDockerComposeLocation);
            if (is_null($this->parsedServices)) {
                $showToast && $this->toasts[] = ['error', 'Error', 'Failed to parse your docker-compose file. Please check the syntax and try again.'];

                return true;
            }
            $this->application->refresh();
            $this->syncFromModel();
            $this->parsedServiceDomains = ReadApplicationGeneralSettings::composeDomainsForForm(
                $this->application->docker_compose_domains ? (json_decode($this->application->docker_compose_domains, true) ?? []) : []
            );

            $showToast && $this->toasts[] = ['success', 'Success', 'Docker compose file loaded.'];

            return true;
        } catch (Throwable $e) {
            // Refresh the model to get the values that Application::loadComposeFile restored.
            $this->application->refresh();
            $this->syncFromModel();
            $this->toasts[] = $this->errorToast($e);

            return false;
        }
    }

    /**
     * General::checkFqdns(): the DNS check of each domain and the domain conflict dialog.
     */
    private function checkFqdns(bool $forceSaveDomains, bool $showToaster): bool
    {
        if ($this->data['fqdn']) {
            $domains = str($this->data['fqdn'])->trim()->explode(',');
            if ($this->application->additional_servers->count() === 0) {
                foreach ($domains as $domain) {
                    if (! validateDNSEntry($domain, $this->application->destination->server)) {
                        $showToaster && $this->toasts[] = $this->dnsFailedToast();
                    }
                }
            }

            if (! $forceSaveDomains) {
                $result = checkDomainUsage(resource: $this->application);
                if ($result['hasConflicts']) {
                    $this->domainConflicts = $result['conflicts'];

                    return false;
                }
            }

            $this->data['fqdn'] = $domains->implode(',');
            $this->application->fqdn = $this->data['fqdn'];
            $this->resetDefaultLabels();
        }

        return true;
    }

    /**
     * General::switchToManagedLabelsNeedsConfirmation().
     */
    private function switchToManagedLabelsNeedsConfirmation(bool $confirmed): bool
    {
        if ($confirmed || ! $this->data['isContainerLabelReadonlyEnabled'] || $this->application->settings->is_container_label_readonly_enabled) {
            return false;
        }

        $lost = ReadApplicationGeneralSettings::labelHostsLostOnManagedLabels($this->application);
        if ($lost === []) {
            return false;
        }

        $this->labelHostsLostOnManagedLabels = $lost;
        $this->data['isContainerLabelReadonlyEnabled'] = false;

        return true;
    }

    private function validate(): void
    {
        ValidateApplicationGeneralSettings::run($this->application, [...$this->data, 'parsedServiceDomains' => $this->parsedServiceDomains]);
    }

    /**
     * General::syncData(toModel: true).
     */
    private function syncToModel(): void
    {
        $this->validate();
        try {
            FillApplicationGeneralSettings::run($this->application, $this->data, $this->user);
        } catch (ValidationException $e) {
            foreach ($e->validator->errors()->messages() as $field => $messages) {
                $this->fieldErrors[$field] = $messages[0];
            }

            throw $e;
        }
    }

    /**
     * General::syncData().
     */
    private function syncFromModel(): void
    {
        $this->data = [...$this->data, ...ReadApplicationGeneralSettings::run($this->application, $this->user)];
    }

    private function parsedServices(): mixed
    {
        return $this->parsedServices ??= $this->application->parse();
    }

    /**
     * @return array{0: 'error', 1: string, 2: string}
     */
    private function dnsFailedToast(): array
    {
        $server = $this->application->destination->server;
        $target = serverDnsTargetIp($server) ?? $server->ip;
        $guidance = dnsMismatchGuidanceMessage($target, $target);

        return ['error', 'Validating DNS failed.', "{$guidance}<br><br>Check this <a target='_blank' class='underline dark:text-white' href='https://coolify.io/docs/knowledge-base/dns-configuration'>documentation</a> for further help."];
    }

    /**
     * handleError() of a Livewire component: the message of the error as an error toast.
     *
     * @return array{0: 'error', 1: string, 2: string}
     */
    private function errorToast(Throwable $error): array
    {
        if ($error instanceof UniqueConstraintViolationException) {
            return ['error', 'Error', 'Duplicate entry found. Please use a different name.'];
        }

        return ['error', 'Error', $error->getMessage()];
    }
}
