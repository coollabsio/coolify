<?php

namespace App\Livewire\Project\Application\Backup;

use App\Models\Application;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\ServiceDatabase;
use App\Traits\ListensToTeamChannel;
use Illuminate\Contracts\View\View;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Url;
use Livewire\Component;

class Index extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;

    public Application $application;

    public array $parameters;

    public string $search = '';

    /** The database backup schedule that is open in the edit modal. */
    #[Url(as: 'backup_uuid', except: '')]
    public string $backupUuid = '';

    public bool $scheduleModalOpen = false;

    public ?ScheduledDatabaseBackup $selectedDatabaseBackup = null;

    public ?Collection $s3s = null;

    public function getListeners(): array
    {
        return [
            'refreshVolumeBackups' => '$refresh',
            'modalClosed' => 'closeScheduleModal',
            ...$this->teamChannelListeners([
                'BackupCreated' => '$refresh',
                'ServiceStatusChanged' => '$refresh',
            ]),
        ];
    }

    public function mount(?Application $application = null): void
    {
        $this->application = $application ?? $this->findApplication();
        $this->authorize('view', $this->application);
        $this->parameters = get_route_parameters();
        if (! $this->application->hasConfigurationPage('project.application.backup.index')) {
            $this->redirectRoute('project.application.configuration', $this->parameters);

            return;
        }
        $this->search = request()->string('search')->toString();

        if ($this->backupUuid !== '') {
            $this->openSchedule($this->backupUuid);
        }
    }

    public function openSchedule(string $backupUuid): void
    {
        $this->authorize('manageBackups', $this->application);
        $this->selectedDatabaseBackup = $this->databaseBackupsQuery()
            ->with('database')
            ->whereUuid($backupUuid)
            ->first();
        abort_unless($this->selectedDatabaseBackup, 404);
        $this->s3s = S3Storage::query()
            ->where('team_id', $this->application->team()?->id)
            ->where('is_usable', true)
            ->get();
        $this->backupUuid = $backupUuid;
        $this->scheduleModalOpen = true;
    }

    public function closeScheduleModal(): void
    {
        $this->backupUuid = '';
        $this->scheduleModalOpen = false;
        $this->selectedDatabaseBackup = null;
    }

    public function render(): View
    {
        $backups = ScheduledVolumeBackup::query()
            ->with(['backupable', 'latestExecution', 's3', 's3Storages'])
            ->withCount('executions')
            ->forApplication($this->application)
            ->latest()
            ->get();

        $databaseBackups = $this->databaseBackupsQuery()
            ->with(['database', 'latest_log', 's3', 's3Storages'])
            ->withCount('executions')
            ->latest()
            ->get();

        $databaseTargets = $this->application->databases()->get()->filter(
            fn (ServiceDatabase $database): bool => $database->isBackupSolutionAvailable() && ! $database->is_removed_from_compose,
        );

        $hasBackupTargets = $this->application->persistentStorages()->exists()
            || $this->application->fileStorages()->where('is_directory', true)->where('is_host_file', false)->exists();

        return view('livewire.project.application.backup.index', [
            'backups' => $backups,
            'databaseBackups' => $databaseBackups,
            'databaseTargets' => $databaseTargets,
            'hasBackupTargets' => $hasBackupTargets,
            'applicationTeamId' => $this->application->team()?->id,
        ]);
    }

    /**
     * Backup schedules of the database containers in the Compose file of this application.
     */
    private function databaseBackupsQuery(): Builder
    {
        return ScheduledDatabaseBackup::query()
            ->where('database_type', (new ServiceDatabase)->getMorphClass())
            ->whereHasMorph('database', [ServiceDatabase::class], fn ($query) => $query->where('application_id', $this->application->id));
    }

    private function findApplication(): Application
    {
        $project = currentTeam()->projects()
            ->where('uuid', request()->route('project_uuid'))
            ->firstOrFail();
        $environment = $project->environments()
            ->where('uuid', request()->route('environment_uuid'))
            ->firstOrFail();

        return $environment->applications()
            ->with('destination.server')
            ->where('uuid', request()->route('application_uuid'))
            ->firstOrFail();
    }
}
