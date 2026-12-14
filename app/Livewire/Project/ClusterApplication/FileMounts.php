<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\DispatchWorkloadDeployment;
use App\Actions\Node\EditStackServiceVolumes;
use App\Actions\Node\UpdateNodeWorkloadFiles;
use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use RuntimeException;
use Throwable;

/**
 * The file mounts of a cluster application, stack service, or database on its Persistent Storage
 * page, like the v4 file mounts with content. UpdateNodeWorkloadFiles validates and saves them.
 * A service of a stack also lists the `content:` files of its Compose file. On a stack without
 * Git, a new file goes into the Compose file, and EditStackServiceVolumes changes those files.
 * Each row is addressed by the hash of its source and saved path, never by its position.
 */
class FileMounts extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    /** @var array<string, array{path: string, content: string, mode: string, compose: bool}> Keyed by self::key(). */
    public array $fileMounts = [];

    public string $newPath = '';

    public string $newContent = '';

    public string $newMode = '';

    /** A service of a stack without Git: new files go into the Compose file. */
    #[Locked]
    public bool $writesCompose = false;

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        $this->workload = $workload;
        $this->writesCompose = $workload->node_stack_id !== null && $workload->stack?->hasGitSource() === false;
        $this->loadFileMounts();
    }

    public function addFileMount(): void
    {
        $this->authorize('update', $this->workload);
        $this->authorize('viewSensitive', $this->workload);
        if ($this->writesCompose) {
            if ($this->storeInCompose(fn () => EditStackServiceVolumes::saveFile($this->workload, null, $this->newPath, $this->newContent, auth()->user()), 'newPath', 'newContent')) {
                $this->reset('newPath', 'newContent', 'newMode');
                $this->dispatch('close-modal');
                $this->dispatch('success', 'File added to the Compose file. Deploy the stack to mount it.');
            }

            return;
        }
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
        if ($row['compose']) {
            $previousPath = collect(EditStackServiceVolumes::files($this->workload))->first(fn (array $file): bool => self::key($file['path'], true) === $key)['path'] ?? null;
            if ($previousPath !== null && $this->storeInCompose(fn () => EditStackServiceVolumes::saveFile($this->workload, $previousPath, (string) $row['path'], (string) $row['content'], auth()->user()), "fileMounts.{$key}.path", "fileMounts.{$key}.content")) {
                $this->dispatch('success', 'File saved in the Compose file. Deploy the stack to apply it.');
            }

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
        $composeFile = collect(EditStackServiceVolumes::files($this->workload))->first(fn (array $file): bool => self::key($file['path'], true) === $key);
        if ($composeFile !== null) {
            if ($this->storeInCompose(fn () => EditStackServiceVolumes::removeFile($this->workload, $composeFile['path'], auth()->user()), 'newPath', 'newPath')) {
                $this->dispatch('success', 'File removed from the Compose file. The next deployment of the stack no longer mounts it.');
            }

            return;
        }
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

    private function storeInCompose(callable $change, string $pathField, string $contentField): bool
    {
        $this->resetErrorBag();
        try {
            $change();
        } catch (ValidationException $exception) {
            foreach ($exception->errors() as $field => $messages) {
                $this->addError($field === 'content' ? $contentField : $pathField, $messages[0]);
            }

            return false;
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return false;
        }
        $this->workload->refresh();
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

    private static function key(string $path, bool $compose = false): string
    {
        return md5(($compose ? 'compose:' : '').$path);
    }

    private function loadFileMounts(): void
    {
        $canViewContent = auth()->user()->can('viewSensitive', $this->workload);
        $composeFiles = collect(EditStackServiceVolumes::files($this->workload))
            ->mapWithKeys(fn (array $file): array => [self::key($file['path'], true) => [
                'path' => $file['path'],
                'content' => $canViewContent ? $file['content'] : '',
                'mode' => '',
                'compose' => true,
            ]]);
        $this->fileMounts = $composeFiles->merge(collect($this->workload->file_mounts ?? [])
            ->mapWithKeys(fn (array $mount): array => [self::key($mount['path']) => [
                'path' => $mount['path'],
                'content' => $canViewContent ? $mount['content'] : '',
                'mode' => $mount['mode'] ?? '',
                'compose' => false,
            ]]))
            ->all();
    }

    public function render(): View
    {
        $nodes = NodeCluster::query()->whereKey($this->workload->clusterIds())->with('nodes')->get()->flatMap->nodes;

        return view('livewire.project.cluster-application.file-mounts', [
            'supported' => $nodes->isNotEmpty() && $nodes->every(fn ($node): bool => $node->supportsCapability(DispatchWorkloadDeployment::FILES_CAPABILITY) === true),
            'canViewContent' => auth()->user()->can('viewSensitive', $this->workload),
            'composeFromGit' => $this->workload->node_stack_id !== null && ! $this->writesCompose,
        ]);
    }
}
