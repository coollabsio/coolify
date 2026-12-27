<?php

namespace App\Livewire\Settings;

use App\Actions\Settings\SaveUpdateSettings;
use App\Jobs\CheckForUpdatesJob;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Support\InstancePostgres;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Updates extends Component
{
    use AuthorizesRequests;

    public InstanceSettings $settings;

    public ?Server $server = null;

    #[Validate('string')]
    public string $auto_update_frequency;

    #[Validate('string|required')]
    public string $update_check_frequency;

    #[Validate('boolean')]
    public bool $is_auto_update_enabled;

    #[Validate('required|string|in:docker.io,ghcr.io')]
    public string $docker_registry_url;

    #[Validate('required|string|in:stable,preview,nightly,custom')]
    public string $update_channel = 'stable';

    #[Validate('nullable|required_if:update_channel,custom|string|max:128|regex:/^[A-Za-z0-9_][A-Za-z0-9_.-]*$/')]
    public ?string $update_custom_tag = null;

    public function mount()
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        if (! isCloud()) {
            $this->server = Server::findOrFail(0);
        }

        $this->settings = instanceSettings();
        $this->auto_update_frequency = $this->settings->auto_update_frequency;
        $this->update_check_frequency = $this->settings->update_check_frequency;
        $this->is_auto_update_enabled = $this->settings->is_auto_update_enabled;
        $this->docker_registry_url = $this->settings->docker_registry_url ?: 'docker.io';
        $this->update_channel = $this->settings->update_channel;
        $this->update_custom_tag = $this->settings->update_custom_tag;
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->settings);
            if ($this->settings->is_auto_update_enabled === true) {
                $this->validate(SaveUpdateSettings::autoUpdateFrequencyRules());
            }
            $validated = $this->validate(SaveUpdateSettings::rules());
            $channelChanged = SaveUpdateSettings::run($this->settings, [
                'auto_update_frequency' => $this->auto_update_frequency,
                'update_check_frequency' => $this->update_check_frequency,
                'is_auto_update_enabled' => $this->is_auto_update_enabled,
                'docker_registry_url' => $validated['docker_registry_url'],
                'update_channel' => $validated['update_channel'],
                'update_custom_tag' => $validated['update_custom_tag'],
            ], $this->server, fn (string $url) => $this->syncRegistryUrlToEnv($url));
            if ($channelChanged) {
                $this->dispatch('updateAvailable');
            }
            $this->dispatch('success', 'Settings updated!');
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    protected function syncRegistryUrlToEnv(string $registryUrl): void
    {
        SaveUpdateSettings::syncRegistryUrlToEnv($registryUrl, $this->server);
    }

    /**
     * @return list<string>
     */
    private function registryEnvSyncCommand(string $registryUrl): array
    {
        return SaveUpdateSettings::registryEnvSyncCommand($registryUrl);
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->settings);
            $this->resetErrorBag();
            $this->validate();

            if ($this->is_auto_update_enabled && ! validate_cron_expression($this->auto_update_frequency)) {
                $this->dispatch('error', 'Invalid Cron / Human expression for Auto Update Frequency.');
                if (empty($this->auto_update_frequency)) {
                    $this->auto_update_frequency = InstanceSettings::randomAutoUpdateFrequency();
                }

                return;
            }

            if (! validate_cron_expression($this->update_check_frequency)) {
                $this->dispatch('error', 'Invalid Cron / Human expression for Update Check Frequency.');
                if (empty($this->update_check_frequency)) {
                    $this->update_check_frequency = '0 * * * *';
                }

                return;
            }

            $this->instantSave();
            if ($this->server) {
                $this->server->setupDynamicProxyConfiguration();
            }
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function checkManually()
    {
        $this->authorize('update', $this->settings);
        $checked = (new CheckForUpdatesJob(cdnTries: 1))->handle();
        $this->dispatch('updateAvailable');
        if (! $checked) {
            $this->dispatch('error', 'Could not check for updates. Try again later.');

            return;
        }
        if (instanceSettings()->new_version_available) {
            $this->dispatch('success', 'New version available!');
        } else {
            $this->dispatch('success', 'No new version available.');
        }
    }

    public function render()
    {
        return view('livewire.settings.updates', [
            'postgres' => InstancePostgres::current()?->toArray(),
        ]);
    }
}
