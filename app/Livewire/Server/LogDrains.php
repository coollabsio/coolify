<?php

namespace App\Livewire\Server;

use App\Actions\Server\SaveServerLogDrains;
use App\Enums\LogDrainType;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Component;

class LogDrains extends Component
{
    use AuthorizesRequests;

    public Server $server;

    /** The active log drain, or null when no log drain is enabled. */
    public ?string $logDrainType = null;

    /** The destination whose fields the form shows. */
    public string $selectedLogDrainType = 'newrelic';

    /** @var array<string, array<string, string|null>> type => field => value */
    public array $logDrainConfig = [];

    public function mount(string $server_uuid)
    {
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
            $this->syncData();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function syncData(): void
    {
        $this->logDrainType = $this->server->settings->logdrain_type?->value;
        $this->selectedLogDrainType = $this->logDrainType ?? $this->selectedLogDrainType;
        $this->logDrainConfig = SaveServerLogDrains::config($this->server, auth()->user()->can('update', $this->server));
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->server);
            SaveServerLogDrains::validateConfig($this->logDrainConfig);
            SaveServerLogDrains::run($this->server, $this->logDrainConfig);
            SaveServerLogDrains::audit($this->server, 'updated');
            $this->dispatch('success', 'Settings saved.');
        } catch (ValidationException $e) {
            return $this->handleValidationError($e);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function toggleLogDrain(?string $type = null): void
    {
        try {
            $this->authorize('update', $this->server);
            $this->resetErrorBag();
            $message = SaveServerLogDrains::toggle($this->server, LogDrainType::tryFrom($type ?? $this->selectedLogDrainType), $this->logDrainConfig);
            $this->dispatch('success', $message);
            $this->syncData();
        } catch (ValidationException $e) {
            // Validation runs before anything is saved, so keep the typed values and show the errors under the fields.
            $this->handleValidationError($e);
        } catch (\Throwable $e) {
            // toggle() restored the saved type.
            $this->syncData();

            handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.server.log-drains', [
            'logDrainTypes' => LogDrainType::options(),
        ]);
    }

    private function handleValidationError(ValidationException $e): mixed
    {
        $this->setErrorBag($e->validator->errors());

        return handleError($e, $this);
    }
}
