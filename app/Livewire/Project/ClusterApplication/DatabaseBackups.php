<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\ImportNodeDatabase;
use App\Actions\Node\ManageNodeDatabaseBackups;
use App\Actions\Node\RestoreNodeDatabase;
use App\Models\NodeWorkload;
use App\Models\ScheduledDatabaseBackup;
use App\Support\ClusterBackups;
use App\Traits\ListensToTeamChannel;
use Illuminate\Contracts\View\View;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\On;
use Livewire\Component;
use Livewire\WithPagination;
use RuntimeException;
use Throwable;

/**
 * Dump backups of a cluster database (decision 0010): the v4 database backup pages for a
 * NodeWorkload. Sentinel streams each dump to one S3 storage of the team of the database; there
 * is no local file, so the local retention does not apply. An execution restores into the
 * running database.
 */
class DatabaseBackups extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;
    use WithPagination;

    #[Locked]
    public NodeWorkload $workload;

    /** The open schedule; null lists every schedule. */
    #[Locked]
    public ?string $backupUuid = null;

    public string $newFrequency = 'daily';

    public string $newS3StorageId = '';

    public string $frequency = 'daily';

    public string $databasesToBackup = '';

    public bool $dumpAll = false;

    public string $s3StorageId = '';

    public int $retentionAmountS3 = 7;

    public int $retentionDaysS3 = 0;

    public float $retentionMaxStorageS3 = 0;

    public int $timeout = 3600;

    public int $missingBackupNotificationDays = 0;

    public bool $delete_backup_s3 = true;

    public bool $delete_associated_backups_s3 = false;

    public int $perPage = 10;

    public string $timezone = '';

    /** @return array<string, string> */
    public function getListeners(): array
    {
        return $this->teamChannelListeners(['BackupCreated' => '$refresh']);
    }

    /** Whether `$uuid` names a dump backup schedule of the database. */
    public static function ownsSchedule(NodeWorkload $workload, ?string $uuid): bool
    {
        return $uuid !== null && ManageNodeDatabaseBackups::schedulesOf($workload)->where('uuid', $uuid)->exists();
    }

    public function mount(NodeWorkload $workload, ?string $backupUuid = null): void
    {
        $this->authorize('view', $workload);
        $this->workload = $workload;
        if ($backupUuid !== null) {
            $backup = ManageNodeDatabaseBackups::schedulesOf($workload)->where('uuid', $backupUuid)->firstOrFail();
            $this->backupUuid = $backup->uuid;
            $this->fill(ClusterBackups::databaseForm($backup));
        }
        $this->newS3StorageId = ClusterBackups::defaultStorageId($workload);
        $this->timezone = ClusterBackups::timezone();
    }

    public function createSchedule(): void
    {
        $this->authorize('update', $this->workload);
        $this->validate([
            'newFrequency' => ['required', 'string'],
            'newS3StorageId' => ['required', 'integer'],
        ]);
        try {
            $backup = ClusterBackups::createDatabaseSchedule($this->workload, $this->newFrequency, (int) $this->newS3StorageId, auth()->user());
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->dispatch('success', 'Backup schedule created.');
        $this->redirectRoute('project.cluster-application.backup.show', [...$this->routeParameters(), 'backup_uuid' => $backup->uuid], navigate: true);
    }

    public function save(): void
    {
        $this->authorize('update', $this->workload);
        $backup = $this->backup();
        $form = $this->validate(ClusterBackups::databaseRules(), ClusterBackups::DATABASE_MESSAGES);
        ClusterBackups::saveDatabaseSchedule($this->workload, $backup, $form, auth()->user());
        $this->dispatch('success', 'Backup schedule saved.');
    }

    public function toggleEnabled(): void
    {
        $this->authorize('update', $this->workload);
        $backup = $this->backup();
        $backup->update(['enabled' => ! $backup->enabled]);
        $this->dispatch('success', $backup->enabled ? 'Backups enabled.' : 'Backups disabled.');
    }

    public function backupNow(): void
    {
        $this->authorize('update', $this->workload);
        $backup = $this->backup();
        try {
            ManageNodeDatabaseBackups::make()->runNow($this->workload, $backup);
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->dispatch('success', 'Backup queued.');
    }

    public function restore(int $executionId, string $password = '', array $selectedActions = []): bool|string
    {
        $this->authorize('update', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }
        $backup = $this->backup();
        try {
            ClusterBackups::restore($this->workload, $backup, $executionId, auth()->user());
        } catch (ModelNotFoundException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());

            return false;
        }
        $this->dispatch('success', 'Restore queued.');

        return true;
    }

    public function deleteBackup(int $executionId, string $password, array $selectedActions = []): bool|string
    {
        $this->authorize('delete', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }
        $backup = $this->backup();
        try {
            ClusterBackups::deleteExecution($backup, $executionId, $selectedActions);
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return false;
        }
        $this->dispatch('success', 'Backup deleted.');

        return true;
    }

    public function deleteSchedule(?string $password = null, array $selectedActions = []): bool|string
    {
        $this->authorize('delete', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }
        $backup = $this->backup();
        try {
            ClusterBackups::deleteSchedule($this->workload, $backup, $selectedActions);
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return false;
        }
        $this->dispatch('success', 'Backup schedule deleted.');
        $this->redirectRoute('project.cluster-application.backups', $this->routeParameters(), navigate: true);

        return true;
    }

    /** Re-renders after an import from the modal, so its status shows and is polled. */
    #[On('databaseImportQueued')]
    public function refreshImportStatus(): void {}

    public function render(): View
    {
        $backup = $this->backupUuid === null ? null : $this->backup();
        $restore = RestoreNodeDatabase::state($this->workload);

        return view('livewire.project.cluster-application.database-backups', [
            'backup' => $backup,
            'schedules' => ClusterBackups::databaseSchedules($this->workload)->get(),
            's3Options' => ClusterBackups::s3Options($this->workload, $backup?->s3_storage_id),
            'executions' => $backup?->executions()->with('s3Replicas.s3')->paginate($this->perPage),
            'supportsDumps' => $this->workload->database_type?->dumpEngine() !== null,
            'hasDatabases' => $this->workload->database_type?->backupDatabaseKey() !== null,
            'nodeSupportsDumps' => ClusterBackups::nodeSupportsDumps($this->workload),
            'restore' => $restore,
            'restoreActive' => in_array($restore['state'] ?? null, ['queued', 'running'], true),
            'supportsImport' => ImportNodeDatabase::supports($this->workload),
            'import' => ImportNodeDatabase::state($this->workload),
            'importActive' => ImportNodeDatabase::isActive($this->workload),
            'routeParameters' => $this->routeParameters(),
        ]);
    }

    private function backup(): ScheduledDatabaseBackup
    {
        return ManageNodeDatabaseBackups::schedulesOf($this->workload)->where('uuid', $this->backupUuid)->firstOrFail();
    }

    /** @return array{project_uuid: string, environment_uuid: string, workload_uuid: string} */
    private function routeParameters(): array
    {
        return [
            'project_uuid' => $this->workload->project()->value('uuid'),
            'environment_uuid' => $this->workload->environment()->value('uuid'),
            'workload_uuid' => $this->workload->uuid,
        ];
    }
}
