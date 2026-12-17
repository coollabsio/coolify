<?php

namespace App\Models;

use App\Traits\HasS3Destinations;
use Closure;
use Illuminate\Database\Eloquent\Relations\BelongsToMany;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Database\Eloquent\Relations\HasOne;
use Illuminate\Database\Eloquent\Relations\MorphTo;

class ScheduledDatabaseBackup extends BaseModel
{
    use HasS3Destinations;

    protected function casts(): array
    {
        return [
            'disable_local_backup' => 'boolean',
            'enabled' => 'boolean',
            'save_s3' => 'boolean',
            'dump_all' => 'boolean',
            'database_backup_retention_max_storage_locally' => 'float',
            'database_backup_retention_max_storage_s3' => 'float',
            'missing_backup_notification_days' => 'integer',
            'last_execution_at' => 'datetime',
        ];
    }

    protected $fillable = [
        'uuid',
        'team_id',
        'description',
        'enabled',
        'save_s3',
        'frequency',
        'database_backup_retention_amount_locally',
        'database_type',
        'database_id',
        's3_storage_id',
        'databases_to_backup',
        'dump_all',
        'database_backup_retention_days_locally',
        'database_backup_retention_max_storage_locally',
        'database_backup_retention_amount_s3',
        'database_backup_retention_days_s3',
        'database_backup_retention_max_storage_s3',
        'timeout',
        'disable_local_backup',
        'missing_backup_notification_days',
    ];

    public static function ownedByCurrentTeam()
    {
        return ScheduledDatabaseBackup::whereRelation('team', 'id', currentTeam()->id)->orderBy('created_at', 'desc');
    }

    public static function ownedByCurrentTeamAPI(int $teamId)
    {
        return ScheduledDatabaseBackup::whereRelation('team', 'id', $teamId)->orderBy('created_at', 'desc');
    }

    public function team()
    {
        return $this->belongsTo(Team::class);
    }

    public function database(): MorphTo
    {
        return $this->morphTo();
    }

    /** A dump backup of a database on a cluster (decision 0010), which Sentinel runs on its Node. */
    public function isNodeDatabase(): bool
    {
        return $this->database_type === (new NodeWorkload)->getMorphClass();
    }

    public function latest_log(): HasOne
    {
        return $this->hasOne(ScheduledDatabaseBackupExecution::class)->latest();
    }

    public function executions(): HasMany
    {
        // Last execution first
        return $this->hasMany(ScheduledDatabaseBackupExecution::class)->orderBy('created_at', 'desc');
    }

    public function s3()
    {
        return $this->belongsTo(S3Storage::class, 's3_storage_id');
    }

    public function s3Storages(): BelongsToMany
    {
        return $this->belongsToMany(S3Storage::class, 'scheduled_database_backup_s3_storage')->withTimestamps();
    }

    public function executionsPaginated(int $skip = 0, int $take = 10)
    {
        $executions = $this->hasMany(ScheduledDatabaseBackupExecution::class)->with('s3Replicas.s3')->orderBy('created_at', 'desc');
        $count = $executions->count();
        $executions = $executions->skip($skip)->take($take)->get();

        return [
            'count' => $count,
            'executions' => $executions,
        ];
    }

    /**
     * The `database_name` values that the next run of this schedule writes to its executions. When the schedule backs
     * up the default database, the name of the newest execution stands for it. `$newestDatabaseName` gives that name
     * from executions that the caller loaded already.
     *
     * @param  (Closure(): ?string)|null  $newestDatabaseName
     * @return array<int, string>
     */
    public function activeDatabaseNames(?Closure $newestDatabaseName = null): array
    {
        $database = $this->database;
        if ($database instanceof StandalonePostgresql && $database->isInstanceDatabase()) {
            return ['coolify'];
        }

        $type = str($database instanceof ServiceDatabase ? $database->databaseType() : $database?->type());
        $databases = $this->databases_to_backup;

        if ($type->contains('mongo')) {
            return collect(filled($databases) ? explode('|', $databases) : ['*'])
                ->map(fn (string $name) => trim($name) === '*' ? 'all' : str($name)->before(':')->trim()->value())
                ->filter()->values()->all();
        }
        if ($this->dump_all && $type->contains(['postgres', 'mysql', 'mariadb'])) {
            return ['all'];
        }
        if (blank($databases) && $database instanceof StandaloneSqlite) {
            $databases = $database->sqlite_databases;
        }
        if (blank($databases)) {
            $newestDatabaseName ??= fn (): ?string => $this->executions()->whereNotNull('database_name')->value('database_name');

            return array_filter([$newestDatabaseName()]);
        }

        return collect(explode(',', $databases))->map(fn (string $name) => trim($name))->filter()->values()->all();
    }

    public function server()
    {
        if ($this->database) {
            if ($this->database instanceof ServiceDatabase) {
                $destination = data_get($this->database->service, 'destination');
                $server = data_get($destination, 'server');
            } else {
                $destination = data_get($this->database, 'destination');
                $server = data_get($destination, 'server');
            }
            if ($server) {
                return $server;
            }
        }

        return null;
    }
}
