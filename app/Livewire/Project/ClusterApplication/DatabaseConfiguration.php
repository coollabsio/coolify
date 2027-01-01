<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\NodeWorkload;
use App\Support\ClusterDatabaseFiles;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * The v4 custom configuration and init scripts of a cluster database on its General page. Coolify
 * mounts them as files (workload.files.v1) at the paths of NodeDatabaseType. They can hold
 * credentials, so only a user with the Read secrets level sees them, like v4 for team members.
 * Each init script is addressed by the hash of its saved file name, never by its position.
 */
class DatabaseConfiguration extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public string $databaseConfig = '';

    /** @var array<string, array{filename: string, content: string}> Keyed by the hash of the saved file name. */
    public array $initScripts = [];

    public string $newScriptFilename = '';

    public string $newScriptContent = '';

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        $this->workload = $workload;
        $this->loadValues();
    }

    public function saveConfig(): void
    {
        $this->authorize('update', $this->workload);
        $this->store(fn (): string => ClusterDatabaseFiles::saveConfig($this->workload, $this->databaseConfig, auth()->user()));
    }

    public function addInitScript(): void
    {
        $this->authorize('update', $this->workload);
        $this->store(function (): string {
            $message = ClusterDatabaseFiles::addInitScript($this->workload, $this->newScriptFilename, $this->newScriptContent, auth()->user());
            $this->reset('newScriptFilename', 'newScriptContent');
            $this->dispatch('close-modal');

            return $message;
        });
    }

    public function saveInitScript(string $key): void
    {
        $this->authorize('update', $this->workload);
        $row = $this->initScripts[$key] ?? null;
        if ($row === null) {
            return;
        }
        $this->store(fn (): string => ClusterDatabaseFiles::saveInitScript($this->workload, $key, (string) $row['filename'], (string) $row['content'], auth()->user()));
    }

    public function removeInitScript(string $key): void
    {
        $this->authorize('update', $this->workload);
        $this->store(fn (): string => ClusterDatabaseFiles::removeInitScript($this->workload, $key, auth()->user()));
    }

    /** @param  callable(): string  $save  Answers the text of the success toast. */
    private function store(callable $save): void
    {
        $this->resetErrorBag();
        try {
            $message = $save();
        } catch (ValidationException|AuthorizationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            handleError($exception, $this);

            return;
        }
        $this->workload->refresh();
        $this->loadValues();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('success', $message);
    }

    private function loadValues(): void
    {
        $this->fill(ClusterDatabaseFiles::values($this->workload, auth()->user()));
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.database-configuration', ClusterDatabaseFiles::viewData($this->workload, auth()->user()));
    }
}
