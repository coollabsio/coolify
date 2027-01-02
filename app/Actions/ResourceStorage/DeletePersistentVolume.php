<?php

namespace App\Actions\ResourceStorage;

use App\Models\Application;
use App\Models\LocalPersistentVolume;
use App\Traits\AuditsStorageChanges;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\Storages\All::delete() and its Svelte endpoint, after the password confirmation: deletes a
 * volume entry and, on request, the Docker volume. An external volume keeps its Docker volume. The caller authorizes
 * `delete`.
 */
class DeletePersistentVolume
{
    use AsAction;
    use AuditsStorageChanges;

    /**
     * @return string|null The error message, or null when the volume was deleted.
     */
    public function handle(Model $resource, LocalPersistentVolume $storage, bool $deleteDockerVolume): ?string
    {
        if ($reason = self::blockedReason($resource, $storage)) {
            return $reason;
        }

        $deleteDockerVolume = $deleteDockerVolume && ! $storage->is_external;

        if ($deleteDockerVolume) {
            $server = $resource instanceof Application
                ? $resource->destination->server
                : $resource->service->server;

            try {
                instant_remote_process([
                    'docker volume rm -f '.escapeshellarg($storage->name),
                ], $server);
            } catch (\Throwable $exception) {
                return 'Failed to delete the Docker volume: '.$exception->getMessage();
            }
        }

        $storage->delete();
        $this->auditStorageChange($resource, 'deleted', $storage, [
            'docker_volume_deleted' => $deleteDockerVolume,
        ]);

        return null;
    }

    /**
     * Why the volume entry cannot be deleted, or null when it can. The REST API uses the same rule.
     */
    public static function blockedReason(Model $resource, LocalPersistentVolume $storage): ?string
    {
        if ($storage->isSharedWithAnotherResource()) {
            return 'This volume is connected to a SQLite database. Unlink it on the SQLite database page.';
        }

        if (ListResourceVolumes::isComposeOrService($resource) && $storage->isDeclaredInCompose() && ! $storage->ignoresComposeDriverOptionsOfDeclaration()) {
            return 'This volume is managed by the current Docker Compose file.';
        }

        if ($storage->scheduledBackups()->exists()) {
            return 'Delete this volume backup schedule and its archives before deleting the volume.';
        }

        return null;
    }
}
