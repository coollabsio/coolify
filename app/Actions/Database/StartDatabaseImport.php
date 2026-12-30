<?php

namespace App\Actions\Database;

use App\Helpers\SshMultiplexingHelper;
use App\Helpers\SshRetryHandler;
use App\Jobs\CoolifyTask;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandaloneSqlite;
use App\Models\SwarmDocker;
use App\Services\RcloneTransfer;
use App\Support\DatabaseBackupFileValidator;
use App\Support\DatabaseImport\DatabaseImportCleanup;
use App\Support\DatabaseImport\DatabaseImportCommandBuilder;
use App\Support\DatabaseImport\DatabaseImportException;
use App\Support\DatabaseImport\DatabaseImportS3Upload;
use App\Support\DatabaseImport\DatabaseImportSource;
use App\Support\DatabaseOperationReservation;
use App\Support\ResourceStartActivity;
use App\Support\S3StorageUnreachable;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;
use Throwable;

class StartDatabaseImport
{
    use AsAction;

    public const MAX_BYTES = 10 * 1024 * 1024 * 1024;

    public const LOCK_SECONDS = 1800;

    /** Bytes that must stay free on the database server after the copies of an import. */
    public const SERVER_MIN_FREE_BYTES = 1024 * 1024 * 1024;

    public const OWN_BACKUPS_ONLY_MESSAGE = 'You can import only backups of this database. Importing other files needs write access on the whole team.';

    public function __construct(private readonly DatabaseImportCommandBuilder $commands) {}

    public static function lockKey(string $resourceUuid): string
    {
        return "database-import:{$resourceUuid}";
    }

    /**
     * True when the server path or S3 key can be imported into the database. Without write access on the whole
     * team, a user can import only the backups of this database, not the files of other resources.
     */
    public static function allowsSourcePath(Model $resource, string $path): bool
    {
        if (Gate::allows('useTeamCredentials', $resource)) {
            return true;
        }

        $teamId = $resource->team()?->id;
        if ($teamId === null) {
            return false;
        }

        // Same folders as DatabaseBackupJob. S3 keys are the local backup path without the leading slash.
        // The folder names end with the team ID and the database container name, so a rename keeps old backups.
        $directorySuffix = $resource instanceof ServiceDatabase
            ? $resource->name.'-'.$resource->service?->uuid
            : $resource->uuid;
        $pattern = '#^'.preg_quote(backup_dir().'/databases/', '#').'[^/]*-'.preg_quote((string) $teamId, '#')
            .'/[^/]*-'.preg_quote((string) $directorySuffix, '#').'/[^/]+$#';

        return preg_match($pattern, '/'.ltrim($path, '/')) === 1;
    }

    public function handle(Model $resource, DatabaseImportSource $source, int $teamId): Activity
    {
        if (! $this->commands->supports($resource)) {
            throw new DatabaseImportException('Database imports are not supported for this database type.');
        }
        if (! str($resource->status)->startsWith('running')) {
            throw new DatabaseImportException('The database must be running before an import can start.');
        }
        $sqliteDatabase = $this->sqliteRestoreTarget($resource, $source);
        $this->assertPostgresRestoreTarget($resource, $source);

        [$server, $container, $network] = $this->target($resource);
        $destination = $resource instanceof ServiceDatabase ? $resource->service?->destination : $resource->destination;
        if ($destination instanceof SwarmDocker) {
            throw new DatabaseImportException('Database imports are not supported for Swarm servers yet.', 501);
        }
        if (! $server || ! ValidationPatterns::isValidContainerName($container)) {
            throw new DatabaseImportException('The database server or container is invalid.', 400);
        }

        $lock = Cache::lock(self::lockKey($resource->uuid), self::LOCK_SECONDS);

        if (! $lock->get()) {
            throw new DatabaseImportException('A database import is already running.', 409);
        }

        // A start or restart can be queued without an activity yet: its reservation blocks the import.
        // The import holds the reservation until its own activity exists.
        $reservation = null;

        try {
            $reservation = DatabaseOperationReservation::acquire($resource->uuid);
            if ($reservation === null) {
                throw new DatabaseImportException(ResourceStartActivity::DATABASE_OPERATION_IN_PROGRESS_MESSAGE, 409);
            }

            return $this->startImport($resource, $source, $teamId, $server, $container, $network, $sqliteDatabase);
        } finally {
            DatabaseOperationReservation::release($resource->uuid, $reservation);
            $lock->release();
        }
    }

    private function startImport(Model $resource, DatabaseImportSource $source, int $teamId, Server $server, string $container, string $network, ?string $sqliteDatabase): Activity
    {
        $active = ResourceStartActivity::active($resource->uuid, ResourceStartActivity::DATABASE_IMPORT_OPERATION, $teamId);
        if (ResourceStartActivity::failStale($active)->isNotEmpty()) {
            throw new DatabaseImportException('A database import is already running.', 409);
        }
        $activeStarts = ResourceStartActivity::active($resource->uuid, ResourceStartActivity::DATABASE_START_OPERATION, $teamId);
        if (ResourceStartActivity::failStale($activeStarts)->isNotEmpty()) {
            throw new DatabaseImportException(ResourceStartActivity::DATABASE_OPERATION_IN_PROGRESS_MESSAGE, 409);
        }

        $operation = (string) Str::uuid();
        $containerPath = "/tmp/restore_{$operation}";
        $scriptPath = "/tmp/restore_{$operation}.sh";
        $commandList = [];
        $cleanup = ['container' => $container, 'containerTmpPath' => $containerPath, 'scriptPath' => $scriptPath, 'serverId' => $server->id, 'operationUuid' => $operation];

        if ($source->type === 'upload') {
            $staged = $source->uploadId
                ? "upload/imports/{$teamId}/{$resource->uuid}/{$source->uploadId}/restore"
                : "upload/{$teamId}/{$resource->uuid}/restore";
            if (! Storage::exists($staged)) {
                throw new DatabaseImportException('The completed upload was not found.');
            }
            $local = Storage::path($staged);
            if ($this->commands->databaseType($resource) === 'postgresql' && DatabaseBackupFileValidator::fileContainsPostgresqlProgramExecution($local)) {
                Storage::delete($staged);
                throw new DatabaseImportException('The uploaded backup contains disallowed PostgreSQL restore directives.');
            }
            $this->assertServerHasRoomFor($server, (int) filesize($local));
            $serverPath = "/tmp/database-import-{$operation}";
            $magic = bin2hex((string) file_get_contents($local, length: 6));
            // scp gives the file on the server the mode of the local file. Mode 0600 keeps the file private in the shared /tmp.
            if (! chmod($local, 0600)) {
                throw new DatabaseImportException('Could not protect the uploaded backup before the copy to the server.');
            }
            instant_scp($local, $serverPath, $server);
            $source->uploadId ? Storage::deleteDirectory(dirname($staged)) : Storage::delete($staged);
            $commandList = [...$commandList, ...$this->copyIntoContainer($serverPath, $magic, $server, $operation, $container, $containerPath, $cleanup)];
            $commandList[] = 'rm -f '.escapeshellarg($serverPath);
            $cleanup['serverTmpPath'] = $serverPath;
        } elseif ($source->type === 'server') {
            $this->assertServerPath($source->path);
            if (! self::allowsSourcePath($resource, $source->path)) {
                throw new DatabaseImportException(self::OWN_BACKUPS_ONLY_MESSAGE, 403);
            }
            $size = (int) trim((string) instant_remote_process(['stat -c %s -- '.escapeshellarg($source->path)], $server));
            if ($size < 1 || $size > self::MAX_BYTES) {
                throw new DatabaseImportException('The backup file is empty or exceeds the 10 GiB limit.');
            }
            $this->assertServerHasRoomFor($server, $size);
            $magic = (string) instant_remote_process(['head -c 6 -- '.escapeshellarg($source->path).' | od -An -tx1'], $server);
            $commandList = [...$commandList, ...$this->copyIntoContainer($source->path, $magic, $server, $operation, $container, $containerPath, $cleanup)];
        } elseif ($source->type === 's3-upload') {
            $commandList = $this->downloadBrowserUpload($resource, $source, $teamId, $server, $operation, $network, $container, $containerPath, $cleanup);
        } else {
            $storage = S3Storage::ownedByCurrentTeamAPI($teamId)
                ->where(fn ($query) => $query->whereUuid($source->s3StorageUuid)->orWhere('id', ctype_digit((string) $source->s3StorageUuid) ? (int) $source->s3StorageUuid : -1))
                ->where('is_usable', true)->first();
            if (! $storage || ($storage->isS3() && ! ValidationPatterns::isValidS3BucketName($storage->bucket))) {
                throw new DatabaseImportException('S3 storage was not found or has an invalid bucket.');
            }
            $key = ltrim((string) $source->path, '/');
            $this->assertS3Path($key);
            if (! self::allowsSourcePath($resource, $key)) {
                throw new DatabaseImportException(self::OWN_BACKUPS_ONLY_MESSAGE, 403);
            }
            $disk = $storage->filesystem();
            $size = $disk->exists($key) ? (int) $disk->size($key) : null;
            if ($size === null || $size > self::MAX_BYTES) {
                throw new DatabaseImportException('The S3 backup was not found or exceeds the 10 GiB limit.');
            }
            $this->assertServerHasRoomFor($server, $size);
            $helper = "s3-restore-{$operation}";
            if ($storage->isS3()) {
                $downloadCommand = $this->startS3Helper($storage, $server, $helper, $network, $key);
            } else {
                // The rclone image has the BusyBox tools that streamFromHelper() needs.
                $transfer = new RcloneTransfer($storage, $server, $helper);
                try {
                    $transfer->start(network: $network);
                } catch (Throwable) {
                    instant_remote_process([$transfer->removeCommand()], $server, throwError: false);

                    throw new DatabaseImportException('Unable to start the restore helper.');
                }
                $downloadCommand = $transfer->downloadCommand($key, '/tmp/restore');
            }
            $commandList = [
                $downloadCommand,
                ...$this->streamFromHelper($helper, $container, $containerPath),
                'docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true',
            ];
            $cleanup['containerName'] = $helper;
        }

        if ($safety = $this->commands->buildPostgresSafetyCommand($resource, $container, $containerPath)) {
            $commandList[] = $safety;
        }
        $restore = base64_encode($this->commands->buildRestoreCommand($resource, $containerPath, $source->dumpAll, $source->replaceExisting, $source->keepOwners, $sqliteDatabase, $source->restoreMysqlUsers, $source->postgresDatabase, $source->createDatabase));
        $commandList[] = 'echo '.escapeshellarg($restore).' | base64 -d > '.escapeshellarg($scriptPath);
        $commandList[] = 'chmod +x '.escapeshellarg($scriptPath);
        $commandList[] = 'docker cp '.escapeshellarg($scriptPath).' '.escapeshellarg("{$container}:{$scriptPath}");
        $commandList[] = 'rm -f '.escapeshellarg($scriptPath);
        // The restore reports its own 124 and 255 as 1: Coolify reads those exit codes of the SSH
        // command as a local timeout or a lost connection and then stops the restore.
        $commandList[] = 'docker exec '.escapeshellarg($container).' sh -c '.escapeshellarg('"$0"; status=$?; [ "$status" -ne 124 ] && [ "$status" -ne 255 ] || status=1; exit "$status"').' '.escapeshellarg($scriptPath);

        // The operation properties are set when the activity is created: the CoolifyTask job can
        // load and save the activity before a later update, which would drop them again.
        // The cleanup data (names and paths only, no credentials) lets Coolify stop and clean up
        // an import that it fails after a restart or because it is stale.
        return remote_process($commandList, $server, type_uuid: $resource->uuid, model: $resource, callEventOnFinish: 'DatabaseImportFinished', callEventData: $cleanup, timeout: CoolifyTask::longRunningTimeoutSeconds(), properties: [
            'operation' => ResourceStartActivity::DATABASE_IMPORT_OPERATION,
            'resource_kind' => $resource instanceof ServiceDatabase ? 'service_database' : 'standalone_database',
            'operation_uuid' => $operation,
            DatabaseImportCleanup::PROPERTY => DatabaseImportCleanup::storable($cleanup),
        ]);
    }

    /**
     * Downloads a file that the browser uploaded to the instance's import storage. That storage belongs to the root
     * team, so the server gets only a presigned URL of the one object, never the keys of the storage.
     *
     * @param  array<string, mixed>  $cleanup
     * @return list<string>
     */
    private function downloadBrowserUpload(Model $resource, DatabaseImportSource $source, int $teamId, Server $server, string $operation, string $network, string $container, string $containerPath, array &$cleanup): array
    {
        $upload = DatabaseImportS3Upload::find($teamId, $source->uploadId);
        $storage = $upload?->storage();
        if (! $upload || ! $storage || ! $upload->belongsTo($resource) || ! $upload->isCompleted()) {
            throw new DatabaseImportException('The uploaded file was not found. Please upload it again.');
        }
        $this->assertServerHasRoomFor($server, (int) $upload->marker['size']);

        $helper = "s3-restore-{$operation}";
        try {
            instant_remote_process([
                'docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true',
                'docker run -d --network '.escapeshellarg($network).' --name '.escapeshellarg($helper).' '.escapeshellarg(coolifyHelperImage().':'.getHelperVersion()).' sleep 86400',
            ], $server);
            $downloadCommand = $storage->prepareCurlDownload($server, $helper, $upload->marker['key'], '/tmp/restore');
        } catch (Throwable) {
            instant_remote_process(['docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true'], $server, throwError: false);

            throw new DatabaseImportException('Unable to start the S3 restore helper.');
        }
        $cleanup['containerName'] = $helper;
        $cleanup['uploadTeamId'] = $teamId;
        $cleanup['uploadId'] = $upload->marker['upload_id'];
        // The cleanup deletes the file after the import; the marker stays as a fallback for the cleanup command.
        $upload->touch();

        return [
            $downloadCommand,
            ...$this->streamFromHelper($helper, $container, $containerPath),
            'docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true',
        ];
    }

    /**
     * An import copies the backup to the server or into a helper container, and then into the database
     * container. So /tmp and the Docker data directory of the server need about two times the backup size.
     * When the free space cannot be read, the import starts.
     */
    private function assertServerHasRoomFor(Server $server, int $backupBytes): void
    {
        $paths = ['/tmp'];
        $dockerRoot = trim((string) instant_remote_process(["docker info --format '{{.DockerRootDir}}'"], $server, throwError: false));
        if (str_starts_with($dockerRoot, '/') && ! preg_match('/\\s/', $dockerRoot)) {
            $paths[] = $dockerRoot;
        }

        $output = (string) instant_remote_process(['df -Pk -- '.implode(' ', array_map('escapeshellarg', $paths))], $server, throwError: false);
        $freeBytes = collect(preg_split('/\\R/', trim($output)))
            ->skip(1)
            ->map(fn (string $line): string => preg_split('/\\s+/', trim($line))[3] ?? '')
            ->filter(fn (string $kilobytes): bool => ctype_digit($kilobytes))
            ->map(fn (string $kilobytes): int => (int) $kilobytes * 1024);
        if ($freeBytes->isEmpty()) {
            return;
        }

        $neededBytes = 2 * $backupBytes + self::SERVER_MIN_FREE_BYTES;
        if ($freeBytes->min() < $neededBytes) {
            throw new DatabaseImportException(sprintf(
                'The database server has %.1f GiB free disk space, but the import needs about %.1f GiB: two copies of the backup and 1 GiB that stays free.',
                $freeBytes->min() / 1024 ** 3,
                $neededBytes / 1024 ** 3,
            ), 507);
        }
    }

    private function target(Model $resource): array
    {
        if ($resource instanceof ServiceDatabase) {
            return [$resource->service?->server, $resource->name.'-'.$resource->service?->uuid, $resource->service?->destination?->network ?? 'coolify'];
        }

        return [$resource->destination?->server, $resource->uuid, $resource->destination?->network ?? 'coolify'];
    }

    /**
     * The SQLite file a backup is restored into. It must be one of the database's own files; without
     * a choice it is the file named in the backup path, else the first file.
     */
    private function sqliteRestoreTarget(Model $resource, DatabaseImportSource $source): ?string
    {
        if (! $resource instanceof StandaloneSqlite) {
            return null;
        }

        $file = $source->sqliteDatabase ?? $resource->defaultRestoreFile($source->type === 'upload' ? null : $source->path);
        if ($file === null || ! in_array($file, $resource->databaseFiles(), true)) {
            throw new DatabaseImportException('The SQLite database file is not one of the files of this database.');
        }

        return $file;
    }

    /**
     * Only a PostgreSQL backup of one database can be restored into a selected database.
     */
    private function assertPostgresRestoreTarget(Model $resource, DatabaseImportSource $source): void
    {
        if ($source->postgresDatabase === null) {
            if ($source->createDatabase) {
                throw new DatabaseImportException('Select the PostgreSQL database to create.');
            }

            return;
        }
        if ($source->dumpAll || $this->commands->databaseType($resource) !== 'postgresql') {
            throw new DatabaseImportException('Only a PostgreSQL backup of one database can be restored into a selected database.');
        }
        if (! ValidationPatterns::isValidPostgresRestoreDatabase($source->postgresDatabase)) {
            throw new DatabaseImportException('The PostgreSQL database name is invalid. Use letters, numbers, dots, dashes, and underscores (at most 63 characters). Template databases are not allowed.');
        }
    }

    /**
     * Server backups can have any file name; the restore script checks the format.
     * Paths must be valid UTF-8: escapeshellarg() drops invalid bytes, so the shell would get another path.
     */
    private function assertServerPath(?string $path): void
    {
        if (! $path || ! mb_check_encoding($path, 'UTF-8') || ! str_starts_with($path, '/') || preg_match('/\.\.|[$()`|;&><\r\n\0\'"\\\\]/', $path)) {
            throw new DatabaseImportException('The server path is invalid.');
        }
    }

    private function assertS3Path(string $path): void
    {
        if ($path === '' || ! mb_check_encoding($path, 'UTF-8') || preg_match('/\.\.|[$()`|;&><\r\n\0\'"\\\\]/', $path) || ! DatabaseBackupFileValidator::hasAllowedExtension(basename($path))) {
            throw new DatabaseImportException('The S3 path is invalid.');
        }
    }

    /**
     * Copies a backup into the database container. bz2, xz and zip backups go through
     * the Coolify helper image, because database images do not ship those tools.
     *
     * @param  array<string, mixed>  $cleanup
     * @return list<string>
     */
    private function copyIntoContainer(string $path, string $magic, Server $server, string $operation, string $container, string $containerPath, array &$cleanup): array
    {
        $magic = strtolower((string) preg_replace('/[^0-9a-f]/i', '', $magic));
        if (! preg_match('/^(425a68|fd377a585a00|504b0304)/', $magic)) {
            return ['docker cp '.escapeshellarg($path).' '.escapeshellarg("{$container}:{$containerPath}")];
        }

        $helper = "backup-decompress-{$operation}";
        $image = escapeshellarg(coolifyHelperImage().':'.getHelperVersion());

        try {
            instant_remote_process([
                'docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true',
                'docker run -d --network none --name '.escapeshellarg($helper).' '.$image.' sleep 86400',
            ], $server);
        } catch (Throwable) {
            instant_remote_process(['docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true'], $server, throwError: false);

            throw new DatabaseImportException('Unable to start the backup decompression helper.');
        }
        $cleanup['containerName'] = $helper;

        return [
            'docker cp '.escapeshellarg($path).' '.escapeshellarg("{$helper}:/tmp/restore"),
            ...$this->streamFromHelper($helper, $container, $containerPath),
            'docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true',
        ];
    }

    /**
     * Prepares /tmp/restore in a helper container, then streams it into the database
     * container. Preparing first keeps decompression failures from being lost in a pipe.
     *
     * @return list<string>
     */
    private function streamFromHelper(string $helper, string $container, string $containerPath): array
    {
        $target = escapeshellarg($containerPath);
        $writer = "cat > {$target} && [ -s {$target} ] || { echo 'The backup is empty or could not be read.' >&2; exit 1; }";

        return [
            'docker exec '.escapeshellarg($helper).' sh -c '.escapeshellarg($this->commands->buildNormalizeScript('/tmp/restore', '/tmp/restore.prepared')),
            'docker exec '.escapeshellarg($helper).' cat /tmp/restore.prepared | docker exec -i '.escapeshellarg($container).' sh -c '.escapeshellarg($writer),
        ];
    }

    /**
     * Starts the S3 restore helper and sets its `s3temp` mc alias, or the curl config for endpoints with a path.
     * The S3 keys go to mc through the stdin of a separate SSH process, so they are not in the arguments of any
     * process on Coolify or on the server. The helper is removed when either step fails.
     *
     * @return string The command that downloads $key to /tmp/restore in the helper.
     */
    private function startS3Helper(S3Storage $storage, Server $server, string $helper, string $network, string $key): string
    {
        $image = coolifyHelperImage().':'.getHelperVersion();

        try {
            instant_remote_process([
                'docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true',
                'docker run -d --network '.escapeshellarg($network)
                    .' --name '.escapeshellarg($helper)
                    .' '.$storage->minioClientEnvOptions()
                    .' '.escapeshellarg($image).' sleep 86400',
            ], $server);
            if ($storage->usesCurlTransfer()) {
                return $storage->prepareCurlDownload($server, $helper, $key, '/tmp/restore');
            }
            $resolveOptions = $storage->minioClientResolveOptions($server, $image, $network);
            $this->setMinioClientAlias($storage, $server, $helper, $resolveOptions);

            return 'docker exec '.escapeshellarg($helper).' mc cp'.$resolveOptions.' '.escapeshellarg("s3temp/{$storage->bucket}/{$key}").' /tmp/restore';
        } catch (Throwable $exception) {
            instant_remote_process(['docker rm -f '.escapeshellarg($helper).' 2>/dev/null || true'], $server, throwError: false);

            throw new DatabaseImportException($exception instanceof S3StorageUnreachable ? $exception->getMessage() : 'Unable to start the S3 restore helper.');
        }
    }

    private function setMinioClientAlias(S3Storage $storage, Server $server, string $helper, string $resolveOptions): void
    {
        $remoteCommand = ($server->isNonRoot() ? 'sudo ' : '').'docker exec -i '.escapeshellarg($helper)
            .' mc alias set'.$resolveOptions.$storage->minioClientAliasOptions().' s3temp '.escapeshellarg((string) $storage->endpoint).' >/dev/null';
        $timeout = (int) config('constants.ssh.command_timeout');

        SshRetryHandler::retry(
            function () use ($server, $remoteCommand, $storage, $timeout) {
                $sshCommand = SshMultiplexingHelper::generateSshStdinCommand($server, $remoteCommand, disableMultiplexing: true, commandTimeout: $timeout);
                $process = runSshProcess($sshCommand, $timeout, $storage->key."\n".$storage->secret."\n");

                if ($process->exitCode() !== 0) {
                    excludeCertainErrors($process->errorOutput(), $process->exitCode());
                }
            },
            ['server' => $server->ip, 'function' => 'setMinioClientAlias'],
        );
    }
}
