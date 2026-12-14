<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\ImportNodeDatabase;
use App\Enums\NodeDatabaseType;
use App\Models\NodeWorkload;
use App\Models\S3Storage;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * Import from a file into a cluster database (decision 0034): the v4 import form for a
 * NodeWorkload. The browser uploads the file in chunks to Coolify; Flux serves it one time to the
 * Node. A file in team S3 goes to the Node with a presigned URL.
 */
class DatabaseImport extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public bool $dumpAll = false;

    public ?int $s3StorageId = null;

    public string $s3Path = '';

    public ?int $s3FileSize = null;

    /** A file on the server of the database, like the v4 "File path on the server". */
    public string $serverPath = '';

    public ?int $serverFileSize = null;

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        abort_unless(ImportNodeDatabase::supports($workload), 404);
        $this->workload = $workload;
    }

    /** The browser calls this after the last chunk. The staged upload is read from the server. */
    public function uploadFinished(): void
    {
        $this->authorize('update', $this->workload);
        $upload = ImportNodeDatabase::stagedUpload($this->workload);
        if ($upload === null) {
            $this->dispatch('error', 'The uploaded file does not exist. Upload it again.');
        }
    }

    public function discardUpload(): void
    {
        $this->authorize('update', $this->workload);
        if (! ImportNodeDatabase::isActive($this->workload)) {
            ImportNodeDatabase::discardUploads($this->workload);
        }
    }

    public function runImport(string $password = '', array $selectedActions = []): bool|string
    {
        $this->authorize('update', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }
        $upload = ImportNodeDatabase::stagedUpload($this->workload);
        if ($upload === null) {
            $this->dispatch('error', 'The uploaded file does not exist anymore. Upload it again.');

            return false;
        }

        return $this->queue(['type' => 'upload', 'upload_id' => $upload['upload_id'], 'dump_all' => $this->dumpAll], 'upload');
    }

    public function updatedS3Path(string $value): void
    {
        $this->s3FileSize = null;
        if ($value !== '') {
            $this->s3Path = str($value)->trim()->start('/')->value();
        }
    }

    public function updatedS3StorageId(): void
    {
        $this->s3FileSize = null;
    }

    public function checkS3File(): void
    {
        $this->authorize('update', $this->workload);
        $this->s3FileSize = null;
        try {
            [$s3, $key] = ImportNodeDatabase::s3Key($this->workload, ['s3_storage_id' => $this->s3StorageId, 'path' => $this->s3Path], auth()->user());
            $disk = $s3->filesystem();
            if (! $disk->exists($key)) {
                $this->dispatch('error', 'File not found in the storage. Please check the path.');

                return;
            }
            $this->s3FileSize = (int) $disk->size($key);
            $this->dispatch('success', 'File found in the storage. Size: '.formatBytes($this->s3FileSize));
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());
        }
    }

    public function updatedServerPath(): void
    {
        $this->serverFileSize = null;
        $this->serverPath = trim($this->serverPath);
    }

    public function checkServerFile(): void
    {
        $this->authorize('update', $this->workload);
        $this->serverFileSize = null;
        try {
            [, $this->serverFileSize] = ImportNodeDatabase::inspectHostFile($this->workload, $this->serverPath, auth()->user());
            $this->dispatch('success', 'File found on the server. Size: '.formatBytes($this->serverFileSize));
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());
        }
    }

    public function restoreFromServer(string $password = '', array $selectedActions = []): bool|string
    {
        $this->authorize('update', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        return $this->queue(['type' => 'server', 'path' => $this->serverPath, 'dump_all' => $this->dumpAll], 'server');
    }

    public function restoreFromS3(string $password = '', array $selectedActions = []): bool|string
    {
        $this->authorize('update', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        return $this->queue(['type' => 's3', 's3_storage_id' => (int) $this->s3StorageId, 'path' => $this->s3Path, 'dump_all' => $this->dumpAll], 's3');
    }

    /** @param  array{type: string, upload_id?: string, s3_storage_id?: int, path?: string, dump_all?: bool}  $source */
    private function queue(array $source, string $sourceType): bool
    {
        try {
            $importId = ImportNodeDatabase::queue($this->workload, $source, auth()->user());
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());

            return false;
        }
        auditLog('ui.database.import_started', [
            'team_id' => $this->workload->team_id,
            'database_uuid' => $this->workload->uuid,
            'database_name' => $this->workload->name,
            'source' => $sourceType,
            'import_id' => $importId,
        ]);
        $this->dispatch('success', 'Import queued.');
        // The Backups page shows the import status and polls it while the import runs.
        $this->dispatch('databaseImportQueued')->to(DatabaseBackups::class);
        $this->dispatch('close-modal');

        return true;
    }

    public function render(): View
    {
        $type = $this->workload->database_type;

        return view('livewire.project.cluster-application.database-import', [
            'importActive' => ImportNodeDatabase::isActive($this->workload),
            'upload' => ImportNodeDatabase::stagedUpload($this->workload),
            'nodeSupportsImport' => ImportNodeDatabase::nodeSupportsImport($this->workload),
            'nodeSupportsHostFile' => ImportNodeDatabase::nodeSupportsHostFile($this->workload),
            'canUseServerFile' => auth()->user()?->can('useTeamCredentials', $this->workload) === true,
            'hasDatabases' => $type->backupDatabaseKey() !== null,
            'isPostgres' => $type === NodeDatabaseType::POSTGRESQL,
            'typeLabel' => $type->label(),
            'accepted' => match ($type) {
                NodeDatabaseType::POSTGRESQL => 'An SQL file (.sql, .sql.gz) or an archive of pg_dump --format=custom (.dump), plain or gzip.',
                NodeDatabaseType::MYSQL, NodeDatabaseType::MARIADB => 'An SQL file of mysqldump or mariadb-dump (.sql, .sql.gz, .sql.zst).',
                NodeDatabaseType::MONGODB => 'An archive of mongodump --archive (.archive, .archive.gz).',
                default => 'An RDB file (.rdb, .rdb.gz).',
            },
            's3Storages' => S3Storage::query()->where('team_id', $this->workload->team_id)->where('is_usable', true)->s3Only()->orderBy('name')->get(['id', 'name', 'description', 'type'])
                ->map(fn (S3Storage $s3): array => ['value' => $s3->id, 'label' => $s3->name.($s3->description ? ' - '.$s3->description : '')])
                ->all(),
            'uploadUrl' => route('upload.cluster-database', ['workloadUuid' => $this->workload->uuid]),
        ]);
    }
}
