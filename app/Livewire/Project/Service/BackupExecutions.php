<?php

namespace App\Livewire\Project\Service;

use App\Actions\VolumeBackup\ListServiceBackupExecutions;
use App\Models\Application;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Service;
use App\Traits\ListensToTeamChannel;
use App\Traits\PreparesBackupDownloads;
use Illuminate\Contracts\View\View;
use Illuminate\Database\Query\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Livewire\WithPagination;

class BackupExecutions extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;
    use PreparesBackupDownloads;
    use WithPagination;

    /**
     * The backup runs of a service stack, or of a Docker Compose application, which has the same kinds of targets.
     */
    public ?Service $service = null;

    public ?Application $application = null;

    public int $perPage = 10;

    #[Locked]
    public string $sortBy = 'started_desc';

    public bool $executionModalOpen = false;

    public ?array $selectedExecution = null;

    public function getListeners(): array
    {
        return [
            'modalClosed' => 'closeExecutionModal',
            ...$this->teamChannelListeners([
                'BackupCreated' => '$refresh',
            ]),
        ];
    }

    public function mount(): void
    {
        abort_unless($this->resource()?->environment?->project?->team_id === currentTeam()->id, 404);
        $this->authorize('view', $this->resource());
    }

    private function resource(): Service|Application|null
    {
        return $this->service ?? $this->application;
    }

    public function updatedPerPage(): void
    {
        $this->perPage = max(1, min(100, $this->perPage));
        $this->resetPage('executionsPage');
    }

    public function sortExecutions(string $sortBy): void
    {
        if (! ListServiceBackupExecutions::validSort($sortBy)) {
            return;
        }
        $this->sortBy = $sortBy;
        $this->resetPage('executionsPage');
    }

    public function openExecution(string $executionUuid): void
    {
        $this->authorize('view', $this->resource());
        $execution = $this->executionQuery($executionUuid)->first();
        abort_unless($execution, 404);
        $this->selectedExecution = $this->formatExecutions(collect([$execution]))->first();
        $this->executionModalOpen = true;
    }

    protected function authorizeBackupDownload(): void
    {
        $this->authorize('manageBackups', $this->resource());
    }

    public function downloadExecution(string $executionUuid): void
    {
        $this->authorizeBackupDownload();
        $row = $this->executionQuery($executionUuid)->first();
        abort_unless($row, 404);

        try {
            if ($row->type === 'database') {
                $execution = ScheduledDatabaseBackupExecution::query()->with('scheduledDatabaseBackup')->findOrFail($row->id);
                $server = $execution->scheduledDatabaseBackup->server();
                $streamUrl = route('download.backup', $execution->id);
            } else {
                $execution = ScheduledVolumeBackupExecution::query()->with('scheduledVolumeBackup')->findOrFail($row->id);
                $server = $execution->scheduledVolumeBackup->server();
                $streamUrl = route('download.volume-backup', $execution->id);
            }

            $this->prepareBackupDownload($execution->local_storage_deleted ? null : $server, $execution->filename, $streamUrl);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function closeExecutionModal(): void
    {
        $this->executionModalOpen = false;
        $this->selectedExecution = null;
    }

    /**
     * Backup output can contain secrets, so only users who can read the secrets of the service may read it, as in the API.
     */
    public function canReadOutput(): bool
    {
        return auth()->user()?->can('viewSensitive', $this->resource()) ?? false;
    }

    public function render(): View
    {
        $this->authorize('view', $this->resource());
        $executions = $this->executionQuery()->paginate($this->perPage, pageName: 'executionsPage');
        if ($executions->currentPage() > $executions->lastPage()) {
            $this->setPage($executions->lastPage(), 'executionsPage');
            $executions = $this->executionQuery()->paginate($this->perPage, pageName: 'executionsPage');
        }
        $executions->setCollection($this->formatExecutions($executions->getCollection()));

        return view('livewire.project.service.backup-executions', [
            'executions' => $executions,
            'server' => $this->resource()->destination?->server,
            'resourceKind' => $this->service ? 'service' : 'application',
            's3Downloads' => $this->s3BackupDownloadsEnabled(),
        ]);
    }

    private function executionQuery(?string $uuid = null): Builder
    {
        return ListServiceBackupExecutions::run($this->resource(), $this->sortBy, $uuid);
    }

    private function formatExecutions(Collection $rows): Collection
    {
        return ListServiceBackupExecutions::format($this->resource(), $rows, $this->canReadOutput());
    }
}
