<?php

namespace App\Models;

use App\Services\DockerImageParser;
use App\Traits\HasImageScans;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\SoftDeletes;
use Illuminate\Support\Collection;

class ServiceDatabase extends BaseModel
{
    use HasFactory, HasImageScans, SoftDeletes;

    protected $fillable = [
        'service_id',
        'application_id',
        'name',
        'human_name',
        'description',
        'fqdn',
        'ports',
        'exposes',
        'status',
        'exclude_from_status',
        'image',
        'public_port',
        'is_public',
        'is_log_drain_enabled',
        'is_include_timestamps',
        'is_gzip_enabled',
        'is_stripprefix_enabled',
        'last_online_at',
        'is_migrated',
        'custom_type',
        'public_port_timeout',
    ];

    protected $casts = [
        'is_migrated' => 'boolean',
        'exclude_from_status' => 'boolean',
        'is_removed_from_compose' => 'boolean',
        'is_public' => 'boolean',
        'is_log_drain_enabled' => 'boolean',
        'is_include_timestamps' => 'boolean',
        'is_gzip_enabled' => 'boolean',
        'is_stripprefix_enabled' => 'boolean',
        'public_port' => 'integer',
        'public_port_timeout' => 'integer',
    ];

    protected static function booted()
    {
        static::deleting(function ($service) {
            $service->persistentStorages()->delete();
            $service->fileStorages()->delete();
            $service->scheduledBackups()->delete();
        });
        static::saving(function ($service) {
            if ($service->isDirty('status')) {
                $service->last_online_at = now();
            }
        });
    }

    public static function ownedByCurrentTeamAPI(int $teamId)
    {
        return ServiceDatabase::ownedByTeam($teamId);
    }

    /**
     * Databases of the service stacks and Compose applications of a team.
     */
    public static function ownedByTeam(int $teamId): Builder
    {
        return ServiceDatabase::where(fn ($query) => $query
            ->whereRelation('service.environment.project.team', 'id', $teamId)
            ->orWhereRelation('application.environment.project.team', 'id', $teamId))
            ->orderBy('name');
    }

    /**
     * Get query builder for service databases owned by current team.
     * If you need all service databases without further query chaining, use ownedByCurrentTeamCached() instead.
     */
    public static function ownedByCurrentTeam()
    {
        return ServiceDatabase::ownedByTeam(currentTeam()->id);
    }

    /**
     * Get all service databases owned by current team (cached for request duration).
     */
    public static function ownedByCurrentTeamCached()
    {
        return once(function () {
            return ServiceDatabase::ownedByCurrentTeam()->get();
        });
    }

    public function restart()
    {
        $container_id = $this->name.'-'.$this->service->uuid;
        remote_process(['docker restart '.escapeshellarg($container_id)], $this->service->server);
    }

    public function isRunning()
    {
        return str($this->status)->contains('running');
    }

    public function isExited()
    {
        return str($this->status)->contains('exited');
    }

    public function isLogDrainEnabled()
    {
        return data_get($this, 'is_log_drain_enabled', false);
    }

    public function isStripprefixEnabled()
    {
        return data_get($this, 'is_stripprefix_enabled', true);
    }

    public function isGzipEnabled()
    {
        return data_get($this, 'is_gzip_enabled', true);
    }

    public function type()
    {
        return 'service';
    }

    public function serviceType()
    {
        return null;
    }

    public function databaseType()
    {
        if (filled($this->custom_type)) {
            return 'standalone-'.$this->custom_type;
        }

        return self::databaseTypeOfImage($this->image);
    }

    /**
     * The database type that a container of the image runs, as `standalone-<type>`.
     */
    public static function databaseTypeOfImage(?string $image): string
    {
        $image = str((new DockerImageParser)->parse((string) $image)->getFullImageNameWithoutTag());
        if ($image->contains('supabase/postgres')) {
            $finalImage = 'supabase/postgres';
        } elseif ($image->contains('timescale')) {
            $finalImage = 'postgresql';
        } elseif ($image->contains('pgvector')) {
            $finalImage = 'postgresql';
        } elseif ($image->contains('postgres') || $image->contains('postgis')) {
            $finalImage = 'postgresql';
        } else {
            $finalImage = $image;
        }

        return "standalone-$finalImage";
    }

    /**
     * Whether DatabaseBackupJob can back up a container of the image.
     */
    public static function isBackupSupportedForType(string $databaseType): bool
    {
        return str($databaseType)->contains(['mysql', 'postgres', 'postgis', 'mariadb', 'mongo', 'cassandra']);
    }

    /**
     * The engine that DatabaseBackupJob uses for a database type, in the order of its checks.
     * Image references of one engine (other registry, tag, or variant) give the same engine.
     */
    public static function backupEngineOfType(string $databaseType): ?string
    {
        foreach (['postgres', 'mysql', 'mariadb', 'cassandra', 'mongo'] as $engine) {
            if (str_contains($databaseType, $engine)) {
                return $engine;
            }
        }

        return null;
    }

    /**
     * Set the status of the database containers of Compose applications from the status of the
     * application containers of the same Compose service. A running replica makes the database running,
     * because the backup uses any running replica. A database without a container is exited.
     *
     * @param  Collection<int, int|string>  $applicationIds  applications whose containers were all checked
     * @param  Collection<int|string, Collection<string, string>>  $containerStatusesByApplicationId  composeContainerStatusKey() => container status, per application id
     */
    public static function syncApplicationDatabaseStatuses(Collection $applicationIds, Collection $containerStatusesByApplicationId): void
    {
        if ($applicationIds->isEmpty()) {
            return;
        }

        ServiceDatabase::query()
            ->whereIn('application_id', $applicationIds)
            ->get(['id', 'application_id', 'name', 'status'])
            ->each(function (ServiceDatabase $database) use ($containerStatusesByApplicationId): void {
                $replicaStatuses = collect($containerStatusesByApplicationId->get($database->application_id))
                    ->filter(fn (string $status, string $key): bool => $key === $database->name || str_starts_with($key, "{$database->name}#"))
                    ->sortKeys();
                $status = $replicaStatuses->first(fn (string $status): bool => str_starts_with($status, 'running'))
                    ?? $replicaStatuses->first()
                    ?? 'exited';
                if ($database->status !== $status) {
                    $database->update(['status' => $status]);
                }
            });
    }

    public function getServiceDatabaseUrl()
    {
        $port = $this->public_port;
        $realIp = $this->service->server->ip;
        if ($this->service->server->isLocalhost() || isDev()) {
            $realIp = base_ip();
        }

        return formatHostForUrl((string) $realIp).":{$port}";
    }

    public function team()
    {
        return data_get($this->owner(), 'environment.project.team');
    }

    /**
     * The service stack or the Compose application whose Compose file has this database.
     */
    public function owner(): Service|Application|null
    {
        return $this->application_id ? $this->application : $this->service;
    }

    public function isOfApplication(): bool
    {
        return $this->application_id !== null;
    }

    public function server(): ?Server
    {
        return data_get($this->owner(), 'destination.server');
    }

    public function workdir()
    {
        return service_configuration_dir()."/{$this->service->uuid}";
    }

    public function service()
    {
        return $this->belongsTo(Service::class);
    }

    public function application(): BelongsTo
    {
        return $this->belongsTo(Application::class);
    }

    public function link(): ?string
    {
        return $this->owner()?->link();
    }

    public function persistentStorages()
    {
        return $this->morphMany(LocalPersistentVolume::class, 'resource')->orderBy('id');
    }

    public function fileStorages()
    {
        return $this->morphMany(LocalFileVolume::class, 'resource')->orderBy('id');
    }

    public function getFilesFromServer(bool $isInit = false)
    {
        getFilesystemVolumesFromServer($this, $isInit);
    }

    public function scheduledBackups()
    {
        return $this->morphMany(ScheduledDatabaseBackup::class, 'database');
    }

    public function isBackupSolutionAvailable()
    {
        return self::isBackupSupportedForType($this->databaseType()) || filled($this->custom_type);
    }
}
