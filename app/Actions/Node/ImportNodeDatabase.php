<?php

namespace App\Actions\Node;

use App\Actions\Database\StartDatabaseImport;
use App\Enums\NodeDatabaseType;
use App\Jobs\ImportNodeDatabaseJob;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Models\S3Storage;
use App\Models\User;
use App\Support\DatabaseBackupFileValidator;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\PendingRequest;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;
use Throwable;

/**
 * Imports an uploaded file or a file in team S3 into a cluster database (decision 0034). The
 * upload is staged at `upload/imports/<team>/<workload uuid>/<upload id>/restore`. Flux serves it
 * one time to the Sentinel token of the Node of the database (`database.import.v1`). An S3 file
 * goes to the Node with a presigned GET URL. Sentinel checks the size and the SHA-256 and streams
 * the file into the fixed restore command of the engine. The state of the latest import of each
 * database is in the cache, so the import page and the API can show it.
 */
class ImportNodeDatabase
{
    use AsAction;

    public const string CAPABILITY = 'database.import.v1';

    /** Import from a file on the server of the database, and `database.import.inspect` to check it. */
    public const string HOST_FILE_CAPABILITY = 'database.import.host_file.v1';

    public const int MAX_BYTES = 10 * 1024 * 1024 * 1024;

    /** The storage disk must keep this much free space after an upload. */
    public const int UPLOAD_RESERVE_BYTES = 2 * 1024 * 1024 * 1024;

    /** The Postgres check and the format check read at most this much of a file. */
    public const int SCAN_BYTES = 50 * 1024 * 1024;

    public const int TRANSFER_SECONDS = 3600;

    public const int TIMEOUT_SECONDS = 3600;

    public const int POLL_SECONDS = 2;

    public const int STATE_HOURS = 24;

    /** Extensions of DatabaseBackupFileValidator::ALLOWED_EXTENSIONS that a Node does not import. */
    public const array REFUSED_EXTENSIONS = ['zip', 'tar', 'tar.gz', 'tgz', 'bz2', 'xz'];

    public const string REFUSED_FORMAT_MESSAGE = 'ZIP, TAR, BZ2, and XZ files cannot be imported into a cluster database. Extract or decompress the file, or compress it with gzip, and upload it again.';

    public static function supports(NodeWorkload $workload): bool
    {
        return $workload->isDatabase() && $workload->database_type->dumpEngine() !== null;
    }

    /** The Node of the database, which must report `database.import.v1`. */
    public static function node(NodeWorkload $workload): Node
    {
        $node = DumpNodeDatabase::dataNode($workload);
        if ($node === null) {
            throw new RuntimeException('The database has no server. Deploy it first.');
        }
        $node->ensureReportedCapability(self::CAPABILITY);

        return $node;
    }

    public static function nodeSupportsImport(NodeWorkload $workload): bool
    {
        return DumpNodeDatabase::dataNode($workload)?->supportsCapability(self::CAPABILITY) === true;
    }

    public static function nodeSupportsHostFile(NodeWorkload $workload): bool
    {
        return DumpNodeDatabase::dataNode($workload)?->supportsCapability(self::HOST_FILE_CAPABILITY) === true;
    }

    /**
     * Checks a file on the server of the database, like the v4 "File path on the server": its size,
     * and the checks of `inspect()` on its first MiB, which Sentinel returns. The path can name any
     * file on the server, so only users with write access on the whole team may use it, like v4.
     *
     * @return array{0: array{compression: string, format: string}, 1: int}
     */
    public static function inspectHostFile(NodeWorkload $workload, string $path, ?User $user): array
    {
        if ($user === null || ! $user->can('useTeamCredentials', $workload)) {
            throw new RuntimeException('Only users with write access on the whole team can import a file from the server.');
        }
        if (! self::validHostPath($path)) {
            throw new RuntimeException('Enter the absolute path of a file on the server, such as /root/backup.sql.gz.');
        }
        $node = self::node($workload);
        $node->ensureReportedCapability(self::HOST_FILE_CAPABILITY);
        $data = SendFluxCommand::run('database.import.inspect', [
            'server_id' => $node->uuid,
            'command_id' => (string) Str::uuid(),
            'path' => $path,
        ]);
        $head = base64_decode((string) ($data['head_base64'] ?? ''), true);
        $size = (int) ($data['size_bytes'] ?? 0);
        if ($head === false || $head === '' || $size <= 0) {
            throw new RuntimeException('Sentinel returned an invalid answer for the file. Try again.');
        }
        $directory = self::uploadDirectory($workload).'/host-'.Str::lower(Str::random(12));
        Storage::put($directory.'/prefix', $head);
        try {
            return [self::inspect($workload, Storage::path($directory.'/prefix')), $size];
        } finally {
            Storage::deleteDirectory($directory);
        }
    }

    /** An absolute, clean path, as Sentinel accepts it: no `.` or `..` part, no `//`, no trailing `/`. */
    public static function validHostPath(string $path): bool
    {
        return strlen($path) > 1 && strlen($path) <= 4096 && str_starts_with($path, '/') && ! str_ends_with($path, '/')
            && ! str_contains($path, "\0") && ! str_contains($path, '//') && ! preg_match('#/\.\.?(/|$)#', $path);
    }

    /** The staging directory of the uploads of a database, relative to the local disk. */
    public static function uploadDirectory(NodeWorkload $workload): string
    {
        return 'upload/imports/'.$workload->team_id.'/'.$workload->uuid;
    }

    public static function stagedDirectory(NodeWorkload $workload, string $uploadId): string
    {
        if (! Str::isUuid($uploadId)) {
            throw new RuntimeException('The upload ID is invalid.');
        }

        return self::uploadDirectory($workload).'/'.$uploadId;
    }

    /**
     * The staged upload of the database that passed the checks, or null.
     *
     * @return array{upload_id: string, filename: string, size: int, compression: string, format: string, uploaded_at: string}|null
     */
    public static function stagedUpload(NodeWorkload $workload, ?string $uploadId = null): ?array
    {
        foreach (Storage::directories(self::uploadDirectory($workload)) as $directory) {
            $id = basename($directory);
            if (($uploadId !== null && $id !== $uploadId) || ! Str::isUuid($id) || ! Storage::exists($directory.'/restore') || ! Storage::exists($directory.'/upload.json')) {
                continue;
            }
            $meta = json_decode((string) Storage::get($directory.'/upload.json'), true);
            if (is_array($meta)) {
                return [
                    'upload_id' => $id,
                    'filename' => (string) ($meta['filename'] ?? 'restore'),
                    'size' => (int) Storage::size($directory.'/restore'),
                    'compression' => (string) ($meta['compression'] ?? 'none'),
                    'format' => (string) ($meta['format'] ?? ''),
                    'uploaded_at' => (string) ($meta['uploaded_at'] ?? ''),
                ];
            }
        }

        return null;
    }

    /** Deletes the staged uploads of the database, except `$keep`. One database has at most one staged upload. */
    public static function discardUploads(NodeWorkload $workload, ?string $keep = null): void
    {
        foreach (Storage::directories(self::uploadDirectory($workload)) as $directory) {
            if (basename($directory) !== $keep) {
                Storage::deleteDirectory($directory);
            }
        }
    }

    /**
     * The v4 extensions without the refused ones, plus `.rdb` and a `.zst` of each, which the dump
     * backups of cluster databases write.
     */
    public static function allowedExtension(string $name): bool
    {
        if (self::refusedExtension($name)) {
            return false;
        }
        $inner = (string) preg_replace('/\.zst$/i', '', $name);

        return DatabaseBackupFileValidator::hasAllowedExtension($inner)
            || preg_match('/^[^.\/][^\/]*\.rdb(\.gz)?$/i', $inner) === 1;
    }

    public static function refusedExtension(string $name): bool
    {
        $lower = strtolower($name);

        return collect(self::REFUSED_EXTENSIONS)->contains(fn (string $extension): bool => str_ends_with($lower, '.'.$extension));
    }

    public static function isActive(NodeWorkload $workload): bool
    {
        return in_array(self::state($workload)['state'] ?? null, ['queued', 'running'], true);
    }

    /**
     * Finds the compression and the format of a file from its first bytes. It never runs the file
     * and decompresses at most SCAN_BYTES (only gzip: the Coolify image has no zstd).
     *
     * @return array{compression: string, format: string}
     */
    public static function inspect(NodeWorkload $workload, string $path): array
    {
        $handle = @fopen($path, 'rb');
        if ($handle === false) {
            throw new RuntimeException('The file cannot be read.');
        }
        $raw = (string) fread($handle, 512);
        fclose($handle);
        $compression = match (true) {
            str_starts_with($raw, "\x1f\x8b") => 'gzip',
            str_starts_with($raw, "\x28\xb5\x2f\xfd") => 'zstd',
            default => 'none',
        };
        if (str_starts_with($raw, "PK\x03\x04") || str_starts_with($raw, "PK\x05\x06") || str_starts_with($raw, 'BZh') || str_starts_with($raw, "\xfd7zXZ\x00")) {
            throw new RuntimeException(self::REFUSED_FORMAT_MESSAGE);
        }
        $sample = match ($compression) {
            'none' => (string) file_get_contents($path, false, null, 0, 65536),
            'gzip' => self::gzipSample($path, 65536),
            'zstd' => null,
        };
        if ($sample !== null && substr($sample, 257, 5) === 'ustar') {
            throw new RuntimeException(self::REFUSED_FORMAT_MESSAGE);
        }
        $isText = $sample !== null && $sample !== '' && ! str_contains($sample, "\0");
        $type = $workload->database_type;
        $format = match ($type) {
            NodeDatabaseType::POSTGRESQL => match (true) {
                $sample === null => throw new RuntimeException('Coolify cannot check a PostgreSQL file that zstd compresses. Upload it uncompressed or compressed with gzip.'),
                str_starts_with($sample, 'PGDMP') => 'dump',
                $isText => 'sql',
                default => throw new RuntimeException('A PostgreSQL import needs an SQL file or an archive of pg_dump --format=custom.'),
            },
            NodeDatabaseType::MYSQL, NodeDatabaseType::MARIADB => $sample === null || $isText
                ? 'sql'
                : throw new RuntimeException('A '.$type->label().' import needs an SQL file.'),
            NodeDatabaseType::MONGODB => $sample === null || str_starts_with($sample, "\x6d\xe2\x99\x81")
                ? 'dump'
                : throw new RuntimeException('A MongoDB import needs an archive of mongodump --archive. BSON files cannot be imported into a cluster database.'),
            NodeDatabaseType::REDIS, NodeDatabaseType::KEYDB, NodeDatabaseType::DRAGONFLY => $sample === null || str_starts_with($sample, 'REDIS')
                ? 'dump'
                : throw new RuntimeException('A '.$type->label().' import needs an RDB file.'),
            default => throw new RuntimeException('Imports are not available for this database type.'),
        };
        if ($type === NodeDatabaseType::POSTGRESQL && $format === 'sql' && DatabaseBackupFileValidator::fileContainsPostgresqlProgramExecution($path)) {
            throw new RuntimeException('The file contains commands that run programs or change the server configuration. Coolify does not import it.');
        }

        return ['compression' => $compression, 'format' => $format];
    }

    private static function gzipSample(string $path, int $bytes): string
    {
        $gz = @gzopen($path, 'rb');
        if ($gz === false) {
            throw new RuntimeException('The gzip file is damaged.');
        }
        $data = (string) gzread($gz, $bytes);
        gzclose($gz);

        return $data;
    }

    /**
     * Checks the source and queues the import.
     *
     * @param  array{type: string, upload_id?: string, s3_storage_id?: int, path?: string, dump_all?: bool}  $source
     */
    public static function queue(NodeWorkload $workload, array $source, User $requestedBy): string
    {
        if (! self::supports($workload)) {
            throw new RuntimeException('Imports are not available for this database type.');
        }
        self::node($workload);
        RestoreNodeDatabase::ensureNotMoving($workload);
        if (self::isActive($workload)) {
            throw new RuntimeException('An import of this database is already running.');
        }
        if (RestoreNodeDatabase::isActive($workload)) {
            throw new RuntimeException('A restore of this database is running. Import after it finishes.');
        }
        if ($source['type'] === 'server') {
            self::inspectHostFile($workload, (string) ($source['path'] ?? ''), $requestedBy);
        }
        $label = match ($source['type']) {
            'upload' => self::stagedUpload($workload, (string) ($source['upload_id'] ?? ''))['filename']
                ?? throw new RuntimeException('The uploaded file does not exist anymore. Upload it again.'),
            's3' => (string) self::s3Key($workload, $source, $requestedBy)[1],
            'server' => (string) $source['path'],
            default => throw new RuntimeException('The import source is invalid.'),
        };
        $importId = (string) Str::uuid();
        Cache::put(self::cacheKey($workload), [
            'import_id' => $importId,
            'state' => 'queued',
            'source' => $source['type'],
            'file' => $label,
            'requested_by' => $requestedBy->id,
            'bytes_done' => 0,
            'bytes_total' => 0,
            'error' => '',
            'updated_at' => now()->toIso8601String(),
        ], now()->addHours(self::STATE_HOURS));
        ImportNodeDatabaseJob::dispatch($workload->id, $source);

        return $importId;
    }

    /**
     * The S3 storage and the key of an S3 source. The storage must be an S3 storage of the team
     * of the database. Without write access on the whole team, only the backups of this database
     * can be imported, like v4.
     *
     * @param  array<string, mixed>  $source
     * @return array{0: S3Storage, 1: string}
     */
    public static function s3Key(NodeWorkload $workload, array $source, ?User $user = null): array
    {
        $s3 = S3Storage::query()->where('team_id', $workload->team_id)->whereKey((int) ($source['s3_storage_id'] ?? 0))->first();
        if ($s3 === null || ! $s3->isS3()) {
            throw new RuntimeException('Select an S3 storage of the team of the database.');
        }
        $key = ltrim(trim((string) ($source['path'] ?? '')), '/');
        if ($key === '' || strlen($key) > 1024 || ! preg_match('#^[A-Za-z0-9._\-/]+$#', $key) || str_contains($key, '..')) {
            throw new RuntimeException('Invalid file path. Path must contain only safe characters (alphanumerics, dots, dashes, underscores, slashes).');
        }
        $ownBackup = str_starts_with($key, 'database-backups/'.$workload->team_id.'/'.$workload->uuid.'/');
        if (! $ownBackup && ($user === null || ! $user->can('useTeamCredentials', $workload))) {
            throw new RuntimeException(StartDatabaseImport::OWN_BACKUPS_ONLY_MESSAGE);
        }

        return [$s3, $key];
    }

    /** @param  array<string, mixed>  $source */
    public function handle(NodeWorkload $workload, array $source, Carbon $deadline): void
    {
        RestoreNodeDatabase::ensureNotMoving($workload);
        $node = self::node($workload);
        $lock = Cache::lock(StartDatabaseImport::lockKey($workload->uuid), self::TIMEOUT_SECONDS + 300);
        if (! $lock->get()) {
            throw new RuntimeException('The staged uploads of this database are being cleaned up. Try again in a minute.');
        }
        $transferId = null;
        $stagedDirectory = null;
        $hostPath = null;
        try {
            if ($source['type'] === 'upload') {
                $stagedDirectory = self::stagedDirectory($workload, (string) $source['upload_id']);
                $upload = self::stagedUpload($workload, (string) $source['upload_id'])
                    ?? throw new RuntimeException('The uploaded file does not exist anymore. Upload it again.');
                $path = Storage::path($stagedDirectory.'/restore');
                $file = ['compression' => $upload['compression'], 'format' => $upload['format']];
                $size = (int) filesize($path);
                $sha256 = (string) hash_file('sha256', $path);
                $transferId = 'import-'.Str::lower(Str::random(32));
                self::registerTransfer($transferId, $node, $path, $size, $sha256);
                $url = fn (): string => '';
            } elseif ($source['type'] === 'server') {
                // Sentinel reads the file on the server; it checks the size again, and there is no checksum.
                $requestedBy = User::query()->find(self::state($workload)['requested_by'] ?? null);
                $hostPath = (string) $source['path'];
                [$file, $size] = self::inspectHostFile($workload, $hostPath, $requestedBy);
                $sha256 = '';
                $url = fn (): string => '';
            } else {
                $requestedBy = User::query()->find(self::state($workload)['requested_by'] ?? null);
                [$s3, $key] = self::s3Key($workload, $source, $requestedBy);
                [$file, $size, $sha256] = self::inspectS3Object($workload, $s3, $key);
                $url = fn (): string => BackupNodeVolume::downloadUrl($s3, $key);
            }
            RestoreNodeDatabase::ensureRestorableStartCommand($workload, $node, $deadline);
            $request = [
                'server_id' => $node->uuid,
                'restore_id' => 'import-'.Str::lower(Str::random(24)),
                'container_name' => $workload->containerNameOn($node),
                'engine' => $workload->database_type->dumpEngine(),
                'database' => self::requestDatabase($workload, $file['format'], (bool) ($source['dump_all'] ?? false)),
                'sha256' => $sha256,
                'archive_bytes' => $size,
                'transfer_id' => $transferId ?? '',
                'compression' => $file['compression'],
                'format' => $file['format'],
                ...($hostPath !== null ? ['host_path' => $hostPath] : []),
            ];
            self::record($workload, ['state' => 'running', 'bytes_total' => $size]);
            $this->poll($workload, $request, $url, $deadline);
        } finally {
            if ($transferId !== null) {
                self::deleteTransfer($transferId);
            }
            if ($stagedDirectory !== null) {
                Storage::deleteDirectory($stagedDirectory);
            }
            $lock->release();
        }
    }

    /**
     * @param  array<string, mixed>  $request
     * @param  callable(): string  $url
     */
    private function poll(NodeWorkload $workload, array $request, callable $url, Carbon $deadline): void
    {
        $connectionErrors = 0;
        while (true) {
            if (now()->gte($deadline)) {
                throw new RuntimeException('The import did not finish within one hour.');
            }
            try {
                $state = self::send([...$request, 'url' => $url()]);
                $connectionErrors = 0;
            } catch (ConnectionException $exception) {
                if (++$connectionErrors >= 5) {
                    throw new RuntimeException('Coolify cannot reach Flux.');
                }
                Sleep::for(self::POLL_SECONDS)->seconds();

                continue;
            }
            self::record($workload, ['state' => 'running', 'bytes_done' => $state['bytes_done'], 'bytes_total' => $state['bytes_total']]);
            if ($state['state'] === 'succeeded') {
                return;
            }
            if ($state['state'] === 'failed') {
                throw new RuntimeException('The file could not be imported: '.($state['error'] !== '' ? $state['error'] : 'Sentinel reported no reason.'));
            }
            Sleep::for(self::POLL_SECONDS)->seconds();
        }
    }

    /**
     * Reads an S3 object one time: its size, its SHA-256, and the checks of `inspect()` on its
     * first SCAN_BYTES. Coolify keeps only that part, in a temporary file.
     *
     * @return array{0: array{compression: string, format: string}, 1: int, 2: string}
     */
    private static function inspectS3Object(NodeWorkload $workload, S3Storage $s3, string $key): array
    {
        $directory = self::uploadDirectory($workload).'/s3-'.Str::lower(Str::random(12));
        Storage::makeDirectory($directory);
        $prefixPath = Storage::path($directory.'/prefix');
        try {
            try {
                $body = BackupNodeVolume::client($s3)->getObject(['Bucket' => $s3->bucket, 'Key' => $key])['Body'];
            } catch (Throwable) {
                throw new RuntimeException('The file does not exist in the S3 storage, or Coolify cannot read it.');
            }
            $prefix = fopen($prefixPath, 'wb');
            $hash = hash_init('sha256');
            $size = 0;
            while (! $body->eof()) {
                $chunk = $body->read(1024 * 1024);
                if ($chunk === '') {
                    continue;
                }
                hash_update($hash, $chunk);
                if ($size < self::SCAN_BYTES) {
                    fwrite($prefix, substr($chunk, 0, self::SCAN_BYTES - $size));
                }
                $size += strlen($chunk);
            }
            fclose($prefix);
            if ($size === 0) {
                throw new RuntimeException('The file in the S3 storage is empty.');
            }

            return [self::inspect($workload, $prefixPath), $size, hash_final($hash)];
        } finally {
            Storage::deleteDirectory($directory);
        }
    }

    /**
     * The `database` field of the request: one database for a Postgres archive and when the file
     * holds one database, empty for every database.
     */
    public static function requestDatabase(NodeWorkload $workload, string $format, bool $dumpAll): string
    {
        $key = $workload->database_type->backupDatabaseKey();
        if ($key === null) {
            return '';
        }
        $postgresArchive = $workload->database_type === NodeDatabaseType::POSTGRESQL && $format === 'dump';
        if ($dumpAll && ! $postgresArchive) {
            return '';
        }
        $database = (string) $workload->environment_variables()->where('key', $key)->value('value');
        if (! preg_match('/^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$/', $database)) {
            throw new RuntimeException("The database name in {$key} is empty or has characters that an import does not allow.");
        }

        return $database;
    }

    public static function registerTransfer(string $transferId, Node $node, string $path, int $size, string $sha256): void
    {
        $response = self::flux()->post('/v1/transfers', [
            'transfer_id' => $transferId,
            'server_id' => $node->uuid,
            'path' => $path,
            'size_bytes' => $size,
            'sha256' => $sha256,
            'expires_in_seconds' => self::TRANSFER_SECONDS,
        ]);
        if ($response->failed()) {
            throw new RuntimeException('Flux could not prepare the file for the Node (HTTP '.$response->status().'). Upgrade Coolify, and check that Flux runs.');
        }
    }

    public static function deleteTransfer(string $transferId): void
    {
        try {
            self::flux()->delete('/v1/transfers/'.$transferId);
        } catch (Throwable) {
            // The transfer expires after one hour.
        }
    }

    private static function flux(): PendingRequest
    {
        $url = config('constants.flux.internal_url');
        $token = config('constants.flux.internal_token');
        if (! is_string($url) || $url === '' || ! is_string($token) || $token === '') {
            throw new RuntimeException('Flux internal API configuration is incomplete.');
        }

        return Http::withToken($token)->acceptJson()->connectTimeout(10)->timeout(30)->baseUrl(rtrim($url, '/'));
    }

    /** @return array<string, mixed> */
    public static function state(NodeWorkload $workload): array
    {
        return Cache::get(self::cacheKey($workload), []);
    }

    /** @param  array<string, mixed>  $values */
    public static function record(NodeWorkload $workload, array $values): void
    {
        Cache::put(self::cacheKey($workload), [...self::state($workload), ...$values, 'updated_at' => now()->toIso8601String()], now()->addHours(self::STATE_HOURS));
    }

    private static function cacheKey(NodeWorkload $workload): string
    {
        return 'node-database-import:'.$workload->id;
    }

    /**
     * @param  array<string, mixed>  $request
     * @return array{state: string, bytes_total: int, bytes_done: int, error: string}
     */
    private static function send(array $request): array
    {
        $commandId = (string) Str::uuid();
        try {
            $data = SendFluxCommand::run('database.import', [...$request, 'command_id' => $commandId]);
        } catch (RuntimeException $exception) {
            throw new RuntimeException(BackupNodeVolume::redactUrls($exception->getMessage()), $exception->getCode());
        }
        $validator = Validator::make($data, [
            'command_id' => ['required', 'string', 'in:'.$commandId],
            'state' => ['required', 'in:running,succeeded,failed'],
            'bytes_total' => ['required', 'integer', 'min:0'],
            'bytes_done' => ['required', 'integer', 'min:0'],
            'error' => ['nullable', 'string', 'max:4000'],
        ]);
        if ($validator->fails()) {
            throw new RuntimeException('Flux returned an invalid database import state.');
        }
        $validated = $validator->validated();

        return [
            'state' => $validated['state'],
            'bytes_total' => (int) $validated['bytes_total'],
            'bytes_done' => (int) $validated['bytes_done'],
            'error' => BackupNodeVolume::redactUrls((string) ($validated['error'] ?? '')),
        ];
    }
}
