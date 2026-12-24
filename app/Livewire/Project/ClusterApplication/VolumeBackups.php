<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\ManageNodeVolumeBackups;
use App\Models\NodeWorkload;
use App\Models\ScheduledVolumeBackup;
use App\Support\ClusterBackups;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Livewire\WithPagination;
use RuntimeException;
use Throwable;

/**
 * Volume backups of a cluster application or database (decision 0009): the v4 storage backup
 * pages for its NodeVolumes. Backups go to one S3 storage of the team of the workload; there is
 * no local archive, so the local retention does not apply.
 */
class VolumeBackups extends Component
{
    use AuthorizesRequests;
    use WithPagination;

    #[Locked]
    public NodeWorkload $workload;

    /** The open schedule; null lists every schedule. */
    #[Locked]
    public ?string $backupUuid = null;

    public string $newVolumeUuid = '';

    public string $newFrequency = 'daily';

    public string $newS3StorageId = '';

    public string $frequency = 'daily';

    public bool $stopDuringBackup = false;

    public string $s3StorageId = '';

    public int $retentionAmountS3 = 7;

    public int $retentionDaysS3 = 0;

    public float $retentionMaxStorageS3 = 0;

    public int $timeout = ScheduledVolumeBackup::DEFAULT_TIMEOUT;

    public int $missingBackupNotificationDays = 0;

    public bool $delete_backup_s3 = true;

    public bool $delete_associated_backups_s3 = false;

    public int $perPage = 10;

    public string $timezone = '';

    public function mount(NodeWorkload $workload, ?string $backupUuid = null): void
    {
        $this->authorize('view', $workload);
        $this->workload = $workload;
        if ($backupUuid !== null) {
            $backup = ManageNodeVolumeBackups::schedulesOf($workload)->where('uuid', $backupUuid)->firstOrFail();
            $this->backupUuid = $backup->uuid;
            $this->fill(ClusterBackups::volumeForm($backup));
        }
        $this->newS3StorageId = ClusterBackups::defaultStorageId($workload);
        $this->timezone = ClusterBackups::timezone();
    }

    public function createSchedule(): void
    {
        $this->authorize('update', $this->workload);
        $this->validate([
            'newVolumeUuid' => ['required', 'string'],
            'newFrequency' => ['required', 'string'],
            'newS3StorageId' => ['required', 'integer'],
        ]);
        try {
            $backup = ClusterBackups::createVolumeSchedule($this->workload, $this->newVolumeUuid, $this->newFrequency, (int) $this->newS3StorageId, auth()->user());
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->dispatch('success', 'Storage backup schedule created.');
        $this->redirectRoute('project.cluster-application.backup.show', [...$this->routeParameters(), 'backup_uuid' => $backup->uuid], navigate: true);
    }

    public function save(): void
    {
        $this->authorize('update', $this->workload);
        $backup = $this->backup();
        ClusterBackups::saveVolumeSchedule($this->workload, $backup, $this->validate(ClusterBackups::volumeRules()), auth()->user());
        $this->dispatch('success', 'Storage backup schedule saved.');
    }

    public function instantSave(): void
    {
        $this->save();
    }

    public function toggleEnabled(): void
    {
        $this->authorize('update', $this->workload);
        $backup = $this->backup();
        $backup->update(['enabled' => ! $backup->enabled]);
        $this->dispatch('success', $backup->enabled ? 'Storage backups enabled.' : 'Storage backups disabled.');
    }

    public function backupNow(): void
    {
        $this->authorize('update', $this->workload);
        $backup = $this->backup();
        try {
            ManageNodeVolumeBackups::make()->runNow($this->workload, $backup);
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->dispatch('success', 'Storage backup queued.');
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
        $this->dispatch('success', 'Storage backup schedule deleted.');
        $this->redirectRoute('project.cluster-application.backups', $this->routeParameters(), navigate: true);

        return true;
    }

    public function render(): View
    {
        $backup = $this->backupUuid === null ? null : $this->backup();
        $volumes = ManageNodeVolumeBackups::volumesOf($this->workload);
        $schedules = ClusterBackups::volumeSchedules($this->workload)->get();

        return view('livewire.project.cluster-application.volume-backups', [
            'backup' => $backup,
            'hasVolumes' => $volumes->isNotEmpty(),
            'schedules' => $schedules,
            'newVolumeOptions' => ClusterBackups::newVolumeOptions($volumes, $schedules),
            's3Options' => ClusterBackups::s3Options($this->workload, $backup?->s3_storage_id),
            'executions' => $backup?->executions()->with('s3Replicas.s3')->paginate($this->perPage),
            'nodeSupportsBackups' => $backup === null || ManageNodeVolumeBackups::supportsBackups($backup->backupable?->node),
            'routeParameters' => $this->routeParameters(),
        ]);
    }

    private function backup(): ScheduledVolumeBackup
    {
        return ManageNodeVolumeBackups::schedulesOf($this->workload)->with('backupable.node')->where('uuid', $this->backupUuid)->firstOrFail();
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
