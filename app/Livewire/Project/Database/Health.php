<?php

namespace App\Livewire\Project\Database;

use App\Actions\Database\SaveDatabaseHealthCheck;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Health extends Component
{
    use AuthorizesRequests;

    public $database;

    #[Validate(['boolean'])]
    public bool $healthCheckEnabled = true;

    #[Validate(['integer', 'min:1'])]
    public int $healthCheckInterval = 15;

    #[Validate(['integer', 'min:1'])]
    public int $healthCheckTimeout = 5;

    #[Validate(['integer', 'min:1'])]
    public int $healthCheckRetries = 5;

    #[Validate(['integer', 'min:0'])]
    public int $healthCheckStartPeriod = 5;

    /**
     * Whether the last save needs the configuration checker refreshed (SaveDatabaseHealthCheck).
     */
    private bool $configurationChanged = false;

    public function mount(): void
    {
        $this->authorize('view', $this->database);
        $this->syncData();
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            $this->configurationChanged = SaveDatabaseHealthCheck::run($this->database, [
                'healthCheckEnabled' => $this->healthCheckEnabled,
                'healthCheckInterval' => $this->healthCheckInterval,
                'healthCheckTimeout' => $this->healthCheckTimeout,
                'healthCheckRetries' => $this->healthCheckRetries,
                'healthCheckStartPeriod' => $this->healthCheckStartPeriod,
            ]);
        } else {
            foreach (SaveDatabaseHealthCheck::fields($this->database) as $property => $value) {
                $this->{$property} = $value;
            }
        }
    }

    public function instantSave(): void
    {
        $this->submit();
    }

    public function submit(): void
    {
        $updateSuccessful = false;

        try {
            $this->authorize('update', $this->database);
            $this->syncData(true);
            $updateSuccessful = true;
            $this->dispatch('success', 'Healthcheck updated. Restart the database to apply the changes.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }

        if (! $updateSuccessful) {
            return;
        }

        $this->markConfigurationChanged();
    }

    public function toggleHealthcheck(): void
    {
        $updateSuccessful = false;

        try {
            $this->authorize('update', $this->database);
            $this->healthCheckEnabled = ! $this->healthCheckEnabled;
            $this->syncData(true);
            $updateSuccessful = true;
            $this->dispatch('success', 'Healthcheck '.($this->healthCheckEnabled ? 'enabled' : 'disabled').'. Restart the database to apply the changes.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }

        if (! $updateSuccessful) {
            return;
        }

        $this->markConfigurationChanged();
    }

    private function markConfigurationChanged(): void
    {
        if ($this->configurationChanged) {
            $this->dispatch('configurationChanged');
        }
    }

    public function render(): View
    {
        return view('livewire.project.database.health');
    }
}
