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
use App\Models\StandaloneSqlite;
use App\Support\DatabaseImport\DatabaseImportCommandBuilder;
use App\Support\DatabaseImport\DatabaseImportException;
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

    public bool $isUploading = false;

    public int $progress = 0;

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
     * SQLite: the database file to restore into. Always one of the database's own files.
     */
    public ?string $sqliteDatabase = null;

    public string $restoreCommandText = '';

    public string $customLocation = '';

    /**
     * The file source the user selected: 'upload' after a completed upload, 'server' after a checked server path.
     * Only the server sets it, so an import never falls back to an older upload.
     */
    #[Locked]
    public ?string $fileSource = null;

    public ?int $activityId = null;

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
    private function restoreOptions(string $type, ?string $path = null, ?string $s3StorageUuid = null): DatabaseImportSource
    {
        return new DatabaseImportSource($type, path: $path, s3StorageUuid: $s3StorageUuid, dumpAll: $this->dumpAll, replaceExisting: $this->replaceExisting, keepOwners: $this->keepOwners, sqliteDatabase: $this->sqliteDatabase, restoreMysqlUsers: $this->restoreMysqlUsers);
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
        $this->selectSqliteDatabaseFor($name);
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
            if (! in_array($this->fileSource, ['upload', 'server'], true)) {
                throw new DatabaseImportException('Please select a file to import.');
            }
            RunDatabaseImport::assertServer($this->server);
        } catch (DatabaseImportException $e) {
            $this->dispatch('error', $e->getMessage());

            return true;
        }

        try {
            $this->importRunning = true;
            $source = $this->fileSource === 'upload'
                ? $this->restoreOptions('upload')
                : $this->restoreOptions('server', path: $this->customLocation);
            $activity = RunDatabaseImport::run($this->resource, $source);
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

    public function buildRestoreCommand(string $tmpPath): string
    {
        return app(DatabaseImportCommandBuilder::class)->buildRestoreCommand($this->resource, $tmpPath, $this->dumpAll, $this->replaceExisting, $this->keepOwners, $this->sqliteDatabase, $this->restoreMysqlUsers);
    }
}
