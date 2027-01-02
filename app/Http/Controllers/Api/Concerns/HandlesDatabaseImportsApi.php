<?php

namespace App\Http\Controllers\Api\Concerns;

use App\Actions\CoolifyTask\RunRemoteProcess;
use App\Actions\Database\StartDatabaseImport;
use App\Support\DatabaseBackupFileValidator;
use App\Support\DatabaseImport\ChunkUploadHandler;
use App\Support\DatabaseImport\DatabaseImportException;
use App\Support\DatabaseImport\DatabaseImportSource;
use App\Support\DatabaseImport\UploadStorage;
use App\Support\ValidationPatterns;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Pion\Laravel\ChunkUpload\Receiver\FileReceiver;
use Spatie\Activitylog\Models\Activity;
use Symfony\Component\HttpKernel\Exception\HttpException;

trait HandlesDatabaseImportsApi
{
    use RequiresDeployAbility;

    /** Finished API uploads that a database keeps staged. Staging one more deletes the oldest. */
    private const MAX_STAGED_UPLOADS_PER_DATABASE = 3;

    protected function uploadDatabaseImport(Request $request, Model $resource, int $teamId): JsonResponse
    {
        $this->authorize('uploadBackup', $resource);
        $validator = Validator::make($request->all(), ['upload_id' => ['required', 'uuid'], 'file' => ['required', 'file']]);
        if ($validator->fails()) {
            return response()->json(['message' => 'Validation failed.', 'errors' => $validator->errors()], 422);
        }
        $originalName = $request->file('file')?->getClientOriginalName();
        if (! $originalName || ! DatabaseBackupFileValidator::hasAllowedExtension($originalName)) {
            return response()->json(['message' => 'Validation failed.', 'errors' => ['file' => ['Unsupported backup file extension.']]], 422);
        }
        if ((int) $request->input('dztotalfilesize', 0) > StartDatabaseImport::MAX_BYTES) {
            return response()->json(['message' => 'Validation failed.', 'errors' => ['file' => ['The backup exceeds the 10 GiB limit.']]], 422);
        }
        if (! ChunkUploadHandler::declaresTotalSize($request)) {
            return response()->json(['message' => 'Validation failed.', 'errors' => ['dztotalfilesize' => ['The total file size is required for an upload in more than one chunk.']]], 422);
        }
        $request->merge(['dzuuid' => $request->string('upload_id')->value()]);
        $uploadKey = "{$teamId}:api:{$request->string('upload_id')->value()}";
        try {
            UploadStorage::accept($teamId, $uploadKey, (int) $request->input('dztotalfilesize', 0), ChunkUploadHandler::chunkIndex($request), $request->file('file'));
        } catch (HttpException $exception) {
            return response()->json(['message' => $exception->getMessage()], $exception->getStatusCode());
        }

        $receiver = new FileReceiver('file', $request, ChunkUploadHandler::for($request));
        $save = $receiver->receive();
        if (! $save->isFinished()) {
            return response()->json(['upload_id' => $request->string('upload_id')->value(), 'done' => $save->handler()->getPercentageDone(), 'status' => true]);
        }

        try {
            return $this->stageDatabaseImport($save->getFile(), $resource, $teamId, $request->string('upload_id')->value(), $originalName);
        } finally {
            UploadStorage::release($uploadKey);
        }
    }

    private function stageDatabaseImport(mixed $file, Model $resource, int $teamId, string $uploadId, string $originalName): JsonResponse
    {
        if (! $file instanceof UploadedFile || ! DatabaseBackupFileValidator::isUploadAllowed($file, StartDatabaseImport::MAX_BYTES)) {
            @unlink($file->getPathname());

            return response()->json(['message' => 'Validation failed.', 'errors' => ['file' => ['Uploaded file failed validation.']]], 422);
        }
        $mimeType = $file->getMimeType();
        $size = $file->getSize();
        $directory = "upload/imports/{$teamId}/{$resource->uuid}/{$uploadId}";
        try {
            Cache::lock("database-import-staging:{$resource->uuid}", 60)->block(10, function () use ($file, $directory, $resource): void {
                Storage::makeDirectory($directory);
                $file->move(Storage::path($directory), 'restore');
                $this->deleteOldStagedDatabaseImports($resource, $directory);
            });
        } catch (LockTimeoutException) {
            @unlink($file->getPathname());

            return response()->json(['message' => 'Too many uploads at the same time. Try again later.'], 429);
        }

        return response()->json(['upload_id' => $uploadId, 'filename' => $originalName, 'mime_type' => $mimeType, 'size' => $size], 201);
    }

    /**
     * Keeps the new upload and the newest other staged uploads of the same database. The caller may
     * upload to this database only, so uploads of other databases stay; the team disk limit of
     * UploadStorage bounds them. The new upload is never deleted, because filemtime() has a resolution
     * of one second. The caller holds the staging lock of the database, so another request cannot move
     * its new upload in while this selects. An upload is deleted only while this holds the import lock
     * of the database.
     */
    private function deleteOldStagedDatabaseImports(Model $resource, string $newUpload): void
    {
        $lock = Cache::lock(StartDatabaseImport::lockKey($resource->uuid), 60);
        if (! $lock->get()) {
            return;
        }
        try {
            collect(Storage::directories(dirname($newUpload)))
                ->reject(fn (string $upload): bool => $upload === $newUpload)
                ->sortByDesc(fn (string $upload): int => (int) filemtime(Storage::path($upload)))
                ->skip(self::MAX_STAGED_UPLOADS_PER_DATABASE - 1)
                ->each(fn (string $upload): bool => Storage::deleteDirectory($upload));
        } finally {
            $lock->release();
        }
    }

    protected function startDatabaseImport(Request $request, Model $resource, int $teamId, string $statusRoute, array $routeParameters): JsonResponse
    {
        $this->authorize('update', $resource);
        $payload = $request->json()->all() ?: $request->request->all();
        $allowed = ['source', 'upload_id', 's3_storage_uuid', 'path', 'dump_all', 'replace_existing', 'keep_owners', 'restore_mysql_users', 'sqlite_database', 'postgres_database', 'create_database'];
        $validator = Validator::make($payload, [
            'source' => ['required', Rule::in(['upload', 's3', 'server'])],
            'upload_id' => ['required_if:source,upload', 'prohibited_unless:source,upload', 'uuid'],
            's3_storage_uuid' => ['required_if:source,s3', 'prohibited_unless:source,s3', 'string'],
            'path' => ['required_if:source,s3,server', 'prohibited_if:source,upload', 'string', 'max:4096'],
            'dump_all' => ['sometimes', 'boolean'],
            'replace_existing' => ['sometimes', 'boolean'],
            'keep_owners' => ['sometimes', 'boolean'],
            'restore_mysql_users' => ['sometimes', 'boolean'],
            'sqlite_database' => ['sometimes', 'string', 'max:255'],
            'postgres_database' => ['sometimes', 'string', 'regex:'.ValidationPatterns::POSTGRES_RESTORE_DATABASE_PATTERN],
            'create_database' => ['sometimes', 'boolean'],
        ]);
        $extraFields = array_diff(array_keys($payload), $allowed);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            foreach ($extraFields as $field) {
                $errors->add($field, 'This field is not allowed.');
            }

            return response()->json(['message' => 'Validation failed.', 'errors' => $errors], 422);
        }
        if ($response = $this->deployAbilityForbiddenResponse($request, 'An import runs the dump in the database container, so it needs a token with the deploy permission.')) {
            return $response;
        }

        try {
            $source = new DatabaseImportSource((string) $payload['source'], $payload['upload_id'] ?? null, $payload['path'] ?? null, $payload['s3_storage_uuid'] ?? null, (bool) ($payload['dump_all'] ?? false), (bool) ($payload['replace_existing'] ?? false), (bool) ($payload['keep_owners'] ?? false), isset($payload['sqlite_database']) ? (string) $payload['sqlite_database'] : null, (bool) ($payload['restore_mysql_users'] ?? false), $payload['postgres_database'] ?? null, (bool) ($payload['create_database'] ?? false));
            $activity = app(StartDatabaseImport::class)->handle($resource, $source, $teamId);
        } catch (DatabaseImportException $exception) {
            return response()->json(['message' => $exception->getMessage()], $exception->status);
        }
        auditLog('api.database.import_started', [
            'team_id' => $teamId,
            'database_uuid' => $resource->uuid,
            'database_name' => $resource->name,
            'source' => $source->type,
            'replace_existing' => $source->replaceExisting,
            'keep_owners' => $source->keepOwners,
            'restore_mysql_users' => $source->restoreMysqlUsers,
            'postgres_database' => $source->postgresDatabase,
            'create_database' => $source->createDatabase,
            'activity_id' => $activity->id,
        ]);
        $url = route($statusRoute, [...$routeParameters, 'activity_id' => $activity->id], false);

        return response()->json(['id' => $activity->id, 'status' => data_get($activity, 'properties.status'), 'message' => 'Database import queued.', 'status_url' => $url], 202)->header('Location', $url);
    }

    protected function showDatabaseImport(Model $resource, int $teamId, int $activityId): JsonResponse
    {
        $this->authorize('view', $resource);
        $activity = Activity::query()->whereKey($activityId)
            ->where('properties->team_id', $teamId)
            ->where('properties->type_uuid', $resource->uuid)
            ->where('properties->operation', 'database_import')->first();
        if (! $activity) {
            return response()->json(['message' => 'Database import not found.'], 404);
        }
        $status = data_get($activity, 'properties.status');
        $terminal = in_array($status, ['finished', 'error', 'killed', 'cancelled', 'closed'], true);

        return response()->json([
            'id' => $activity->id,
            'status' => $status,
            'exit_code' => data_get($activity, 'properties.exitCode'),
            'output' => canReadResourceSecretsFromApi($resource) && request()->user()->can('update', $resource)
                ? remove_iip(RunRemoteProcess::decodeOutput($activity))
                : null,
            'created_at' => $activity->created_at,
            'updated_at' => $activity->updated_at,
            'finished_at' => $terminal ? $activity->updated_at : null,
        ]);
    }
}
