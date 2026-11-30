<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\DispatchWorkloadDeployment;
use App\Actions\Node\UpdateNodeWorkloadFiles;
use App\Enums\NodeDatabaseType;
use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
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
        $this->authorize('viewSensitive', $this->workload);
        if ($this->store(['database_config' => $this->databaseConfig], 'databaseConfig')) {
            $this->dispatch('success', 'Configuration saved. Redeploy the database to apply it.');
        }
    }

    public function addInitScript(): void
    {
        $this->authorize('update', $this->workload);
        $this->authorize('viewSensitive', $this->workload);
        $scripts = [...$this->savedScripts(), ['filename' => trim($this->newScriptFilename), 'content' => $this->newScriptContent]];
        if ($this->store(['database_init_scripts' => $scripts], 'newScriptFilename')) {
            $this->reset('newScriptFilename', 'newScriptContent');
            $this->dispatch('close-modal');
            $this->dispatch('success', 'Init script added. It runs when PostgreSQL creates a new data directory.');
        }
    }

    public function saveInitScript(string $key): void
    {
        $this->authorize('update', $this->workload);
        $this->authorize('viewSensitive', $this->workload);
        $row = $this->initScripts[$key] ?? null;
        if ($row === null) {
            return;
        }
        $scripts = array_map(fn (array $script): array => self::key($script['filename']) === $key
            ? ['filename' => trim((string) $row['filename']), 'content' => (string) $row['content']]
            : $script, $this->savedScripts());
        if ($this->store(['database_init_scripts' => $scripts], "initScripts.{$key}.filename")) {
            $this->dispatch('success', 'Init script saved.');
        }
    }

    public function removeInitScript(string $key): void
    {
        $this->authorize('update', $this->workload);
        $scripts = array_values(array_filter($this->savedScripts(), fn (array $script): bool => self::key($script['filename']) !== $key));
        if ($this->store(['database_init_scripts' => $scripts], 'newScriptFilename')) {
            $this->dispatch('success', 'Init script removed.');
        }
    }

    /** @param array<string, mixed> $input */
    private function store(array $input, string $errorField): bool
    {
        $this->resetErrorBag();
        try {
            $this->workload = UpdateNodeWorkloadFiles::run($this->workload, $input, auth()->user());
        } catch (ValidationException $exception) {
            $this->addError($errorField, collect($exception->errors())->flatten()->first());

            return false;
        } catch (Throwable $exception) {
            handleError($exception, $this);

            return false;
        }
        $this->loadValues();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);

        return true;
    }

    /** @return list<array{filename: string, content: string}> */
    private function savedScripts(): array
    {
        return $this->workload->fresh()?->database_init_scripts ?? [];
    }

    private static function key(string $filename): string
    {
        return md5($filename);
    }

    private function loadValues(): void
    {
        if (! auth()->user()->can('viewSensitive', $this->workload)) {
            return;
        }
        $this->databaseConfig = (string) $this->workload->database_config;
        $this->initScripts = collect($this->workload->database_init_scripts ?? [])
            ->mapWithKeys(fn (array $script): array => [self::key($script['filename']) => $script])
            ->all();
    }

    public function render(): View
    {
        $nodes = NodeCluster::query()->whereKey($this->workload->clusterIds())->with('nodes')->get()->flatMap->nodes;
        $type = $this->workload->database_type;

        return view('livewire.project.cluster-application.database-configuration', [
            'type' => $type,
            'configPath' => $type->configPath(),
            'configHelper' => "Mounted at {$type->configPath()}. ".match ($type) {
                NodeDatabaseType::POSTGRESQL => "PostgreSQL starts with -c config_file, so the file replaces the default configuration. Keep listen_addresses = '*'.",
                NodeDatabaseType::MONGODB => 'MongoDB starts with --config.',
                NodeDatabaseType::REDIS, NodeDatabaseType::KEYDB => 'The server reads the file first. Coolify still sets the password and no longer forces appendonly yes.',
                default => 'The server reads it with its other configuration files.',
            }.' Redeploy the database to apply a change. At most 1 MiB.',
            'supported' => $nodes->isNotEmpty() && $nodes->every(fn ($node): bool => $node->supportsCapability(DispatchWorkloadDeployment::FILES_CAPABILITY) === true),
            'canViewContent' => auth()->user()->can('viewSensitive', $this->workload),
        ]);
    }
}
