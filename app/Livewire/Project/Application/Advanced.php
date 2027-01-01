<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\RefreshApplicationGpus;
use App\Actions\Application\SaveApplicationAdvancedSettings;
use App\Actions\Application\SaveApplicationCertificateResolver;
use App\Enums\ProxyTypes;
use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\ServerSetting;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Advanced extends Component
{
    use AuthorizesRequests;

    public Application $application;

    #[Validate(['boolean'])]
    public bool $isForceHttpsEnabled = false;

    #[Validate(['boolean'])]
    public bool $isGitSubmodulesEnabled = false;

    #[Validate(['boolean'])]
    public bool $isGitLfsEnabled = false;

    #[Validate(['boolean'])]
    public bool $isGitShallowCloneEnabled = false;

    #[Validate(['boolean'])]
    public bool $isAutoDeployEnabled = true;

    #[Validate(['boolean'])]
    public bool $isAutoCancelQueuedDeploymentsEnabled = true;

    #[Validate(['boolean'])]
    public bool $isAutoCancelBuildingDeploymentsEnabled = false;

    #[Validate(['boolean'])]
    public bool $disableBuildCache = false;

    #[Validate(['boolean'])]
    public bool $injectBuildArgsToDockerfile = true;

    #[Validate(['boolean'])]
    public bool $includeSourceCommitInBuild = false;

    #[Validate(['boolean'])]
    public bool $includeNetworkHostsInBuild = true;

    #[Validate(['boolean'])]
    public bool $isLogDrainEnabled = false;

    #[Validate(['boolean'])]
    public bool $isGpuEnabled = false;

    #[Validate(['string'])]
    public string $gpuDriver = '';

    #[Validate(['string', 'nullable'])]
    public ?string $gpuCount = null;

    #[Validate(['string', 'nullable'])]
    public ?string $gpuDeviceIds = null;

    #[Validate(['string', 'nullable'])]
    public ?string $gpuOptions = null;

    #[Validate(['string', 'nullable'])]
    public ?string $stopGracePeriod = null;

    public ?int $rollingUpdateDrainSeconds = DEFAULT_ROLLING_UPDATE_DRAIN_SECONDS;

    #[Validate(['boolean'])]
    public bool $isBuildServerEnabled = false;

    #[Validate(['boolean'])]
    public bool $isConsistentContainerNameEnabled = false;

    #[Validate(['nullable', 'string', 'max:255', 'regex:'.ValidationPatterns::CONTAINER_NAME_PATTERN])]
    public ?string $customInternalName = null;

    #[Validate(['string', 'nullable', 'max:'.ApplicationSetting::MAX_CONTAINER_NAME_PREFIX_LENGTH])]
    public ?string $customContainerNamePrefix = null;

    #[Validate(['boolean'])]
    public bool $isGzipEnabled = true;

    #[Validate(['boolean'])]
    public bool $isStripprefixEnabled = true;

    /** One of "server" (use the server setting), "none" (no resolver), or "custom". */
    public string $certificateResolverMode = 'server';

    public ?string $certificateResolverName = null;

    #[Validate(['boolean'])]
    public bool $isRawComposeDeploymentEnabled = false;

    #[Validate(['boolean'])]
    public bool $isConnectToDockerNetworkEnabled = false;

    #[Validate(['integer', 'min:0'])]
    public int $maxRestartCount = 0;

    public function mount()
    {
        try {
            $this->syncData();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            $values = SaveApplicationAdvancedSettings::run($this->application, $this->only(array_keys(SaveApplicationAdvancedSettings::SETTINGS_COLUMNS)));
            $this->isAutoCancelQueuedDeploymentsEnabled = $values['isAutoCancelQueuedDeploymentsEnabled'];
        } else {
            $fields = SaveApplicationAdvancedSettings::fields($this->application);
            foreach (array_keys(SaveApplicationAdvancedSettings::SETTINGS_COLUMNS) as $field) {
                $this->{$field} = $fields[$field];
            }
            $this->syncCertificateResolverFromModel();
            $this->maxRestartCount = $fields['maxRestartCount'];
        }

        // Load stop_grace_period separately since it has its own save handler
        // Convert null to empty string to prevent dirty detection issues
        $this->stopGracePeriod = $this->application->settings->stop_grace_period ?? '';
        $this->rollingUpdateDrainSeconds = $this->application->settings->rollingUpdateDrainSeconds();
    }

    private function syncCertificateResolverFromModel(): void
    {
        $fields = SaveApplicationAdvancedSettings::fields($this->application);
        $this->certificateResolverMode = $fields['certificateResolverMode'];
        $this->certificateResolverName = $fields['certificateResolverName'];
    }

    private function resetDefaultLabels()
    {
        SaveApplicationAdvancedSettings::resetDefaultLabels($this->application);
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->application);
            $reset = false;
            $rawComposeError = SaveApplicationAdvancedSettings::rawComposeError($this->application, $this->isRawComposeDeploymentEnabled);
            if ($rawComposeError !== null) {
                $this->isRawComposeDeploymentEnabled = false;
                $this->dispatch('error', $rawComposeError);

                return;
            }
            if ($this->isLogDrainEnabled) {
                if (! $this->application->destination->server->isLogDrainEnabled()) {
                    $this->isLogDrainEnabled = false;
                    $this->syncData(true);
                    $this->dispatch('error', 'Log drain is not enabled on this server.');

                    return;
                }
            }
            if ($this->application->isForceHttpsEnabled() !== $this->isForceHttpsEnabled ||
                $this->application->isGzipEnabled() !== $this->isGzipEnabled ||
                $this->application->isStripprefixEnabled() !== $this->isStripprefixEnabled
            ) {
                $reset = true;
            }

            if ($this->application->settings->is_raw_compose_deployment_enabled) {
                $this->application->oldRawParser();
            } else {
                $this->application->parse();
            }
            $this->syncData(true);

            if ($reset) {
                $this->resetDefaultLabels();
            }

            $this->dispatch('success', 'Settings saved.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->application);
            // Check only changed GPU values, so stored legacy values do not block other settings.
            $gpuError = SaveApplicationAdvancedSettings::gpuError($this->application, $this->only(['gpuCount', 'gpuDeviceIds', 'gpuOptions']));
            if ($gpuError !== null) {
                $this->dispatch('error', $gpuError);

                return;
            }
            $this->syncData(true);
            $this->dispatch('success', 'Settings saved.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function saveCustomName()
    {
        try {
            $this->authorize('update', $this->application);

            if (str($this->customInternalName)->isNotEmpty()) {
                $this->customInternalName = str($this->customInternalName)->slug()->value();
            } else {
                $this->customInternalName = null;
            }
            if (is_null($this->customInternalName)) {
                $this->syncData(true);
                $this->dispatch('success', 'Custom name saved.');
                $this->dispatch('configurationChanged');

                return;
            }
            if (ApplicationSetting::isContainerNamePrefixInUse($this->customInternalName, $this->application->destination->server, $this->application->id)) {
                $this->customInternalName = $this->application->settings->custom_internal_name;
                $this->dispatch('error', 'This custom container name is already in use by another application on this server.');

                return;
            }
            $this->syncData(true);
            $this->dispatch('success', 'Custom name saved.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function saveCustomNamePrefix()
    {
        try {
            $this->authorize('update', $this->application);

            $this->customContainerNamePrefix = str($this->customContainerNamePrefix)->slug()->value() ?: null;

            if ($this->customContainerNamePrefix && ApplicationSetting::isContainerNamePrefixInUse($this->customContainerNamePrefix, $this->application->destination->server, $this->application->id)) {
                $this->customContainerNamePrefix = $this->application->settings->custom_container_name_prefix;
                $this->dispatch('error', 'This container name prefix is already in use by another application on this Coolify instance.');

                return;
            }

            $this->syncData(true);
            $this->dispatch('success', 'Container name prefix saved.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Listbox change: "custom" waits for a resolver name before it saves.
     */
    public function saveCertificateResolverMode()
    {
        if ($this->certificateResolverMode === 'custom' && blank($this->certificateResolverName)) {
            $this->resetErrorBag('certificateResolverName');

            return;
        }

        return $this->saveCertificateResolver();
    }

    public function saveCertificateResolver()
    {
        try {
            $this->authorize('update', $this->application);

            $this->validate(
                SaveApplicationCertificateResolver::rules(),
                SaveApplicationCertificateResolver::messages(),
                SaveApplicationCertificateResolver::attributes(),
            );

            SaveApplicationCertificateResolver::run($this->application, $this->certificateResolverMode, $this->certificateResolverName);
            $this->syncCertificateResolverFromModel();

            $this->dispatch('success', 'Certificate resolver saved.');
            $this->dispatch('configurationChanged');
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function saveStopGracePeriod()
    {
        try {
            $this->authorize('update', $this->application);

            $validated = Validator::make(
                ['stopGracePeriod' => $this->stopGracePeriod === '' ? null : $this->stopGracePeriod],
                ['stopGracePeriod' => ['nullable', 'integer', 'min:'.MIN_STOP_GRACE_PERIOD_SECONDS, 'max:'.MAX_STOP_GRACE_PERIOD_SECONDS]],
                [],
                ['stopGracePeriod' => 'stop grace period']
            )->validate();

            SaveApplicationAdvancedSettings::saveSetting($this->application, 'stop_grace_period', $validated['stopGracePeriod'] === null
                ? null
                : (int) $validated['stopGracePeriod']);

            $this->dispatch('success', 'Stop grace period updated.');
            $this->dispatch('configurationChanged');
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function saveRollingUpdateDrainSeconds()
    {
        try {
            $this->authorize('update', $this->application);

            $validated = $this->validate(
                ['rollingUpdateDrainSeconds' => ['required', 'integer', 'min:0', 'max:'.MAX_ROLLING_UPDATE_DRAIN_SECONDS]],
                [],
                ['rollingUpdateDrainSeconds' => 'rolling update drain time']
            );

            SaveApplicationAdvancedSettings::saveSetting($this->application, 'rolling_update_drain_seconds', (int) $validated['rollingUpdateDrainSeconds']);

            $this->dispatch('success', 'Rolling update drain time updated.');
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function saveMaxRestartCount()
    {
        try {
            $this->authorize('update', $this->application);
            $this->validate([
                'maxRestartCount' => 'integer|min:0',
            ]);
            $this->application->max_restart_count = $this->maxRestartCount;
            $this->application->save();
            $this->dispatch('success', 'Max restart count saved.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function refreshGpus(): void
    {
        try {
            [$type, $message] = RefreshApplicationGpus::run($this->application);
            $this->dispatch($type, $message);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        $server = data_get($this->application, 'destination.server');

        return view('livewire.project.application.advanced', [
            'isTraefikProxy' => $server?->proxyType() === ProxyTypes::TRAEFIK->value,
            'serverCertificateResolver' => $server?->traefikCertificateResolver() ?? ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE,
            'gpuServers' => $this->application->maintenanceServers(),
        ]);
    }
}
