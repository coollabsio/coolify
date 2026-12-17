<?php

namespace App\Support;

use App\Models\Application;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;

/**
 * The paths and the server of the storage mounts of an application, a standalone database, or a service application
 * or database: shared by Livewire Project\Service\Storage and the Svelte persistent storage section
 * (Web\Resource\Sections\PersistentStorageSection).
 */
final class ResourceStorageMounts
{
    /**
     * The resource directory on the server: the default host path of file mounts, and the base of relative paths.
     */
    public static function hostPath(Model $resource): string
    {
        if (method_exists($resource, 'workdir')) {
            return $resource->workdir();
        }

        if ($resource->getMorphClass() === Application::class) {
            return application_configuration_dir().'/'.$resource->uuid;
        }

        if (str($resource->getMorphClass())->contains('Standalone')) {
            return database_configuration_dir().'/'.$resource->uuid;
        }

        throw new \Exception('No valid resource type for file mount storage type!');
    }

    /**
     * The default source of a new directory mount.
     */
    public static function defaultDirectorySource(Model $resource): string
    {
        if (str($resource->getMorphClass())->contains('Standalone')) {
            return database_configuration_dir()."/{$resource->uuid}";
        }

        return application_configuration_dir()."/{$resource->uuid}";
    }

    /**
     * The default name of a new volume mount (without the uuid prefix that Coolify adds).
     */
    public static function defaultVolumeName(Model $resource): string
    {
        $name = str($resource->name)->slug()->value();

        return ($name ?: 'volume').'-data';
    }

    /**
     * The server that holds the mounts of the resource.
     */
    public static function server(Model $resource): Server
    {
        return $resource->service?->server ?? $resource->destination->server;
    }

    /**
     * The host path that a new file mount gets for the given destination and optional source.
     */
    public static function filePreviewPath(Model $resource, string $destination, string $source): string
    {
        $source = str($source)->trim();
        if ($source->isNotEmpty()) {
            return $source->startsWith('/') ? $source->value() : self::hostPath($resource).'/'.preg_replace('#^\./#', '', $source->value());
        }

        $path = str($destination)->trim();

        if ($path->isEmpty()) {
            return self::hostPath($resource).'/';
        }

        return self::hostPath($resource).$path->start('/')->value();
    }

    /**
     * The external volumes that the current Compose file of the resource declares and that the
     * resource mounts as written. Coolify does not manage these volumes, so they have no storage entry.
     *
     * Not included:
     * - an external volume for which the resource still has the old storage entry with the generated
     *   name. The parsers keep that old volume, and the storage list shows the entry with a note.
     * - the external volumes of a legacy Compose application (parser version 1 or 2). These parsers
     *   keep the old volume names, and the deployment log shows a warning.
     *
     * @return list<array{key: string, dockerName: string, service: string, mountPaths: list<string>}>
     */
    public static function externalVolumes(Model $resource): array
    {
        if (! Gate::allows('view', $resource)) {
            return [];
        }

        if ($resource instanceof Application) {
            if ($resource->build_pack !== 'dockercompose' || (int) $resource->compose_parsing_version < 3) {
                return [];
            }
            $compose = $resource->docker_compose_raw;
            $uuid = $resource->uuid;
            $serviceName = null;
        } elseif ($resource instanceof ServiceApplication || $resource instanceof ServiceDatabase) {
            $compose = $resource->service?->docker_compose_raw;
            $uuid = $resource->service?->uuid;
            $serviceName = $resource->name;
        } else {
            return [];
        }

        $storageNames = $resource->persistentStorages()->pluck('name')->all();

        return collect(composeExternalVolumeMounts($compose))
            ->when($serviceName !== null, fn ($mounts) => $mounts->where('service', $serviceName))
            ->reject(fn (array $mount): bool => in_array("{$uuid}_".Str::slug($mount['key'], '-'), $storageNames, true))
            ->values()
            ->all();
    }
}
