<?php

namespace App\Http\Controllers\Web\Database;

use App\Actions\CoolifyTask\AuthorizeActivityRead;
use App\Actions\CoolifyTask\RunRemoteProcess;
use App\Actions\Database\Import\BuildDatabaseImportCommandPreview;
use App\Actions\Database\Import\CheckDatabaseImportS3File;
use App\Actions\Database\Import\CheckDatabaseImportServerFile;
use App\Actions\Database\Import\DatabaseImportUpload;
use App\Actions\Database\Import\ListDatabaseImportS3Storages;
use App\Actions\Database\Import\ResolveDatabaseImportTarget;
use App\Actions\Database\Import\RunDatabaseImport;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandaloneSqlite;
use App\Services\UploadStorageService;
use App\Support\DatabaseImport\DatabaseImportException;
use App\Support\DatabaseImport\DatabaseImportS3Upload;
use App\Support\DatabaseImport\DatabaseImportSource;
use App\Support\DatabaseImport\DatabaseImportTarget;
use DanHarrin\LivewireRateLimiting\Exceptions\TooManyRequestsException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;
use Spatie\Activitylog\Models\Activity;

/**
 * The Svelte backup import (components/database-import/DatabaseImport.svelte) of a standalone database or a service
 * database: Livewire Project\Database\Import (the gate: unsupported type, database not running) and ImportForm (the
 * form). Both use the actions in app/Actions/Database/Import.
 *
 * The form state that ImportForm keeps on the server (the checked file, the checked storage file) lives in the client
 * here: each endpoint validates its input again, and StartDatabaseImport validates the source again before a restore.
 * The upload goes to the route `upload.backup` (UploadController) in chunks, like the Livewire form. When the instance
 * has an upload storage (`uploadsToS3`), the browser PUTs the parts to presigned URLs instead (s3-upload/start,
 * complete, abort), and the run uses the source `s3-upload` with the id of that upload. The client keeps the id; each
 * endpoint finds the upload only in the team of the database and for this database (DatabaseImportS3Upload::findFor).
 *
 * The routes are not under the project route: SwitchToResourceTeam must not switch the session team, and like a
 * mounted Livewire component they keep working on the database after a team switch in another tab (the database in
 * a team of the user). Each endpoint authorizes the ability of the Livewire method it replaces on that database:
 * `view` to read the form, `update` to check a file or select an upload, password confirmation and `update` to
 * start an import.
 */
class DatabaseImportController extends Controller
{
    public static function routes(): void
    {
        Route::prefix('resources/database-import/{kind}/{uuid}')
            ->whereIn('kind', ['database', 'service-database'])
            ->name('database.import.')
            ->controller(self::class)
            ->group(function () {
                Route::get('/', 'state')->name('state');
                Route::get('/command', 'command')->name('command');
                Route::get('/activity/{activity}', 'activity')->whereNumber('activity')->name('activity');
                Route::post('/check-file', 'checkFile')->name('check-file');
                Route::post('/select-upload', 'selectUpload')->name('select-upload');
                Route::post('/check-s3', 'checkS3')->name('check-s3');
                Route::post('/s3-upload/start', 'startS3Upload')->name('s3-upload.start');
                Route::post('/s3-upload/complete', 'completeS3Upload')->name('s3-upload.complete');
                Route::post('/s3-upload/abort', 'abortS3Upload')->name('s3-upload.abort');
                Route::post('/run', 'run')->name('run');
            });
    }

    /**
     * Import::refreshStatus() and ImportForm::mount(): the gate, and the form of a running supported database.
     */
    public function state(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->database($request, $kind, $uuid, 'view');
        $unsupported = ResolveDatabaseImportTarget::unsupported($resource);
        $running = str($resource->status)->startsWith('running');
        if ($unsupported || ! $running) {
            return response()->json(['unsupported' => $unsupported, 'running' => $running, 'form' => null]);
        }

        $target = ResolveDatabaseImportTarget::run($resource);
        $sqliteFiles = $resource instanceof StandaloneSqlite ? $resource->databaseFiles() : [];
        $sqliteDatabase = $sqliteFiles[0] ?? null;
        $parameters = ['kind' => $kind, 'uuid' => $resource->uuid];

        return response()->json([
            'unsupported' => false,
            'running' => true,
            'form' => [
                'dbType' => $target->dbType,
                'canUpdate' => $request->user()->can('update', $resource),
                'sqliteFiles' => $sqliteFiles,
                'sqliteDatabase' => $sqliteDatabase,
                'storages' => ListDatabaseImportS3Storages::run($resource),
                'uploadsToS3' => UploadStorageService::configuredStorage() !== null,
                'command' => BuildDatabaseImportCommandPreview::run($resource, new DatabaseImportSource('upload', sqliteDatabase: $sqliteDatabase)),
                'urls' => [
                    'upload' => route('upload.backup', ['databaseUuid' => $resource->uuid], absolute: false),
                    'command' => route('database.import.command', $parameters, absolute: false),
                    'checkFile' => route('database.import.check-file', $parameters, absolute: false),
                    'selectUpload' => route('database.import.select-upload', $parameters, absolute: false),
                    'checkS3' => route('database.import.check-s3', $parameters, absolute: false),
                    's3UploadStart' => route('database.import.s3-upload.start', $parameters, absolute: false),
                    's3UploadComplete' => route('database.import.s3-upload.complete', $parameters, absolute: false),
                    's3UploadAbort' => route('database.import.s3-upload.abort', $parameters, absolute: false),
                    'run' => route('database.import.run', $parameters, absolute: false),
                    'activity' => route('database.import.activity', [...$parameters, 'activity' => 0], absolute: false),
                ],
            ],
        ]);
    }

    /**
     * ImportForm::refreshRestoreCommandText() after an option changes. A SQLite file that is not one of the database
     * files becomes the first file (updatedSqliteDatabase()).
     */
    public function command(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->database($request, $kind, $uuid, 'view');
        $options = $this->options($request, $resource, 'upload');

        return response()->json([
            'command' => BuildDatabaseImportCommandPreview::run($resource, $options),
            'sqliteDatabase' => $options->sqliteDatabase,
        ]);
    }

    /**
     * ImportForm::checkFile(): a server path. Answers the SQLite file named in the path.
     */
    public function checkFile(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->database($request, $kind, $uuid, 'update');
        $request->validate(['path' => ['nullable', 'string', 'max:4096']]);
        $path = (string) $request->input('path');
        if (blank($path)) {
            return response()->json(['ok' => false]);
        }

        try {
            CheckDatabaseImportServerFile::run($resource, $path, $this->server($resource, ResolveDatabaseImportTarget::run($resource)));
        } catch (DatabaseImportException $e) {
            return SectionResponse::error(e($e->getMessage()));
        } catch (\Throwable $e) {
            return $this->failed($e);
        }

        return SectionResponse::toasts([['success', 'Success', 'The file exists.']], [
            'ok' => true,
            'sqliteDatabase' => $this->sqliteDatabaseFor($resource, $path),
        ]);
    }

    /**
     * ImportForm::selectUploadedFile(): called after an upload is complete.
     */
    public function selectUpload(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->database($request, $kind, $uuid, 'update');
        $request->validate(['name' => ['nullable', 'string', 'max:1024']]);

        try {
            DatabaseImportUpload::run($resource);
        } catch (DatabaseImportException $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return response()->json([
            'ok' => true,
            'toasts' => [],
            'sqliteDatabase' => $this->sqliteDatabaseFor($resource, $request->input('name')),
        ]);
    }

    /**
     * ImportForm::startS3Upload(): creates the upload in the upload storage of the instance and answers the presigned
     * URLs of its parts. A previous upload of this form (previousUploadId) is discarded first.
     */
    public function startS3Upload(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->s3UploadDatabase($request, $kind, $uuid);
        $request->validate([
            'filename' => ['required', 'string', 'max:1024'],
            'size' => ['required', 'integer', 'min:0'],
            'previousUploadId' => ['nullable', 'string'],
        ]);
        DatabaseImportS3Upload::findFor($resource, $request->input('previousUploadId'))?->discard();

        try {
            $started = DatabaseImportS3Upload::start($resource, (int) $resource->team()?->id, (string) $request->input('filename'), $request->integer('size'));
        } catch (DatabaseImportException $e) {
            return SectionResponse::error(e($e->getMessage()));
        } catch (\Throwable $e) {
            return $this->failed($e);
        }

        return response()->json([
            'ok' => true,
            'uploadId' => $started['upload']->marker['upload_id'],
            'partSize' => $started['partSize'],
            'parts' => $started['parts'],
        ]);
    }

    /**
     * ImportForm::completeS3Upload(): completes the upload after the browser sent all parts, and selects it.
     */
    public function completeS3Upload(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->s3UploadDatabase($request, $kind, $uuid);
        $request->validate(['uploadId' => ['nullable', 'string']]);
        $upload = DatabaseImportS3Upload::findFor($resource, $request->input('uploadId'));
        if (! $upload) {
            return SectionResponse::error('The upload was not found. Please upload the file again.');
        }

        try {
            $upload->complete();
        } catch (\Throwable $e) {
            $upload->discard();

            return $e instanceof DatabaseImportException ? SectionResponse::error(e($e->getMessage())) : $this->failed($e);
        }
        DatabaseImportUpload::discard($resource);

        return response()->json([
            'ok' => true,
            'toasts' => [],
            'name' => $upload->marker['name'],
            'sizeText' => formatBytes($upload->marker['size']),
            'sqliteDatabase' => $this->sqliteDatabaseFor($resource, $upload->marker['name']),
        ]);
    }

    /**
     * ImportForm::abortS3Upload(): the upload failed, the user cancelled it, or the user selected another source.
     */
    public function abortS3Upload(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->s3UploadDatabase($request, $kind, $uuid);
        $request->validate(['uploadId' => ['nullable', 'string']]);
        DatabaseImportS3Upload::findFor($resource, $request->input('uploadId'))?->discard();

        return response()->json(['ok' => true, 'toasts' => []]);
    }

    /**
     * ImportForm::checkS3File(): a file in a storage of the team of the database.
     */
    public function checkS3(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->database($request, $kind, $uuid, 'update');
        $request->validate([
            'storageId' => ['nullable', 'integer'],
            'path' => ['nullable', 'string', 'max:4096'],
        ]);
        $path = $this->s3Path($request->input('path'));

        try {
            $size = CheckDatabaseImportS3File::run($resource, $request->integer('storageId') ?: null, $path);
        } catch (DatabaseImportException $e) {
            return SectionResponse::error(e($e->getMessage()));
        } catch (\Throwable $e) {
            return $this->failed($e);
        }

        return SectionResponse::toasts([['success', 'Success', e('File found in the storage. Size: '.formatBytes($size))]], [
            'ok' => true,
            'path' => $path,
            'size' => $size,
            'sizeText' => formatBytes($size),
            'sqliteDatabase' => $this->sqliteDatabaseFor($resource, ltrim($path, '/')),
        ]);
    }

    /**
     * ImportForm::runImport() (source `upload` or `server`) and restoreFromS3() (source `s3`), after the password
     * confirmation. Answers the activity of the import.
     */
    public function run(Request $request, string $kind, string $uuid): JsonResponse
    {
        $resource = $this->database($request, $kind, $uuid, 'update');
        $request->validate([
            'source' => ['required', 'string', 'in:upload,s3-upload,server,s3'],
            'path' => ['nullable', 'string', 'max:4096'],
            'storageId' => ['nullable', 'integer'],
            'uploadId' => ['nullable', 'string'],
        ]);
        ensurePasswordConfirmation($request->input('password'));

        $target = ResolveDatabaseImportTarget::run($resource);
        $type = (string) $request->input('source');
        try {
            RunDatabaseImport::assertContainer($target->container);
            if ($type === 'server' && blank($request->input('path'))) {
                throw new DatabaseImportException('Please select a file to import.');
            }
            if ($type === 's3' && (! $request->integer('storageId') || blank($request->input('path')))) {
                throw new DatabaseImportException('Please select a storage and provide a path first.');
            }
            if ($type === 's3-upload' && blank($request->input('uploadId'))) {
                throw new DatabaseImportException('Please select a file to import.');
            }
            RunDatabaseImport::assertServer($this->server($resource, $target));
        } catch (DatabaseImportException $e) {
            // ImportForm::runImport() returns before its `finally`: the selected file stays.
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['keepFile' => true]);
        } catch (\Throwable $e) {
            return $this->failed($e);
        }

        try {
            $source = $this->options($request, $resource, $type, match ($type) {
                'server' => (string) $request->input('path'),
                's3' => $this->s3Path($request->input('path')),
                default => null,
            }, $type === 's3' ? (string) $request->integer('storageId') : null, $type === 's3-upload' ? (string) $request->input('uploadId') : null);
            $activity = RunDatabaseImport::run($resource, $source);
        } catch (DatabaseImportException $e) {
            return SectionResponse::error(e($e->getMessage()));
        } catch (\Throwable $e) {
            return $this->failed($e);
        }

        return SectionResponse::toasts(
            $type === 's3' ? [['info', 'Info', 'Restoring database from the storage. Progress will be shown in the activity monitor...']] : [],
            ['ok' => true, 'activityId' => $activity->id],
        );
    }

    /**
     * Livewire ActivityMonitor::polling() for the import of this database.
     */
    public function activity(Request $request, string $kind, string $uuid, int $activity): JsonResponse
    {
        $resource = $this->database($request, $kind, $uuid, 'view');
        $record = Activity::query()
            ->where('id', $activity)
            ->where('subject_type', $resource->getMorphClass())
            ->where('subject_id', $resource->id)
            ->first();
        abort_unless($record && AuthorizeActivityRead::run($request->user(), $record), 404);

        return response()->json([
            'output' => RunRemoteProcess::decodeOutput($record),
            'exitCode' => data_get($record, 'properties.exitCode'),
            'error' => RunRemoteProcess::failureWithoutExitCode($record),
        ]);
    }

    /**
     * The restore options of the request. The SQLite file must be one of the database files, else it is the first.
     */
    private function options(Request $request, Model $resource, string $type, ?string $path = null, ?string $storageId = null, ?string $uploadId = null): DatabaseImportSource
    {
        $request->validate([
            'dumpAll' => ['nullable', 'boolean'],
            'replaceExisting' => ['nullable', 'boolean'],
            'keepOwners' => ['nullable', 'boolean'],
            'postgresDatabase' => ['nullable', 'string', 'regex:'.\App\Support\ValidationPatterns::POSTGRES_RESTORE_DATABASE_PATTERN],
            'createDatabase' => ['nullable', 'boolean'],
            'restoreMysqlUsers' => ['nullable', 'boolean'],
            'sqliteDatabase' => ['nullable', 'string', 'max:1024'],
        ]);
        $sqliteDatabase = null;
        if ($resource instanceof StandaloneSqlite) {
            $files = $resource->databaseFiles();
            $requested = $request->input('sqliteDatabase');
            $sqliteDatabase = in_array($requested, $files, true) ? $requested : ($files[0] ?? null);
        }

        return new DatabaseImportSource(
            $type,
            uploadId: $uploadId,
            path: $path,
            s3StorageUuid: $storageId,
            dumpAll: $request->boolean('dumpAll'),
            replaceExisting: $request->boolean('replaceExisting'),
            keepOwners: $request->boolean('keepOwners'),
            sqliteDatabase: $sqliteDatabase,
            postgresDatabase: $request->filled('postgresDatabase') ? $request->input('postgresDatabase') : null,
            createDatabase: $request->boolean('createDatabase'),
            restoreMysqlUsers: $request->boolean('restoreMysqlUsers'),
        );
    }

    /**
     * ImportForm::updatedS3Path(): a non-empty path starts with a slash.
     */
    private function s3Path(mixed $path): string
    {
        $path = (string) $path;

        return $path === '' ? '' : str($path)->trim()->start('/')->value();
    }

    /**
     * ImportForm::selectSqliteDatabaseFor(): the SQLite file named in the backup, else the first file.
     */
    private function sqliteDatabaseFor(Model $resource, mixed $backupName): ?string
    {
        return $resource instanceof StandaloneSqlite ? $resource->defaultRestoreFile(is_string($backupName) ? $backupName : null) : null;
    }

    /**
     * ImportForm::server(): the server of the database in the team of the database.
     */
    private function server(Model $resource, DatabaseImportTarget $target): ?Server
    {
        return Server::query()->where('team_id', $resource->team()?->id)->find($target->serverId);
    }

    /**
     * handleError() of the Livewire component: the error message as a toast.
     */
    private function failed(\Throwable $e): JsonResponse
    {
        if ($e instanceof ModelNotFoundException) {
            abort(404);
        }

        return SectionResponse::error(e($e instanceof TooManyRequestsException
            ? "Too many requests. Please try again in {$e->secondsUntilAvailable} seconds."
            : $e->getMessage()));
    }

    /**
     * ImportForm::authorizeS3Upload(): the database, after `uploadBackup` and `update` on it.
     */
    private function s3UploadDatabase(Request $request, string $kind, string $uuid): Model
    {
        $resource = $this->database($request, $kind, $uuid, 'update');
        $this->authorize('uploadBackup', $resource);

        return $resource;
    }

    /**
     * The database (standalone or service database) in a team of the user, after $ability on it.
     */
    private function database(Request $request, string $kind, string $uuid, string $ability): Model
    {
        $user = $request->user();
        if ($kind === 'service-database') {
            $teamIds = $user->teams->pluck('id');
            $resource = ServiceDatabase::query()
                ->where('uuid', $uuid)
                ->whereHas('service.environment.project', fn ($project) => $project->whereIn('team_id', $teamIds))
                ->first();
        } else {
            try {
                $resource = ConfigurationResource::fromUuid('database', $uuid, $user)->resource;
            } catch (ModelNotFoundException) {
                $resource = null;
            }
        }
        abort_unless($resource !== null, 404);
        $this->authorize($ability, $resource);

        return $resource;
    }
}
