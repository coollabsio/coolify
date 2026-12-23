<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Shared\SaveResourceHealthCheck;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

class HealthChecks extends Component
{
    use AuthorizesRequests;

    public $resource;

    // Explicit properties
    #[Validate(['boolean'])]
    public bool $healthCheckEnabled = false;

    #[Validate(['string', 'in:http,cmd'])]
    public string $healthCheckType = 'http';

    #[Validate(['nullable', 'required_if:healthCheckType,cmd', 'string', 'max:1000', 'regex:/^[a-zA-Z0-9 \-_.\/:=@,+]+$/'])]
    public ?string $healthCheckCommand = null;

    #[Validate(['required', 'string', 'in:GET,HEAD,POST,OPTIONS'])]
    public string $healthCheckMethod;

    #[Validate(['required', 'string', 'in:http,https'])]
    public string $healthCheckScheme;

    public string $healthCheckHost;

    #[Validate(['nullable', 'integer', 'min:1', 'max:65535'])]
    public ?string $healthCheckPort = null;

    #[Validate(['required', 'string', 'regex:#^[a-zA-Z0-9/\-_.~%,;]+$#'])]
    public string $healthCheckPath;

    #[Validate(['integer'])]
    public int $healthCheckReturnCode;

    #[Validate(['nullable', 'string'])]
    public ?string $healthCheckResponseText = null;

    #[Validate(['integer', 'min:1'])]
    public int $healthCheckInterval;

    #[Validate(['integer', 'min:1'])]
    public int $healthCheckTimeout;

    #[Validate(['integer', 'min:1'])]
    public int $healthCheckRetries;

    #[Validate(['integer'])]
    public int $healthCheckStartPeriod;

    #[Validate(['boolean'])]
    public bool $customHealthcheckFound = false;

    protected function rules(): array
    {
        return SaveResourceHealthCheck::validationRules();
    }

    public function mount()
    {
        try {
            $this->authorize('view', $this->resource);
            $this->syncData();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function syncData(): void
    {
        // The command and response text can embed credentials. The coolify.json read-only lock does not hide them.
        $canViewSecrets = ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->resource);
        foreach (SaveResourceHealthCheck::fields($this->resource, $canViewSecrets) as $property => $value) {
            $this->{$property} = $value;
        }
    }

    /**
     * @return array<string, mixed>
     */
    private function formFields(): array
    {
        return collect(SaveResourceHealthCheck::FIELDS)->keys()->mapWithKeys(fn (string $property) => [$property => $this->{$property}])->all();
    }

    public function instantSave()
    {
        $this->authorize('update', $this->resource);
        $this->validate();

        SaveResourceHealthCheck::run($this->resource, $this->formFields());
        $this->dispatch('success', 'Healthcheck updated.');
        $this->dispatch('configurationChanged');
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->resource);
            $this->validate();

            SaveResourceHealthCheck::run($this->resource, $this->formFields());
            $this->dispatch('success', 'Healthcheck updated.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function toggleHealthcheck()
    {
        try {
            $this->authorize('update', $this->resource);
            $wasEnabled = $this->healthCheckEnabled;
            $this->healthCheckEnabled = ! $this->healthCheckEnabled;

            SaveResourceHealthCheck::run($this->resource, $this->formFields());

            if ($this->healthCheckEnabled && ! $wasEnabled && $this->resource->isRunning()) {
                $this->dispatch('info', 'Healthcheck has been enabled. A restart is required to apply the new settings.');
            } else {
                $this->dispatch('success', 'Healthcheck '.($this->healthCheckEnabled ? 'enabled' : 'disabled').'.');
            }
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.project.shared.health-checks');
    }
}
