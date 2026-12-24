<?php

namespace App\Support;

use App\Actions\Node\ImportNodeDatabase;
use App\Enums\NodeDatabaseType;
use App\Models\NodeWorkload;
use App\Models\S3Storage;
use App\Models\User;
use RuntimeException;

/**
 * The "Import backup" dialog of a cluster database (decision 0034), for both UIs: Livewire
 * Project\ClusterApplication\DatabaseImport and Sections\ClusterBackupsSection (Svelte). ImportNodeDatabase does the work and
 * checks the S3 storage and the server path in the scope of the team of the database. The caller authorizes `update`.
 */
final class ClusterDatabaseImport
{
    /**
     * What the dialog shows.
     *
     * @return array{importActive: bool, upload: array{upload_id: string, filename: string, size: int, compression: string, format: string, uploaded_at: string}|null, nodeSupportsImport: bool, nodeSupportsHostFile: bool, canUseServerFile: bool, hasDatabases: bool, isPostgres: bool, typeLabel: string, accepted: string, s3Storages: list<array{value: int, label: string}>, uploadUrl: string}
     */
    public static function data(NodeWorkload $workload, User $user): array
    {
        $type = $workload->database_type;

        return [
            'importActive' => ImportNodeDatabase::isActive($workload),
            'upload' => ImportNodeDatabase::stagedUpload($workload),
            'nodeSupportsImport' => ImportNodeDatabase::nodeSupportsImport($workload),
            'nodeSupportsHostFile' => ImportNodeDatabase::nodeSupportsHostFile($workload),
            'canUseServerFile' => $user->can('useTeamCredentials', $workload),
            'hasDatabases' => $type->backupDatabaseKey() !== null,
            'isPostgres' => $type === NodeDatabaseType::POSTGRESQL,
            'typeLabel' => $type->label(),
            'accepted' => match ($type) {
                NodeDatabaseType::POSTGRESQL => 'An SQL file (.sql, .sql.gz) or an archive of pg_dump --format=custom (.dump), plain or gzip.',
                NodeDatabaseType::MYSQL, NodeDatabaseType::MARIADB => 'An SQL file of mysqldump or mariadb-dump (.sql, .sql.gz, .sql.zst).',
                NodeDatabaseType::MONGODB => 'An archive of mongodump --archive (.archive, .archive.gz).',
                default => 'An RDB file (.rdb, .rdb.gz).',
            },
            's3Storages' => S3Storage::query()->where('team_id', $workload->team_id)->where('is_usable', true)->s3Only()->orderBy('name')->get(['id', 'name', 'description', 'type'])
                ->map(fn (S3Storage $s3): array => ['value' => $s3->id, 'label' => $s3->name.($s3->description ? ' - '.$s3->description : '')])
                ->all(),
            'uploadUrl' => route('upload.cluster-database', ['workloadUuid' => $workload->uuid]),
        ];
    }

    public static function discardUpload(NodeWorkload $workload): void
    {
        if (! ImportNodeDatabase::isActive($workload)) {
            ImportNodeDatabase::discardUploads($workload);
        }
    }

    /** The size of a file in an S3 storage of the team. It throws when the user cannot import the file. */
    public static function s3FileSize(NodeWorkload $workload, ?int $s3StorageId, string $path, User $user): int
    {
        [$s3, $key] = ImportNodeDatabase::s3Key($workload, ['s3_storage_id' => $s3StorageId, 'path' => $path], $user);
        $disk = $s3->filesystem();
        if (! $disk->exists($key)) {
            throw new RuntimeException('File not found in the storage. Please check the path.');
        }

        return (int) $disk->size($key);
    }

    /** Queues the import of the staged upload of the database. */
    public static function startUpload(NodeWorkload $workload, bool $dumpAll, User $user): void
    {
        $upload = ImportNodeDatabase::stagedUpload($workload)
            ?? throw new RuntimeException('The uploaded file does not exist anymore. Upload it again.');
        self::start($workload, ['type' => 'upload', 'upload_id' => $upload['upload_id'], 'dump_all' => $dumpAll], $user);
    }

    /**
     * Queues an import and records it. It throws when the source is not valid or another import or restore runs.
     *
     * @param  array{type: 'upload'|'s3'|'server', upload_id?: string, s3_storage_id?: int, path?: string, dump_all?: bool}  $source
     */
    public static function start(NodeWorkload $workload, array $source, User $user): void
    {
        $importId = ImportNodeDatabase::queue($workload, $source, $user);
        auditLog('ui.database.import_started', [
            'team_id' => $workload->team_id,
            'database_uuid' => $workload->uuid,
            'database_name' => $workload->name,
            'source' => $source['type'],
            'import_id' => $importId,
        ]);
    }
}
