<?php

namespace App\Livewire\Settings;

use App\Actions\Settings\SaveInstanceSettings;
use App\Models\InstanceSettings;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Computed;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Index extends Component
{
    use AuthorizesRequests;

    public InstanceSettings $settings;

    public ?Server $server = null;

    #[Validate(SaveInstanceSettings::RULES['fqdn'])]
    public ?string $fqdn = null;

    #[Validate(SaveInstanceSettings::RULES['is_dashboard_force_https_enabled'])]
    public bool $is_dashboard_force_https_enabled = true;

    #[Validate(SaveInstanceSettings::RULES['public_port_min'])]
    public int $public_port_min;

    #[Validate(SaveInstanceSettings::RULES['public_port_max'])]
    public int $public_port_max;

    #[Validate(SaveInstanceSettings::RULES['instance_name'])]
    public ?string $instance_name = null;

    #[Validate(SaveInstanceSettings::RULES['public_ipv4'])]
    public ?string $public_ipv4 = null;

    #[Validate(SaveInstanceSettings::RULES['public_ipv6'])]
    public ?string $public_ipv6 = null;

    #[Validate(SaveInstanceSettings::RULES['instance_timezone'])]
    public string $instance_timezone;

    #[Validate(SaveInstanceSettings::RULES['dev_helper_version'])]
    public ?string $dev_helper_version = null;

    public array $domainConflicts = [];

    public bool $showDomainConflictModal = false;

    public bool $forceSaveDomains = false;

    protected array $messages = SaveInstanceSettings::MESSAGES;

    public function render()
    {
        return view('livewire.settings.index');
    }

    public function mount()
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $this->settings = instanceSettings();
        if (! isCloud()) {
            $this->server = Server::findOrFail(0);
        }
        $this->fqdn = $this->settings->fqdn;
        $this->is_dashboard_force_https_enabled = $this->settings->is_dashboard_force_https_enabled;
        $this->public_port_min = $this->settings->public_port_min;
        $this->public_port_max = $this->settings->public_port_max;
        $this->instance_name = $this->settings->instance_name;
        $this->public_ipv4 = $this->settings->public_ipv4;
        $this->public_ipv6 = $this->settings->public_ipv6;
        $this->instance_timezone = $this->settings->instance_timezone;
        $this->dev_helper_version = $this->settings->dev_helper_version;
    }

    #[Computed]
    public function timezones(): array
    {
        return collect(timezone_identifiers_list())
            ->sort()
            ->values()
            ->toArray();
    }

    public function instantSave($isSave = true)
    {
        $this->authorize('update', $this->settings);
        $this->validate();
        SaveInstanceSettings::make()->fill($this->settings, $this->formValues());
        if ($isSave) {
            $this->saveAndAudit();
            $this->dispatch('success', 'Settings updated!');
        }
    }

    /**
     * Save the instance settings and record the changed field names.
     */
    private function saveAndAudit(): void
    {
        SaveInstanceSettings::saveAndAudit($this->settings);
    }

    /**
     * @return array<string, mixed>
     */
    private function formValues(): array
    {
        return [
            'fqdn' => $this->fqdn,
            'is_dashboard_force_https_enabled' => $this->is_dashboard_force_https_enabled,
            'public_port_min' => $this->public_port_min,
            'public_port_max' => $this->public_port_max,
            'instance_name' => $this->instance_name,
            'public_ipv4' => $this->public_ipv4,
            'public_ipv6' => $this->public_ipv6,
            'instance_timezone' => $this->instance_timezone,
            'dev_helper_version' => $this->dev_helper_version,
        ];
    }

    public function confirmDomainUsage()
    {
        $this->authorize('update', $this->settings);
        $this->forceSaveDomains = true;
        $this->showDomainConflictModal = false;
        $this->submit();
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->settings);
            $error_show = false;
            $this->resetErrorBag();

            if (! validate_timezone($this->instance_timezone)) {
                $this->instance_timezone = config('app.timezone');
                throw new \Exception('Invalid timezone.');
            } else {
                $this->settings->instance_timezone = $this->instance_timezone;
            }

            if ($this->settings->public_port_min > $this->settings->public_port_max) {
                $this->addError('settings.public_port_min', 'The minimum port must be lower than the maximum port.');

                return;
            }

            // Trim FQDN to remove leading/trailing whitespace before validation
            if ($this->fqdn) {
                $this->fqdn = trim($this->fqdn);
            }

            $this->validate();

            $result = SaveInstanceSettings::run($this->settings, $this->server, $this->formValues(), $this->forceSaveDomains);
            if ($result['dnsError'] !== null) {
                $this->dispatch('error', $result['dnsError']);
                $error_show = true;
            }
            if (! $result['saved']) {
                $this->domainConflicts = $result['conflicts'];
                $this->showDomainConflictModal = true;

                return;
            }
            if ($this->fqdn) {
                // Reset the force flag after using it
                $this->forceSaveDomains = false;
            }

            if (! $error_show) {
                $this->dispatch('success', 'Instance settings updated successfully!');
            }
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Look up the public IPs of this host again and save them.
     */
    public function detectPublicIps()
    {
        try {
            $this->authorize('update', $this->settings);

            $detected = SaveInstanceSettings::detectPublicIps($this->settings);
            if ($detected === []) {
                $this->dispatch('error', 'Could not detect a public IP address.');

                return;
            }

            $this->public_ipv4 = $this->settings->public_ipv4;
            $this->public_ipv6 = $this->settings->public_ipv6;
            $this->dispatch('success', 'Detected '.implode(' and ', $detected).'.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
