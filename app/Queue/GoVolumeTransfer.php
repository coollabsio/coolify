<?php

namespace App\Queue;

use App\Actions\Shared\CloneVolumeDataWithSourceStopped;
use App\Jobs\FinalizeResourceMigrationJob;
use App\Jobs\HostPathCloneJob;
use App\Jobs\VolumeCloneJob;
use App\Models\LocalPersistentVolume;
use App\Models\Server;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Bus;

/**
 * Queues the job chain that copies the volumes of a resource for the Go backend, which cannot write a chain itself.
 * With a destination, the resource moves there after the copy. Without one, the copy belongs to a clone.
 */
final class GoVolumeTransfer
{
    /**
     * @param  list<array{source: string, target: string, volume: int|null}>  $volumes  A host path has no volume.
     */
    public function __construct(
        public Model $resource,
        public Server $sourceServer,
        public Server $targetServer,
        public array $volumes,
        public ?Model $destination = null,
        public ?array $configuration = null,
    ) {}

    /**
     * @param  list<array{source: string, target: string, volume: int|null}>  $volumes
     */
    public static function dispatch(Model $resource, Server $sourceServer, Server $targetServer, array $volumes, ?Model $destination = null, ?array $configuration = null): void
    {
        $jobs = array_map(fn (array $volume): HostPathCloneJob|VolumeCloneJob => $volume['volume'] === null
            ? new HostPathCloneJob($volume['source'], $volume['target'], $sourceServer, $targetServer)
            : new VolumeCloneJob($volume['source'], $volume['target'], $sourceServer, $targetServer, LocalPersistentVolume::query()->findOrFail($volume['volume'])), $volumes);

        if ($destination === null) {
            CloneVolumeDataWithSourceStopped::run($resource, $jobs, $configuration);

            return;
        }

        Bus::chain([...$jobs, new FinalizeResourceMigrationJob($resource, $destination)])->dispatch();
    }
}
