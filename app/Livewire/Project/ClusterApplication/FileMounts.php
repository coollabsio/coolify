<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\DispatchWorkloadDeployment;
use App\Actions\Node\UpdateNodeWorkloadFiles;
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
 * The file mounts of a cluster application, stack service, or database on its Persistent Storage
 * page, like the v4 file mounts with content. UpdateNodeWorkloadFiles validates and saves them.
 * Each row is addressed by the hash of its saved path, never by its position.
 */
class FileMounts extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    /** @var array<string, array{path: string, content: string, mode: string}> Keyed by the hash of the saved path. */
    public array $fileMounts = [];

    public string $newPath = '';

    public string $newContent = '';

    public string $newMode = '';

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        $this->workload = $workload;
        $this->loadFileMounts();
    }

    public function addFileMount(): void
    {
        $this->authorize('update', $this->workload);
        $this->authorize('viewSensitive', $this->workload);
        $mounts = [...$this->savedMounts(), ['path' => $this->newPath, 'content' => $this->newContent, 'mode' => $this->newMode]];
        if ($this->store($mounts, 'newPath')) {
            $this->reset('newPath', 'newContent', 'newMode');
            $this->dispatch('close-modal');
            $this->dispatch('success', 'File mount added. Redeploy to mount it.');
        }
    }

    public function saveFileMount(string $key): void
    {
        $this->authorize('update', $this->workload);
        $this->authorize('viewSensitive', $this->workload);
        $row = $this->fileMounts[$key] ?? null;
        if ($row === null) {
            return;
        }
        $mounts = array_map(fn (array $mount): array => self::key($mount['path']) === $key
            ? ['path' => (string) $row['path'], 'content' => (string) $row['content'], 'mode' => (string) $row['mode']]
            : $mount, $this->savedMounts());
        if ($this->store($mounts, "fileMounts.{$key}.path")) {
            $this->dispatch('success', 'File mount saved. Redeploy to apply it.');
        }
    }

    public function removeFileMount(string $key): void
    {
        $this->authorize('update', $this->workload);
        $mounts = array_values(array_filter($this->savedMounts(), fn (array $mount): bool => self::key($mount['path']) !== $key));
        if ($this->store($mounts, 'newPath')) {
            $this->dispatch('success', 'File mount removed. The next deployment no longer mounts it.');
        }
    }

    /** @param list<array{path: string, content: string, mode: string}> $mounts */
    private function store(array $mounts, string $errorField): bool
    {
        $this->resetErrorBag();
        try {
            $this->workload = UpdateNodeWorkloadFiles::run($this->workload, ['file_mounts' => $mounts], auth()->user());
        } catch (ValidationException $exception) {
            $this->addError($errorField, collect($exception->errors())->flatten()->first());

            return false;
        } catch (Throwable $exception) {
            handleError($exception, $this);

            return false;
        }
        $this->loadFileMounts();
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('fileMountsChanged')->to(Show::class);

        return true;
    }

    /** @return list<array{path: string, content: string, mode: string}> */
    private function savedMounts(): array
    {
        return $this->workload->fresh()?->file_mounts ?? [];
    }

    private static function key(string $path): string
    {
        return md5($path);
    }

    private function loadFileMounts(): void
    {
        $canViewContent = auth()->user()->can('viewSensitive', $this->workload);
        $this->fileMounts = collect($this->workload->file_mounts ?? [])
            ->mapWithKeys(fn (array $mount): array => [self::key($mount['path']) => [
                'path' => $mount['path'],
                'content' => $canViewContent ? $mount['content'] : '',
                'mode' => $mount['mode'] ?? '',
            ]])
            ->all();
    }

    public function render(): View
    {
        $nodes = NodeCluster::query()->whereKey($this->workload->clusterIds())->with('nodes')->get()->flatMap->nodes;

        return view('livewire.project.cluster-application.file-mounts', [
            'supported' => $nodes->isNotEmpty() && $nodes->every(fn ($node): bool => $node->supportsCapability(DispatchWorkloadDeployment::FILES_CAPABILITY) === true),
            'canViewContent' => auth()->user()->can('viewSensitive', $this->workload),
        ]);
    }
}
