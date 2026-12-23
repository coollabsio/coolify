<?php

namespace App\Actions\VolumeBackup;

use App\Jobs\VolumeBackupJob;
use App\Models\ScheduledVolumeBackup;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Back up now" of a storage backup schedule: queues one run and writes the audit log. Livewire
 * Project\Shared\Storages\VolumeBackups, Project\Service\VolumeBackup\Index, and the Svelte backup pages use it.
 * The caller authorizes `manageBackups` on the resource.
 */
class QueueVolumeBackup
{
    use AsAction;

    public function handle(ScheduledVolumeBackup $backup, Model $resource, bool $audit = true): void
    {
        VolumeBackupJob::dispatch($backup);
        if (! $audit) {
            return;
        }

        auditLog('ui.volume_backup.started', [
            'team_id' => $resource->team()?->id,
            'resource_uuid' => $resource->uuid,
            'resource_name' => $resource->name,
            'backup_uuid' => $backup->uuid,
        ]);
    }
}
