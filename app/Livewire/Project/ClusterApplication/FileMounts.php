<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Livewire\Project\Shared\ConfigurationChecker;
use App\Models\NodeWorkload;
use App\Support\ClusterFileMounts;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * The file mounts of a cluster application, stack service, or database on its Persistent Storage
 * page, like the v4 file mounts with content (ClusterFileMounts).
 */
class FileMounts extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    /** @var array<string, array{path: string, content: string, mode: string, compose: bool}> See ClusterFileMounts::rows(). */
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
        $this->writesCompose = ClusterFileMounts::writesCompose($workload);
        $this->fileMounts = ClusterFileMounts::rows($workload);
    }

    public function addFileMount(): void
    {
        $this->authorize('update', $this->workload);
        $this->authorize('viewSensitive', $this->workload);
        $message = $this->change(fn (): string => ClusterFileMounts::add($this->workload, $this->newPath, $this->newContent, $this->newMode, auth()->user()), 'newPath', 'newContent');
        if ($message !== null) {
            $this->reset('newPath', 'newContent', 'newMode');
            $this->dispatch('close-modal');
            $this->dispatch('success', $message);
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
        $message = $this->change(
            fn (): ?string => ClusterFileMounts::save($this->workload, $key, (string) $row['path'], (string) $row['content'], (string) $row['mode'], auth()->user()),
            "fileMounts.{$key}.path",
            "fileMounts.{$key}.content",
        );
        if ($message !== null) {
            $this->dispatch('success', $message);
        }
    }

    public function removeFileMount(string $key): void
    {
        $this->authorize('update', $this->workload);
        $message = $this->change(fn (): string => ClusterFileMounts::remove($this->workload, $key, auth()->user()), 'newPath', 'newPath');
        if ($message !== null) {
            $this->dispatch('success', $message);
        }
    }

    /**
     * Runs a change and shows its errors under the fields.
     *
     * @param  callable(): ?string  $change
     */
    private function change(callable $change, string $pathField, string $contentField): ?string
    {
        $this->resetErrorBag();
        try {
            $message = $change();
        } catch (ValidationException $exception) {
            foreach ($exception->errors() as $field => $messages) {
                $this->addError($field === 'content' ? $contentField : $pathField, $messages[0]);
            }

            return null;
        } catch (Throwable $exception) {
            handleError($exception, $this);

            return null;
        }
        $this->fileMounts = ClusterFileMounts::rows($this->workload);
        $this->dispatch('configurationChanged')->to(ConfigurationChecker::class);
        $this->dispatch('fileMountsChanged')->to(Show::class);

        return $message;
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.file-mounts', ClusterFileMounts::state($this->workload));
    }
}
