<?php

namespace App\Models;

use App\Traits\HasS3Replicas;
use App\Traits\RecordsWorkerHost;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;

class ScheduledDatabaseBackupExecution extends BaseModel
{
    use HasS3Replicas, RecordsWorkerHost;

    protected static function booted(): void
    {
        static::created(function (ScheduledDatabaseBackupExecution $execution): void {
            $execution->scheduledDatabaseBackup()->update(['last_execution_at' => $execution->created_at ?? now()]);
        });
    }

    protected $fillable = [
        'uuid',
        'scheduled_database_backup_id',
        'status',
        'message',
        'size',
        'filename',
        'database_name',
        'finished_at',
        'local_storage_deleted',
        's3_storage_deleted',
        's3_uploaded',
        'sha256',
    ];

    protected function casts(): array
    {
        return [
            'size' => 'integer',
            'finished_at' => 'datetime',
            's3_uploaded' => 'boolean',
            'local_storage_deleted' => 'boolean',
            's3_storage_deleted' => 'boolean',
        ];
    }

    public function scheduledDatabaseBackup(): BelongsTo
    {
        return $this->belongsTo(ScheduledDatabaseBackup::class);
    }

    public function s3Replicas(): HasMany
    {
        return $this->hasMany(DatabaseBackupS3Replica::class, 'execution_id');
    }

    /**
     * The output with secrets hidden. Outputs stored before write-time redaction can still hold them.
     *
     * @param  array{known: array<int, string>, locked: array<int, string>}  $secrets  From messageRedactionSecretsFor().
     */
    public function redactedMessage(array $secrets): ?string
    {
        return $this->message === null ? null : sanitizeLogsForExport($this->message, $secrets);
    }

    /**
     * The values to hide in the outputs of this database's backups. Remote secrets are not fetched: the backup commands use only the database password of
     * the running container, and the backup job hides it.
     *
     * @return array{known: array<int, string>, locked: array<int, string>}
     */
    public static function messageRedactionSecretsFor(mixed $database): array
    {
        return EnvironmentVariable::logRedactionSecretsFor(
            $database instanceof ServiceDatabase ? $database->owner() : $database,
            resolveRemoteSecrets: false,
        );
    }
}
