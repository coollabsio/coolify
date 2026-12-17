<?php

namespace App\Actions\Database;

use App\Livewire\Concerns\AuditsStorageChanges;
use App\Models\Application;
use App\Models\LocalPersistentVolume;
use App\Models\StandaloneSqlite;
use Exception;
use Illuminate\Support\Collection;
use Symfony\Component\Yaml\Yaml;

/**
 * Mounts the data volume of a SQLite database into applications on the same server ("Connect application" on the
 * General page: Livewire Sqlite\ConnectApplication and the Svelte database General section). The caller authorizes
 * `update` on the database and on the application, and validates the mount path and the volume name.
 */
class SqliteApplicationConnections
{
    use AuditsStorageChanges;

    /**
     * The Docker volume that holds the database files.
     */
    public static function volumeName(StandaloneSqlite $database): string
    {
        return $database->persistentStorages()
            ->whereNull('host_path')
            ->orderBy('id')
            ->value('name') ?? 'sqlite-data-'.$database->uuid;
    }

    /**
     * Applications of the database's team that run on the same server as the database. The session
     * team can differ: a user can switch teams in another tab while the page is still open.
     *
     * @return Collection<int, Application>
     */
    public static function connectableApplications(StandaloneSqlite $database): Collection
    {
        $serverId = $database->destination?->server_id;
        $teamId = $database->team()?->id;
        if ($serverId === null || $teamId === null) {
            return collect();
        }

        return Application::ownedByCurrentTeamAPI($teamId)
            ->with(['destination', 'environment.project'])
            ->get()
            ->filter(fn (Application $application) => $application->destination?->server_id === $serverId)
            ->values();
    }

    /**
     * @return list<array{value: string, label: string}>
     */
    public static function applicationOptions(StandaloneSqlite $database): array
    {
        return self::connectableApplications($database)
            ->map(fn (Application $application) => [
                'value' => $application->uuid,
                'label' => self::applicationLabel($application),
            ])
            ->values()
            ->all();
    }

    /**
     * Mounts the volume into the application. A Docker Compose application mounts volumes only from its compose
     * file, so it gets the lines to add instead (`composeSnippet`).
     *
     * @return array{composeSnippet: string|null, composeApplicationName: string|null}
     *
     * @throws Exception The message is shown to the user.
     */
    public static function connect(StandaloneSqlite $database, Application $application, string $volumeName, string $mountPath): array
    {
        if (self::isComposeApplication($application)) {
            if (in_array($volumeName, composeExternalVolumeDockerNames($application->docker_compose_raw), true)) {
                throw new Exception("{$application->name} already mounts this database volume in its compose file.");
            }

            return [
                'composeSnippet' => self::composeVolumeSnippet($application, $volumeName, $mountPath),
                'composeApplicationName' => $application->name,
            ];
        }

        if ($reason = $application->persistentStorageUnavailableReason()) {
            throw new Exception($reason);
        }

        if ($application->persistentStorages()->where('standalone_sqlite_id', $database->id)->exists()) {
            throw new Exception("{$application->name} already mounts this database volume.");
        }

        $volume = LocalPersistentVolume::create([
            'name' => $volumeName,
            'mount_path' => $mountPath,
            'host_path' => null,
            'standalone_sqlite_id' => $database->id,
            'resource_id' => $application->id,
            'resource_type' => $application->getMorphClass(),
            'is_preview_suffix_enabled' => false,
        ]);
        (new self)->auditStorageChange($application, 'created', $volume, self::auditContext($database));

        return ['composeSnippet' => null, 'composeApplicationName' => null];
    }

    /**
     * Removes the mount from the application. The Docker volume and its data stay untouched.
     */
    public static function unlink(StandaloneSqlite $database, LocalPersistentVolume $volume): void
    {
        $volume->delete();
        if ($volume->resource !== null) {
            (new self)->auditStorageChange($volume->resource, 'deleted', $volume, self::auditContext($database));
        }
    }

    /**
     * @return array{project_uuid: string, environment_uuid: string, application_uuid: string}
     */
    public static function applicationRouteParameters(Application $application): array
    {
        return [
            'project_uuid' => $application->environment->project->uuid,
            'environment_uuid' => $application->environment->uuid,
            'application_uuid' => $application->uuid,
        ];
    }

    /**
     * @return array{standalone_sqlite_uuid: string, standalone_sqlite_name: string}
     */
    private static function auditContext(StandaloneSqlite $database): array
    {
        return [
            'standalone_sqlite_uuid' => $database->uuid,
            'standalone_sqlite_name' => $database->name,
        ];
    }

    private static function applicationLabel(Application $application): string
    {
        $label = $application->name;

        $project = $application->environment?->project?->name;
        $environment = $application->environment?->name;
        if ($project && $environment) {
            $label .= " ({$project} / {$environment})";
        }

        if (self::isComposeApplication($application)) {
            $label .= ' · Docker Compose';
        }

        return $label;
    }

    private static function isComposeApplication(Application $application): bool
    {
        return $application->build_pack === 'dockercompose';
    }

    /**
     * Coolify uses an external volume as written, so the application mounts the existing data volume.
     */
    private static function composeVolumeSnippet(Application $application, string $volumeName, string $mountPath): string
    {
        try {
            $services = data_get(parseDockerComposeYaml((string) $application->docker_compose_raw), 'services');
        } catch (\Throwable) {
            $services = null;
        }
        $serviceName = is_array($services) && $services !== [] ? (string) array_key_first($services) : 'app';

        return Yaml::dump([
            'services' => [$serviceName => ['volumes' => ["{$volumeName}:{$mountPath}"]]],
            'volumes' => [$volumeName => ['external' => true]],
        ], 4, 2);
    }
}
