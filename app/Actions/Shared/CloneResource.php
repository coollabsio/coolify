<?php

namespace App\Actions\Shared;

use App\Jobs\VolumeCloneJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\SwarmDocker;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\ResourceOperations::cloneTo() and its Svelte endpoint (Sections\ResourceOperationsSection):
 * clones an application, standalone database, or service to a destination and an environment. The caller authorizes
 * `update` on the resource, the volume data ability when $cloneVolumeData is set, `createAnyResource` on the
 * environment, and finds the environment and the destination with ResourceOperationTargets (resource team, placeResource).
 */
class CloneResource
{
    use AsAction;

    /**
     * @return Model|null The clone, or null for an unknown resource type.
     */
    public function handle(Model $resource, StandaloneDocker|SwarmDocker $destination, Environment $environment, bool $cloneVolumeData): ?Model
    {
        $uuid = new_public_id();
        auditLog('ui.resource.clone_started', [
            'team_id' => $resource->team()?->id,
            'resource_uuid' => $resource->uuid,
            'resource_name' => $resource->name,
            'resource_type' => class_basename($resource),
            'destination_uuid' => $destination->uuid,
            'environment_id' => $environment->id,
        ]);

        if ($resource->getMorphClass() === Application::class) {
            $new_resource = clone_application($resource, $destination, [
                'uuid' => $uuid,
                'environment_id' => $environment->id,
            ], $cloneVolumeData);

            return $new_resource;
        } elseif (
            $resource->getMorphClass() === StandalonePostgresql::class ||
            $resource->getMorphClass() === StandaloneMongodb::class ||
            $resource->getMorphClass() === StandaloneMysql::class ||
            $resource->getMorphClass() === StandaloneMariadb::class ||
            $resource->getMorphClass() === StandaloneRedis::class ||
            $resource->getMorphClass() === StandaloneKeydb::class ||
            $resource->getMorphClass() === StandaloneDragonfly::class ||
            $resource->getMorphClass() === StandaloneClickhouse::class ||
            $resource->getMorphClass() === StandaloneInfluxdb::class ||
            $resource->getMorphClass() === StandaloneSqlite::class
        ) {
            foreach ($resource->persistentStorages()->get() as $volume) {
                $volume->ensureCloneTargetIsAvailable($resource->destination->server, $destination->server);
            }
            $uuid = new_public_id();
            // A clone is not managed by coolify.json: config_key is unique per environment.
            $new_resource = $resource->replicate([
                'id',
                'created_at',
                'updated_at',
                'config_key',
            ])->fill([
                'uuid' => $uuid,
                'name' => clone_resource_name($resource->name, $uuid),
                'status' => 'exited',
                'started_at' => null,
                'environment_id' => $environment->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
            ]);
            $new_resource->save();

            $tags = $resource->tags;
            foreach ($tags as $tag) {
                $new_resource->tags()->attach($tag->id);
            }

            $new_resource->persistentStorages()->delete();
            $pendingVolumeClones = [];
            $persistentVolumes = $resource->persistentStorages()->get();
            foreach ($persistentVolumes as $volume) {
                $originalName = $volume->name;
                $newName = '';

                if ($volume->is_external) {
                    $newName = $originalName;
                } elseif (str_starts_with($originalName, 'postgres-data-')) {
                    $newName = 'postgres-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'mysql-data-')) {
                    $newName = 'mysql-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'redis-data-')) {
                    $newName = 'redis-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'clickhouse-data-')) {
                    $newName = 'clickhouse-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'influxdb-data-')) {
                    $newName = 'influxdb-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'influxdb-config-')) {
                    $newName = 'influxdb-config-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'mariadb-data-')) {
                    $newName = 'mariadb-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'mongodb-data-')) {
                    $newName = 'mongodb-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'keydb-data-')) {
                    $newName = 'keydb-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'dragonfly-data-')) {
                    $newName = 'dragonfly-data-'.$new_resource->uuid;
                } elseif (str_starts_with($originalName, 'sqlite-data-')) {
                    $newName = 'sqlite-data-'.$new_resource->uuid;
                } else {
                    if (str_starts_with($volume->name, $resource->uuid)) {
                        $newName = str($volume->name)->replace($resource->uuid, $new_resource->uuid);
                    } else {
                        $newName = $new_resource->uuid.'-'.$volume->name;
                    }
                }

                $newPersistentVolume = $volume->replicate([
                    'id',
                    'created_at',
                    'updated_at',
                    'uuid',
                ])->fill([
                    'name' => $newName,
                    'resource_id' => $new_resource->id,
                ]);
                $newPersistentVolume->save();

                if ($volume->shouldCopyDataWhenCloning($cloneVolumeData)) {
                    $pendingVolumeClones[] = new VolumeCloneJob(
                        $volume->name,
                        $newPersistentVolume->name,
                        $resource->destination->server,
                        $new_resource->destination->server,
                        $newPersistentVolume,
                    );
                }
            }

            CloneVolumeDataWithSourceStopped::run($resource, $pendingVolumeClones);

            $fileStorages = $resource->fileStorages()->get();
            foreach ($fileStorages as $storage) {
                $newStorage = $storage->replicate([
                    'id',
                    'created_at',
                    'updated_at',
                ])->fill([
                    'resource_id' => $new_resource->id,
                ]);
                $newStorage->save();
            }

            $scheduledBackups = $resource->scheduledBackups()->get();
            foreach ($scheduledBackups as $backup) {
                $uuid = new_public_id();
                $newBackup = $backup->replicate([
                    'id',
                    'created_at',
                    'updated_at',
                ])->fill([
                    'uuid' => $uuid,
                    'database_id' => $new_resource->id,
                    'database_type' => $new_resource->getMorphClass(),
                    'team_id' => ResourceOperationTargets::teamId($resource),
                ]);
                $newBackup->save();
                $backup->copyS3StoragesTo($newBackup);
            }

            $environmentVaribles = $resource->environment_variables()->get();
            foreach ($environmentVaribles as $environmentVarible) {
                $payload = [
                    'resourceable_id' => $new_resource->id,
                    'resourceable_type' => $new_resource->getMorphClass(),
                ];
                $newEnvironmentVariable = $environmentVarible->replicate([
                    'id',
                    'created_at',
                    'updated_at',
                    'config_meta',
                ])->fill($payload);
                $newEnvironmentVariable->save();
            }

            $resource->cloneSecretManagerLinkTo($new_resource);

            return $new_resource;
        } elseif ($resource->type() === 'service') {
            $new_resource = clone_service($resource, $destination, [
                'environment_id' => $environment->id,
            ], $cloneVolumeData);

            return $new_resource;
        }

        return null;
    }
}
