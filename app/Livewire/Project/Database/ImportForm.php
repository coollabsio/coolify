<?php

namespace App\Livewire\Project\Database;

use App\Actions\Database\Import\BuildDatabaseImportCommandPreview;
use App\Actions\Database\Import\CheckDatabaseImportS3File;
use App\Actions\Database\Import\CheckDatabaseImportServerFile;
use App\Actions\Database\Import\DatabaseImportUpload;
use App\Actions\Database\Import\ListDatabaseImportS3Storages;
use App\Actions\Database\Import\ResolveDatabaseImportTarget;
use App\Actions\Database\Import\RunDatabaseImport;
use App\Models\Server;
use App\Models\StandalonePostgresql;
use App\Support\ValidationPatterns;
use App\Models\StandaloneSqlite;
use App\Services\UploadStorageService;
use App\Support\DatabaseImport\DatabaseImportCommandBuilder;
use App\Support\DatabaseImport\DatabaseImportException;
use App\Support\DatabaseImport\DatabaseImportS3Upload;
use App\Support\DatabaseImport\DatabaseImportSource;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Computed;
use Livewire\Attributes\Locked;
use Livewire\Component;

class ImportForm extends Component
{
    use AuthorizesRequests;

    public bool $unsupported = false;

    // Store IDs instead of models for proper Livewire serialization
    #[Locked]
    public ?int $resourceId = null;

    #[Locked]
    public ?string $resourceType = null;

    #[Locked]
    public ?int $serverId = null;

    // View-friendly properties to avoid computed property access in Blade
    #[Locked]
    public string $resourceUuid = '';

    public string $resourceStatus = '';

    #[Locked]
    public string $resourceDbType = '';

    public array $containers = [];

    public bool $scpInProgress = false;

    public bool $importRunning = false;

    public ?string $filename = null;

    public ?string $filesize = null;

    public bool $error = false;

    #[Locked]
    public string $container;

    public array $importCommands = [];

    public bool $dumpAll = false;

    public bool $replaceExisting = false;

    /**
     * PostgreSQL archives: restore owners and privileges instead of skipping them.
     */
    public bool $keepOwners = false;

    /**
     * MySQL and MariaDB all-databases backups: also restore the system databases (users, passwords and privileges).
     */
    public bool $restoreMysqlUsers = false;

    /**
     * PostgreSQL backups of one database: the database to restore into. Empty restores into POSTGRES_DB.
     */
    public string $postgresDatabase = '';

    /**
     * PostgreSQL: create the selected database when it does not exist.
     */
    public bool $createDatabase = false;

    /**
     * SQLite: the database file to restore into. Always one of the database's own files.
     */
    public ?string $sqliteDatabase = null;

    public string $restoreCommandText = '';

    public string $customLocation = '';

    /**
     * The file source the user selected: 'upload' after a completed upload, 's3-upload' after a completed upload to an
     * S3 storage, 'server' after a checked server path.
     * Only the server sets it, so an import never falls back to an older upload.
     */
    #[Locked]
    public ?string $fileSource = null;

    public ?int $activityId = null;

    /**
     * The upload to an S3 storage that this form started. Only the server sets it.
     */
    #[Locked]
    public ?string $s3UploadId = null;

    // S3 Restore properties
    public array $availableS3Storages = [];

    public ?int $s3StorageId = null;

    public string $s3Path = '';

    public ?int $s3FileSize = null;

    #[Computed]
    public function resource()
    {
        if ($this->resourceId === null || $this->resourceType === null) {
            return null;
        }

        return $this->resourceType::find($this->resourceId);
    }

    /**
     * True when the instance admin selected an S3 storage for uploads, so the browser uploads there instead of to
     * the Coolify instance.
     */
    #[Computed]
    public function uploadsToS3(): bool
    {
        return UploadStorageService::configuredStorage() !== null;
    }

    /**
     * @return list<string>
     */
    #[Computed]
    public function sqliteDatabaseFiles(): array
    {
        return $this->resource instanceof StandaloneSqlite ? $this->resource->databaseFiles() : [];
    }

    #[Computed]
    public function server()
    {
        if ($this->serverId === null) {
            return null;
        }

        return Server::query()->where('team_id', $this->resourceTeamId())->find($this->serverId);
    }

    /**
     * Team of the loaded database. The session team can differ: a user can switch teams in
     * another tab while this form stays open.
     */
    private function resourceTeamId(): ?int
    {
        return $this->resource?->team()?->id;
    }

    protected $listeners = [
        'slideOverClosed' => 'resetActivityId',
    ];

    public function resetActivityId()
    {
        $this->activityId = null;
    }

    public function mount(Model $resource): void
    {
        $this->loadResource($resource);
        $this->loadAvailableS3Storages();
        $this->initializeRestoreOptions();
    }

    protected function initializeRestoreOptions(): void
    {
        $this->sqliteDatabase = $this->sqliteDatabaseFiles[0] ?? null;
        $this->refreshRestoreCommandText();
    }

    public function updatedDumpAll(): void
    {
        $this->refreshRestoreCommandText();
    }

    public function updatedReplaceExisting(): void
    {
        $this->refreshRestoreCommandText();
    }

    public function updatedKeepOwners(): void
    {
        $this->refreshRestoreCommandText();
    }

    public function updatedPostgresDatabase(): void
    {
        $this->postgresDatabase = trim($this->postgresDatabase);
        $this->refreshRestoreCommandText();
        $this->validateOnly('postgresDatabase', [
            'postgresDatabase' => ['nullable', 'string', 'regex:'.ValidationPatterns::POSTGRES_RESTORE_DATABASE_PATTERN],
        ], [
            'postgresDatabase.regex' => 'Use letters, numbers, dots, dashes, and underscores (at most 63 characters). Template databases are not allowed.',
        ]);
    }

    public function updatedCreateDatabase(): void
    {
        $this->refreshRestoreCommandText();
    }

    public function updatedRestoreMysqlUsers(): void
    {
        $this->refreshRestoreCommandText();
    }

    public function updatedSqliteDatabase(): void
    {
        if (! in_array($this->sqliteDatabase, $this->sqliteDatabaseFiles, true)) {
            $this->sqliteDatabase = $this->sqliteDatabaseFiles[0] ?? null;
        }
        $this->refreshRestoreCommandText();
    }

    /**
     * Preselects the SQLite file whose name matches the chosen backup, else the first file.
     */
    public function selectSqliteDatabaseFor(?string $backupName = null): void
    {
        if (! $this->resource instanceof StandaloneSqlite) {
            return;
        }
        $this->sqliteDatabase = $this->resource->defaultRestoreFile($backupName);
        $this->refreshRestoreCommandText();
    }

    /**
     * Shows the exact script the import runs, so the confirmation matches the restore.
     */
    private function refreshRestoreCommandText(): void
    {
        $this->restoreCommandText = BuildDatabaseImportCommandPreview::run($this->resource, $this->restoreOptions('upload'));
    }

    /**
     * The import source of the form with the restore options.
     */
    private function restoreOptions(string $type, ?string $path = null, ?string $s3StorageUuid = null, ?string $uploadId = null): DatabaseImportSource
    {
        $postgresDatabase = $this->selectedPostgresDatabase();

        return new DatabaseImportSource(
            $type,
            uploadId: $uploadId,
            path: $path,
            s3StorageUuid: $s3StorageUuid,
            dumpAll: $this->dumpAll,
            replaceExisting: $this->replaceExisting,
            keepOwners: $this->keepOwners,
            sqliteDatabase: $this->sqliteDatabase,
            restoreMysqlUsers: $this->restoreMysqlUsers,
            postgresDatabase: $postgresDatabase,
            createDatabase: $postgresDatabase !== null && $this->createDatabase,
        );
    }

    private function loadResource(Model $resource): void
    {
        $this->containers = [];

        $this->authorize('view', $resource);

        // Store IDs for Livewire serialization
        $this->resourceId = $resource->id;
        $this->resourceType = get_class($resource);

        // Store view-friendly properties
        $this->resourceStatus = $resource->status ?? '';

        $target = ResolveDatabaseImportTarget::run($resource);
        $this->serverId = $target->serverId;
        $this->container = $target->container;
        $this->resourceUuid = $resource->uuid;
        $this->resourceDbType = $target->dbType;

        if ($target->running) {
            $this->containers[] = $this->container;
        }

        $this->unsupported = $target->unsupported;
    }

    public function checkFile()
    {
        $this->authorize('update', $this->resource);

        if (filled($this->customLocation)) {
            try {
                CheckDatabaseImportServerFile::run($this->resource, $this->customLocation, $this->server, fn (string $path): bool => $this->serverFileExists($path));
                $this->filename = $this->customLocation;
                $this->fileSource = 'server';
                $this->discardS3Upload();
                $this->selectSqliteDatabaseFor($this->customLocation);
                $this->dispatch('success', 'The file exists.');
            } catch (DatabaseImportException $e) {
                $this->dispatch('error', $e->getMessage());
            } catch (\Throwable $e) {
                return handleError($e, $this);
            }
        }
    }

    public function updatedCustomLocation(): void
    {
        if ($this->fileSource === 'server') {
            $this->fileSource = null;
        }
    }

    /**
     * Called by the upload form after an upload is complete.
     */
    public function selectUploadedFile(string $name): void
    {
        $this->authorize('update', $this->resource);

        try {
            DatabaseImportUpload::run($this->resource);
        } catch (DatabaseImportException $e) {
            $this->fileSource = null;
            $this->dispatch('error', $e->getMessage());

            return;
        }

        $this->fileSource = 'upload';
        $this->customLocation = '';
        $this->discardS3Upload();
        $this->selectSqliteDatabaseFor($name);
    }

    /**
     * Starts an upload from the browser to the instance's import storage and returns the presigned URLs of its
     * parts. The browser PUTs the parts, then calls completeS3Upload().
     *
     * @return array{partSize: int, parts: list<array{number: int, url: string}>}|false
     */
    public function startS3Upload(string $filename, int $size): array|false
    {
        $this->authorizeS3Upload();
        $this->discardS3Upload();
        $this->fileSource = null;

        try {
            $started = DatabaseImportS3Upload::start($this->resource, (int) $this->resourceTeamId(), $filename, $size);
            $this->s3UploadId = $started['upload']->marker['upload_id'];

            return ['partSize' => $started['partSize'], 'parts' => $started['parts']];
        } catch (DatabaseImportException $e) {
            $this->dispatch('error', $e->getMessage());
        } catch (\Throwable $e) {
            handleError($e, $this);
        }

        return false;
    }

    /**
     * Completes the upload to the import storage after the browser uploaded all parts, and selects it for the import.
     */
    public function completeS3Upload(): bool
    {
        $this->authorizeS3Upload();

        $upload = $this->currentS3Upload();
        if (! $upload) {
            $this->dispatch('error', 'The upload was not found. Please upload the file again.');

            return false;
        }

        try {
            $upload->complete();
        } catch (\Throwable $e) {
            $this->discardS3Upload();
            $e instanceof DatabaseImportException ? $this->dispatch('error', $e->getMessage()) : handleError($e, $this);

            return false;
        }

        $this->fileSource = 's3-upload';
        $this->filename = $upload->marker['name'];
        $this->filesize = formatBytes($upload->marker['size']);
        $this->error = false;
        $this->customLocation = '';
        DatabaseImportUpload::discard($this->resource);
        $this->selectSqliteDatabaseFor($upload->marker['name']);

        return true;
    }

    /**
     * Called by the browser when an upload to an S3 storage fails or the user cancels it.
     */
    public function abortS3Upload(): void
    {
        $this->authorizeS3Upload();
        $this->discardS3Upload();
        if ($this->fileSource === 's3-upload') {
            $this->fileSource = null;
        }
    }

    private function authorizeS3Upload(): void
    {
        $this->authorize('uploadBackup', $this->resource);
        $this->authorize('update', $this->resource);
    }

    private function currentS3Upload(): ?DatabaseImportS3Upload
    {
        return $this->resource ? DatabaseImportS3Upload::findFor($this->resource, $this->s3UploadId) : null;
    }

    /**
     * Delete the upload to an S3 storage that was not imported, when the user selects another source or file.
     */
    private function discardS3Upload(): void
    {
        $this->currentS3Upload()?->discard();
        $this->s3UploadId = null;
    }

    protected function serverFileExists(string $path): bool
    {
        return CheckDatabaseImportServerFile::fileExists($this->server, $path);
    }

    public function runImport(string $password = ''): bool|string
    {
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        $this->authorize('update', $this->resource);

        try {
            RunDatabaseImport::assertContainer($this->container);
            if (! in_array($this->fileSource, ['upload', 's3-upload', 'server'], true)) {
                throw new DatabaseImportException('Please select a file to import.');
            }
            RunDatabaseImport::assertServer($this->server);
        } catch (DatabaseImportException $e) {
            $this->dispatch('error', $e->getMessage());

            return true;
        }

        try {
            $this->importRunning = true;
            if ($this->fileSource !== 's3-upload') {
                $this->discardS3Upload();
            }
            $source = match ($this->fileSource) {
                'upload' => $this->restoreOptions('upload'),
                's3-upload' => $this->restoreOptions('s3-upload', uploadId: $this->s3UploadId),
                default => $this->restoreOptions('server', path: $this->customLocation),
            };
            $activity = RunDatabaseImport::run($this->resource, $source);
            if ($this->fileSource === 's3-upload') {
                // The import cleanup deletes the file now.
                $this->s3UploadId = null;
            }
            $this->activityId = $activity->id;
            $this->dispatch('activityMonitor', $activity->id);
            $this->dispatch('databaserestore');
        } catch (DatabaseImportException $e) {
            $this->importRunning = false;
            $this->dispatch('error', $e->getMessage());
        } catch (\Throwable $e) {
            $this->importRunning = false;
            handleError($e, $this);

            return true;
        } finally {
            $this->filename = null;
            $this->fileSource = null;
            $this->importCommands = [];
        }

        return true;
    }

    public function loadAvailableS3Storages()
    {
        // Updates skip mount(): the database can be deleted, or the access to it revoked, while the form is open.
        if ($this->resourceTeamId() === null) {
            $this->availableS3Storages = [];

            return;
        }
        $this->authorize('view', $this->resource);

        $this->availableS3Storages = ListDatabaseImportS3Storages::run($this->resource);
    }

    public function updatedS3Path($value)
    {
        // Reset validation state when path changes
        $this->s3FileSize = null;

        // Ensure path starts with a slash
        if ($value !== null && $value !== '') {
            $this->s3Path = str($value)->trim()->start('/')->value();
        }
    }

    public function updatedS3StorageId()
    {
        // Reset validation state when storage changes
        $this->s3FileSize = null;
    }

    public function checkS3File()
    {
        $this->authorize('update', $this->resource);

        try {
            $this->s3FileSize = CheckDatabaseImportS3File::run($this->resource, $this->s3StorageId, $this->s3Path);
            $this->selectSqliteDatabaseFor(ltrim($this->s3Path, '/'));

            $this->dispatch('success', 'File found in the storage. Size: '.formatBytes($this->s3FileSize));
        } catch (DatabaseImportException $e) {
            $this->dispatch('error', $e->getMessage());
        } catch (\Throwable $e) {
            $this->s3FileSize = null;

            return handleError($e, $this);
        }
    }

    public function restoreFromS3(string $password = ''): bool|string
    {
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        $this->authorize('update', $this->resource);

        try {
            RunDatabaseImport::assertContainer($this->container);
            if (! $this->s3StorageId || blank($this->s3Path)) {
                throw new DatabaseImportException('Please select a storage and provide a path first.');
            }
            if (is_null($this->s3FileSize)) {
                throw new DatabaseImportException('Please check the file first by clicking "Check File".');
            }
            RunDatabaseImport::assertServer($this->server);
        } catch (DatabaseImportException $e) {
            $this->dispatch('error', $e->getMessage());

            return true;
        }

        try {
            $this->importRunning = true;
            $this->discardS3Upload();
            $activity = RunDatabaseImport::run($this->resource, $this->restoreOptions('s3', path: $this->s3Path, s3StorageUuid: (string) $this->s3StorageId));
            $this->activityId = $activity->id;
            $this->dispatch('activityMonitor', $activity->id);
            $this->dispatch('databaserestore');
            $this->dispatch('info', 'Restoring database from the storage. Progress will be shown in the activity monitor...');
        } catch (DatabaseImportException $e) {
            $this->importRunning = false;
            $this->dispatch('error', $e->getMessage());
        } catch (\Throwable $e) {
            $this->importRunning = false;
            handleError($e, $this);

            return true;
        }

        return true;
    }

    /**
     * The database field shows only for a backup of one database, so its value does not apply to a full restore.
     */
    private function selectedPostgresDatabase(): ?string
    {
        return $this->dumpAll || $this->postgresDatabase === '' ? null : $this->postgresDatabase;
    }

    /**
     * The database that a PostgreSQL backup of one database is restored into when none is selected.
     */
    #[Computed]
    public function defaultPostgresDatabase(): string
    {
        $resource = $this->resource;

        return $resource instanceof StandalonePostgresql
            ? ($resource->postgres_db ?: $resource->postgres_user ?: 'POSTGRES_DB')
            : 'POSTGRES_DB';
    }

    /**
     * What the restore does with the current options, for the confirmation dialog.
     *
     * @return list<string>
     */
    public function restoreActions(): array
    {
        if ($this->dumpAll) {
            return ['All databases on this database server are dropped and replaced by the backup.'];
        }

        $target = match ($this->resourceDbType) {
            'standalone-postgresql', 'postgresql' => $this->selectedPostgresDatabase() ?? $this->defaultPostgresDatabase,
            'standalone-sqlite' => $this->sqliteDatabase,
            default => null,
        };

        return array_values(array_filter([
            $target === null ? 'The backup is restored into this database.' : "The backup is restored into the database \"{$target}\".",
            $this->selectedPostgresDatabase() !== null && $this->createDatabase ? 'The database is created if it does not exist.' : null,
            $this->replaceExisting ? 'Data that already exists in the database is replaced by the backup.' : null,
        ]));
    }

    public function buildRestoreCommand(string $tmpPath): string
    {
        return app(DatabaseImportCommandBuilder::class)->buildRestoreCommand($this->resource, $tmpPath, $this->dumpAll, $this->replaceExisting, $this->keepOwners, $this->sqliteDatabase, $this->restoreMysqlUsers, $this->selectedPostgresDatabase(), $this->createDatabase);
    }
}
