<?php

use App\Helpers\SshMultiplexingHelper;
use App\Models\DatabaseBackupS3Replica;
use App\Models\EnvironmentVariable;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandaloneCassandra;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\SwarmDocker;
use App\Services\Access\AccessResolver;
use App\Support\DeletesEmptyDirectories;
use App\Support\PostgresUser;
use Illuminate\Filesystem\FilesystemAdapter;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;
use Psr\Http\Message\ResponseInterface;
use Symfony\Component\HttpFoundation\File\Exception\FileNotFoundException;
use Symfony\Component\HttpFoundation\StreamedResponse;

function create_standalone_postgresql($environmentId, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null, string $databaseImage = 'postgres:19-alpine'): StandalonePostgresql
{
    $database = new StandalonePostgresql;
    $database->uuid = new_public_id();
    $database->name = 'postgresql-database-'.$database->uuid;
    $database->image = $databaseImage;
    $database->postgres_password = Str::password(length: 64, symbols: false);
    $database->environment_id = $environmentId;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    if (blank($otherData['postgres_user'] ?? null) && PostgresUser::isSupabaseImage($database->getAttributes()['image'])) {
        $database->postgres_user = PostgresUser::SUPABASE_ADMIN;
    }
    $database->save();

    return $database;
}

function create_standalone_redis($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneRedis
{
    $database = new StandaloneRedis;
    $database->uuid = new_public_id();
    $database->name = 'redis-database-'.$database->uuid;

    $redis_password = Str::password(length: 64, symbols: false);
    if ($otherData && isset($otherData['redis_password'])) {
        $redis_password = $otherData['redis_password'];
        unset($otherData['redis_password']);
    }

    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    EnvironmentVariable::create([
        'key' => 'REDIS_PASSWORD',
        'value' => $redis_password,
        'resourceable_type' => StandaloneRedis::class,
        'resourceable_id' => $database->id,
        'is_shared' => false,
    ]);

    EnvironmentVariable::create([
        'key' => 'REDIS_USERNAME',
        'value' => 'default',
        'resourceable_type' => StandaloneRedis::class,
        'resourceable_id' => $database->id,
        'is_shared' => false,
    ]);

    return $database;
}

function create_standalone_mongodb($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneMongodb
{
    $database = new StandaloneMongodb;
    $database->uuid = new_public_id();
    $database->name = 'mongodb-database-'.$database->uuid;
    $database->mongo_initdb_root_password = Str::password(length: 64, symbols: false);
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

function create_standalone_mysql($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneMysql
{
    $database = new StandaloneMysql;
    $database->uuid = new_public_id();
    $database->name = 'mysql-database-'.$database->uuid;
    $database->mysql_root_password = Str::password(length: 64, symbols: false);
    $database->mysql_password = Str::password(length: 64, symbols: false);
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

function create_standalone_mariadb($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneMariadb
{
    $database = new StandaloneMariadb;
    $database->uuid = new_public_id();
    $database->name = 'mariadb-database-'.$database->uuid;
    $database->mariadb_root_password = Str::password(length: 64, symbols: false);
    $database->mariadb_password = Str::password(length: 64, symbols: false);
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

function create_standalone_keydb($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneKeydb
{
    $database = new StandaloneKeydb;
    $database->uuid = new_public_id();
    $database->name = 'keydb-database-'.$database->uuid;
    $database->keydb_password = Str::password(length: 64, symbols: false);
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

function create_standalone_dragonfly($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneDragonfly
{
    $database = new StandaloneDragonfly;
    $database->uuid = new_public_id();
    $database->name = 'dragonfly-database-'.$database->uuid;
    $database->dragonfly_password = Str::password(length: 64, symbols: false);
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

function create_standalone_clickhouse($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneClickhouse
{
    $database = new StandaloneClickhouse;
    $database->uuid = new_public_id();
    $database->name = 'clickhouse-database-'.$database->uuid;
    $database->clickhouse_admin_password = Str::password(length: 64, symbols: false);
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

function create_standalone_influxdb($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneInfluxdb
{
    $database = new StandaloneInfluxdb;
    $database->uuid = new_public_id();
    $database->name = 'influxdb-database-'.$database->uuid;
    $database->influxdb_admin_password = Str::password(length: 64, symbols: false);
    $database->influxdb_admin_token = Str::password(length: 64, symbols: false);
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

function create_standalone_cassandra($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneCassandra
{
    $database = new StandaloneCassandra;
    $database->uuid = new_public_id();
    $database->name = 'cassandra-database-'.$database->uuid;
    $database->image = 'cassandra:5.0';
    $database->cassandra_admin_user = 'cassandra';
    $database->cassandra_admin_password = Str::password(length: 64, symbols: false);
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

function create_standalone_sqlite($environment_id, StandaloneDocker|SwarmDocker $destination, ?array $otherData = null): StandaloneSqlite
{
    $database = new StandaloneSqlite;
    $database->uuid = new_public_id();
    $database->name = 'sqlite-database-'.$database->uuid;
    $database->image = 'peakimages/sqlite:3.54.1-v0.4.0';
    $database->environment_id = $environment_id;
    $database->destination_id = $destination->id;
    $database->destination_type = $destination->getMorphClass();
    if ($otherData) {
        $database->fill($otherData);
    }
    $database->save();

    return $database;
}

/**
 * Shell line that pipes $source into $sink and writes the output to $escapedFile. It fails when
 * either command fails: a plain pipe only reports the exit status of $sink, so a failed dump
 * would still leave a small, valid archive. POSIX sh (dash, BusyBox ash); no pipefail needed.
 */
function pipeToFileKeepingExitStatus(string $source, string $sink, string $escapedFile): string
{
    return 'status=$( { { '.$source.'; echo $? >&3; } | '.$sink.' > '.$escapedFile.'; } 3>&1 ) && [ "$status" -eq 0 ]';
}

function deleteBackupsLocally(string|array|null $filenames, Server $server, bool $throwError = false): void
{
    if (empty($filenames)) {
        return;
    }
    if (is_string($filenames)) {
        $filenames = [$filenames];
    }
    $quotedFiles = array_map(fn ($file) => escapeshellarg($file), $filenames);
    instant_remote_process(['rm -f '.implode(' ', $quotedFiles)], $server, throwError: $throwError);

    $foldersToCheck = collect($filenames)->map(fn ($file) => dirname($file))->unique();
    $foldersToCheck->each(fn ($folder) => deleteEmptyBackupFolder($folder, $server));
}

/**
 * Creates a local backup directory that only its owner can open. Backup files are written by a root shell with the
 * default umask (0644), so the closed directory keeps them from other users of the server. On a server with a
 * non-root SSH user, the directory gets the ownership step that the sudo parser adds only to unquoted paths, as
 * every other directory that Coolify creates there. Backup downloads read the files with sudo.
 *
 * @return list<string>
 */
function backupDirectoryCommands(string $directory, Server $server): array
{
    $directory = escapeshellarg($directory);
    $commands = [...closeDataDirectoryCommands($server), 'mkdir -p '.$directory];
    if ($server->isNonRoot()) {
        $commands[] = ownershipCommand($directory, $server);
    }
    $commands[] = 'chmod 700 '.$directory;

    return $commands;
}

/**
 * Streams a backup file from the server through the server's SSH connection: the same host key check, Cloudflare
 * tunnel, and sudo rules as every other command on the server.
 */
function streamBackupFromServer(Server $server, string $filename, string $contentType): StreamedResponse
{
    $privateKey = $server->privateKey;
    if (! $privateKey || $privateKey->team_id !== $server->team_id) {
        throw new RuntimeException('Private key not found for this server.');
    }

    $file = escapeshellarg($filename);
    $size = instant_remote_process(["test -f {$file} && stat -c %s -- {$file}"], $server, throwError: false);
    if (! is_string($size) || ! ctype_digit($size)) {
        throw new FileNotFoundException($filename);
    }
    $readCommand = $server->isNonRoot() ? parseCommandsByLineForSudo(collect(["cat -- {$file}"]), $server)[0] : "cat -- {$file}";
    // No timeout: a large backup can take longer than the command timeout to download.
    $sshCommand = SshMultiplexingHelper::generateSshStdinCommand($server, $readCommand, commandTimeout: 0);

    return new StreamedResponse(function () use ($sshCommand, $size, $filename) {
        if (ob_get_level()) {
            ob_end_clean();
        }
        $stderr = tmpfile();
        $process = proc_open($sshCommand, [0 => ['file', '/dev/null', 'r'], 1 => ['pipe', 'w'], 2 => $stderr], $pipes);
        if (! is_resource($process)) {
            abort(500, 'Failed to open stream for the requested file.');
        }
        $sentBytes = 0;
        while (! feof($pipes[1])) {
            $chunk = fread($pipes[1], 65536);
            if ($chunk === false) {
                break;
            }
            $sentBytes += strlen($chunk);
            echo $chunk;
            flush();
        }
        fclose($pipes[1]);
        $exitCode = proc_close($process);

        // The status line is sent already. A body shorter than the Content-Length makes the client mark the download
        // as incomplete, so only report the failure: an error page here would become part of the file.
        if ($exitCode !== 0 || $sentBytes !== (int) $size) {
            rewind($stderr);
            report(new RuntimeException("Backup download of {$filename} failed after {$sentBytes} of {$size} bytes (exit code {$exitCode}): ".trim((string) stream_get_contents($stderr))));
        }
        fclose($stderr);
    }, 200, [
        'Content-Type' => $contentType,
        // A browser marks a download that ends early (lost connection, failed read) as incomplete.
        'Content-Length' => $size,
        'Content-Disposition' => 'attachment; filename="'.basename($filename).'"',
    ]);
}

function deleteBackupsS3(string|array|null $filenames, S3Storage $s3): void
{
    if (empty($filenames) || ! $s3) {
        return;
    }
    if (is_string($filenames)) {
        $filenames = [$filenames];
    }

    if (! $s3->isS3()) {
        deleteBackupsFromFileStorage($filenames, $s3);

        return;
    }

    try {
        $disk = Storage::build([
            'driver' => 's3',
            'key' => $s3->key,
            'secret' => $s3->secret,
            'credentials' => $s3->awsCredentials(),
            'region' => $s3->region,
            'bucket' => $s3->bucket,
            'endpoint' => $s3->endpoint,
            'use_path_style_endpoint' => $s3->usesPathStyleEndpoint(),
            'aws_url' => $s3->awsUrl(),
            'http_handler' => $s3->httpHandler(),
            // Without timeouts, an endpoint that accepts the connection and never answers blocks the caller forever.
            'http' => array_merge($s3->httpClientOptions(), [
                'connect_timeout' => S3Storage::CONNECTION_TIMEOUT_SECONDS,
                'timeout' => S3Storage::REQUEST_TIMEOUT_SECONDS,
                // Redirects are not followed, and the S3 client reads an unfollowed redirect as a deleted file.
                'on_headers' => function (ResponseInterface $response): void {
                    if ($response->getStatusCode() >= 300 && $response->getStatusCode() < 400) {
                        throw new RuntimeException("The S3 endpoint answered the delete with a redirect (HTTP {$response->getStatusCode()}).");
                    }
                },
            ]),
            'throw' => true,
        ]);
        $deleted = $disk->delete($filenames);
    } catch (Throwable $exception) {
        throw new RuntimeException('One or more S3 backup files could not be deleted.', previous: $exception);
    }

    if (! $deleted) {
        throw new RuntimeException('One or more S3 backup files could not be deleted.');
    }
}

/**
 * Deletes backup files from an SFTP, FTPS, or WebDAV storage. A file that is gone already counts as deleted, as on S3.
 *
 * @param  array<int, string>  $filenames
 */
function deleteBackupsFromFileStorage(array $filenames, S3Storage $storage): void
{
    try {
        $disk = $storage->filesystem();
        foreach ($filenames as $filename) {
            if ($disk->exists($filename) && ! $disk->delete($filename)) {
                throw new RuntimeException("{$filename} could not be deleted.");
            }
        }
    } catch (Throwable $exception) {
        throw new RuntimeException('One or more backup files could not be deleted from the '.$storage->type->label().' storage.', previous: $exception);
    }

    deleteEmptyFileStorageDirectories($disk, $filenames);
}

/**
 * Deletes the directories of deleted backup files that are empty now, and their empty parents, below the base path of
 * the storage. The server refuses a directory with content, so a file that another backup writes now stays.
 *
 * @param  array<int, string>  $filenames
 */
function deleteEmptyFileStorageDirectories(FilesystemAdapter $disk, array $filenames): void
{
    $adapter = $disk->getAdapter();
    if (! $adapter instanceof DeletesEmptyDirectories) {
        return;
    }

    $directories = collect($filenames)->map(fn (string $filename): string => dirname(trim($filename, '/')))->unique();
    foreach ($directories as $directory) {
        try {
            while ($directory !== '.' && $directory !== '' && $adapter->deleteEmptyDirectory($directory)) {
                $directory = dirname($directory);
            }
        } catch (Throwable $exception) {
            Log::warning('Could not delete an empty backup directory: '.$exception->getMessage());
        }
    }
}

function deleteEmptyBackupFolder($folderPath, Server $server): void
{
    $escapedPath = escapeshellarg($folderPath);
    $escapedParentPath = escapeshellarg(dirname($folderPath));

    $checkEmpty = instant_remote_process(["[ -d $escapedPath ] && [ -z \"$(ls -A $escapedPath)\" ] && echo 'empty' || echo 'not empty'"], $server, throwError: false);

    if (trim($checkEmpty) === 'empty') {
        instant_remote_process(["rmdir $escapedPath"], $server, throwError: false);
        $checkParentEmpty = instant_remote_process(["[ -d $escapedParentPath ] && [ -z \"$(ls -A $escapedParentPath)\" ] && echo 'empty' || echo 'not empty'"], $server, throwError: false);
        if (trim($checkParentEmpty) === 'empty') {
            instant_remote_process(["rmdir $escapedParentPath"], $server, throwError: false);
        }
    }
}

/**
 * Applies the retention settings. When the server cannot delete the local files, their executions stay and the error
 * is thrown after the S3 retention ran, so the next run tries again.
 */
function removeOldBackups($backup): void
{
    $localDeletionError = null;
    try {
        // When local backups are disabled, retain the local file until an S3 copy is available.
        $localBackupsToDelete = deleteOldBackupsLocally($backup);
        if ($localBackupsToDelete->isNotEmpty()) {
            $backup->executions()
                ->whereIn('id', $localBackupsToDelete->pluck('id'))
                ->update(['local_storage_deleted' => true]);
        }
    } catch (Throwable $e) {
        $localDeletionError = $e;
    }

    if ($backup->save_s3) {
        deleteOldBackupsFromS3($backup);
    }

    // Delete execution records when no local file and no S3 copy is left
    $backup->executions()
        ->where('local_storage_deleted', true)
        ->withoutLiveS3Copies()
        ->delete();

    if ($localDeletionError) {
        throw $localDeletionError;
    }
}

/**
 * Successful executions that fall outside the retention settings, newest execution first. The amount and the days
 * apply to each database that the schedule still backs up. The storage limit applies to all databases together and
 * keeps the newest backup of each of these databases. The backups of a database that the schedule no longer backs up
 * count against the whole schedule, so they expire as new backups come in.
 *
 * @param  Collection<int, ScheduledDatabaseBackupExecution>  $executions  Sorted newest first.
 * @param  array<int, string>|null  $activeDatabaseNames  The databases that the schedule backs up; null for all of them.
 * @return Collection<int, ScheduledDatabaseBackupExecution>
 */
function backupExecutionsOutsideRetention(Collection $executions, ?int $retentionAmount, ?int $retentionDays, int|float|null $maxStorageGB, ?array $activeDatabaseNames = null): Collection
{
    if ($executions->isEmpty()) {
        return collect();
    }

    $backupsToDelete = collect();
    $isActive = fn (string $databaseName): bool => $activeDatabaseNames === null || in_array($databaseName, $activeDatabaseNames, true);
    $executionsByDatabase = $executions->groupBy(fn (ScheduledDatabaseBackupExecution $execution) => (string) $execution->database_name);
    $activeExecutionsByDatabase = $executionsByDatabase->filter(fn (Collection $databaseExecutions, $databaseName) => $isActive((string) $databaseName));
    $inactiveExecutions = $executions->reject(fn (ScheduledDatabaseBackupExecution $execution) => $isActive((string) $execution->database_name));

    foreach ($activeExecutionsByDatabase as $databaseExecutions) {
        if ($retentionAmount > 0) {
            $backupsToDelete = $backupsToDelete->merge($databaseExecutions->skip($retentionAmount));
        }

        if ($retentionDays > 0) {
            $oldestAllowedDate = $databaseExecutions->first()->created_at->clone()->utc()->subDays($retentionDays);
            $backupsToDelete = $backupsToDelete->merge(
                $databaseExecutions->filter(fn ($execution) => $execution->created_at->utc() < $oldestAllowedDate)
            );
        }
    }

    if ($retentionAmount > 0) {
        $backupsToDelete = $backupsToDelete->merge(
            $executions->skip($retentionAmount)->reject(fn ($execution) => $isActive((string) $execution->database_name))
        );
    }

    if ($retentionDays > 0) {
        $oldestAllowedDate = $executions->first()->created_at->clone()->utc()->subDays($retentionDays);
        $backupsToDelete = $backupsToDelete->merge(
            $inactiveExecutions->filter(fn ($execution) => $execution->created_at->utc() < $oldestAllowedDate)
        );
    }

    if ($maxStorageGB > 0) {
        $maxStorageBytes = $maxStorageGB * pow(1024, 3);
        $newestIds = $activeExecutionsByDatabase->map(fn (Collection $databaseExecutions) => $databaseExecutions->first()->id);
        $totalSize = 0;

        foreach ($executions->reject(fn ($execution) => $newestIds->contains($execution->id)) as $backupExecution) {
            $totalSize += (int) $backupExecution->size;
            if ($totalSize > $maxStorageBytes) {
                $backupsToDelete->push($backupExecution);
            }
        }
    }

    return $backupsToDelete->unique('id')->values();
}

function deleteOldBackupsLocally($backup): Collection
{
    if (! $backup) {
        return collect();
    }

    $successfulBackups = $backup->executions()
        ->where('status', 'success')
        ->where('local_storage_deleted', false)
        ->when($backup->disable_local_backup, fn ($query) => $query
            ->whereHas('s3Replicas', fn ($query) => $query
                ->where('s3_uploaded', true)
                ->where('s3_storage_deleted', false)))
        ->orderBy('created_at', 'desc')
        ->orderBy('id', 'desc')
        ->get();

    $backupsToDelete = backupExecutionsOutsideRetention(
        $successfulBackups,
        $backup->database_backup_retention_amount_locally,
        $backup->database_backup_retention_days_locally,
        $backup->database_backup_retention_max_storage_locally,
        $backup->activeDatabaseNames(),
    );

    if ($backupsToDelete->isEmpty()) {
        return collect();
    }

    if ($backup->database_type === ServiceDatabase::class) {
        $server = $backup->database->service->server;
    } else {
        $server = $backup->database->destination->server;
    }

    if (! $server) {
        return collect();
    }

    $filesToDelete = $backupsToDelete
        ->filter(fn ($execution) => ! empty($execution->filename))
        ->pluck('filename')
        ->all();

    if (empty($filesToDelete)) {
        return collect();
    }

    deleteBackupsLocally($filesToDelete, $server, throwError: true);

    return $backupsToDelete;
}

/**
 * Applies the S3 retention settings to each destination separately. Copies in a storage that no longer exists are
 * marked as deleted.
 *
 * @return Collection<int, ScheduledDatabaseBackupExecution> The executions that lost at least one S3 copy.
 */
function deleteOldBackupsFromS3($backup): Collection
{
    if (! $backup) {
        return collect();
    }

    $liveReplicas = DatabaseBackupS3Replica::query()
        ->with('s3')
        ->whereHas('execution', fn ($query) => $query
            ->where('scheduled_database_backup_id', $backup->id)
            ->where('status', 'success'))
        ->where('s3_uploaded', true)
        ->where('s3_storage_deleted', false)
        ->get();

    $deletedReplicas = $liveReplicas->filter(fn (DatabaseBackupS3Replica $replica) => ! $replica->s3);
    $activeDatabaseNames = $backup->activeDatabaseNames();

    foreach ($liveReplicas->filter(fn (DatabaseBackupS3Replica $replica) => $replica->s3)->groupBy('s3_storage_id') as $replicas) {
        $successfulBackups = $backup->executions()
            ->whereIn('id', $replicas->pluck('execution_id'))
            ->orderBy('created_at', 'desc')
            ->orderBy('id', 'desc')
            ->get();

        $backupsToDelete = backupExecutionsOutsideRetention(
            $successfulBackups,
            $backup->database_backup_retention_amount_s3,
            $backup->database_backup_retention_days_s3,
            $backup->database_backup_retention_max_storage_s3,
            $activeDatabaseNames,
        );

        $filesToDelete = $backupsToDelete
            ->filter(fn ($execution) => ! empty($execution->filename))
            ->pluck('filename')
            ->all();

        if (empty($filesToDelete)) {
            continue;
        }

        try {
            deleteBackupsS3($filesToDelete, $replicas->first()->s3);
            $deletedReplicas = $deletedReplicas->merge($replicas->whereIn('execution_id', $backupsToDelete->pluck('id')));
        } catch (Throwable $e) {
            report($e);
        }
    }

    if ($deletedReplicas->isEmpty()) {
        return collect();
    }

    DatabaseBackupS3Replica::query()
        ->whereKey($deletedReplicas->pluck('id'))
        ->update(['s3_storage_deleted' => true]);

    $executions = $backup->executions()->whereIn('id', $deletedReplicas->pluck('execution_id')->unique())->get();
    $executions->each(fn (ScheduledDatabaseBackupExecution $execution) => $execution->refreshS3Summary());

    return $executions;
}

function isPublicPortAlreadyUsed(Server $server, int $port, ?string $id = null): bool
{
    // A member limited to some projects must still see the ports of every database on the server.
    $databases = app(AccessResolver::class)->withoutVisibilityScope(fn () => $server->databases());

    $query = $databases->where('public_port', $port)->where('is_public', true);
    if ($id) {
        $query = $query->where('id', '!=', $id);
    }

    return $query->isNotEmpty();
}
