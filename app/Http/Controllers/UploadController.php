<?php

namespace App\Http\Controllers;

use App\Models\Application;
use App\Services\UploadStorageService;
use App\Support\DatabaseBackupFileValidator;
use App\Support\DatabaseImport\ChunkUploadHandler;
use App\Support\DatabaseImport\UploadStorage;
use App\Support\StaticSiteArchive;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Http\UploadedFile;
use Illuminate\Routing\Controller as BaseController;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;
use Pion\Laravel\ChunkUpload\Exceptions\UploadMissingFileException;
use Pion\Laravel\ChunkUpload\Receiver\FileReceiver;
use Symfony\Component\HttpKernel\Exception\HttpException;

class UploadController extends BaseController
{
    use AuthorizesRequests;

    private const MAX_BYTES = 10 * 1024 * 1024 * 1024; // 10 GiB

    private const ALLOWED_EXTENSIONS = DatabaseBackupFileValidator::ALLOWED_EXTENSIONS;

    public function upload(Request $request)
    {
        $databaseIdentifier = request()->route('databaseUuid');
        $resource = getResourceByUuid($databaseIdentifier, data_get(auth()->user()->currentTeam(), 'id'));
        if (is_null($resource)) {
            return response()->json(['error' => 'Database not found.'], 404);
        }

        $this->authorize('uploadBackup', $resource);

        // The instance admin sent uploads to an S3 storage, so they must not use disk space on this instance.
        if (UploadStorageService::configuredStorage() !== null) {
            return response()->json(['error' => 'Uploads go to an S3 storage on this instance. Reload the page.'], 409);
        }

        $chunk = $request->file('file');
        $originalName = $chunk instanceof UploadedFile ? $chunk->getClientOriginalName() : null;
        if (blank($originalName) || ! self::hasAllowedExtension($originalName)) {
            return response()->json([
                'error' => 'Unsupported file type. Allowed extensions: '.implode(', ', self::ALLOWED_EXTENSIONS),
            ], 422);
        }

        $declaredTotalSize = (int) $request->input('dztotalfilesize', 0);
        if ($declaredTotalSize > self::MAX_BYTES) {
            return response()->json([
                'error' => 'File exceeds maximum allowed size of '.self::formatMaxSize().'.',
            ], 422);
        }

        if (! ChunkUploadHandler::declaresTotalSize($request)) {
            return response()->json(['error' => 'The total file size is required for an upload in more than one chunk.'], 422);
        }

        $receiver = new FileReceiver('file', $request, ChunkUploadHandler::for($request));

        if ($receiver->isUploaded() === false) {
            throw new UploadMissingFileException;
        }

        $teamId = (int) $resource->team()->id;
        $uploadKey = $teamId.':ui:'.auth()->id().':'.($request->string('dzuuid')->value() ?: Str::uuid()->toString());
        try {
            UploadStorage::accept($teamId, $uploadKey, $declaredTotalSize, ChunkUploadHandler::chunkIndex($request), $chunk);
        } catch (HttpException $exception) {
            return response()->json(['error' => $exception->getMessage()], $exception->getStatusCode());
        }

        $save = $receiver->receive();

        if ($save->isFinished()) {
            try {
                // The team is in the path, because a uuid alone does not tell which team may restore the file.
                return $this->saveFile($save->getFile(), "{$teamId}/{$resource->uuid}");
            } finally {
                UploadStorage::release($uploadKey);
            }
        }

        $handler = $save->handler();

        return response()->json([
            'done' => $handler->getPercentageDone(),
            'status' => true,
        ]);
    }

    /**
     * A chunk of a static site archive. With application_uuid, it is a new version of that archive site,
     * staged for the team of the application. Without, it is for a new site in the current team.
     */
    public function uploadStaticArchive(Request $request): JsonResponse
    {
        $applicationUuid = $request->input('application_uuid');
        if (filled($applicationUuid)) {
            $application = Application::query()->where('uuid', $applicationUuid)->where('is_archive_source', true)->first();
            if (! $application) {
                return response()->json(['message' => 'Application not found.'], 404);
            }
            $this->authorize('update', $application);
            $this->authorize('deploy', $application);
            $teamId = (int) $application->team()->id;
        } else {
            $this->authorize('create', Application::class);
            $teamId = (int) auth()->user()->currentTeam()->id;
        }

        return StaticSiteArchive::receiveUpload($request, $teamId);
    }

    protected function saveFile(UploadedFile $file, string $resourceIdentifier)
    {
        if (! DatabaseBackupFileValidator::isUploadAllowed($file, self::MAX_BYTES)) {
            @unlink($file->getPathname());

            return response()->json([
                'error' => 'Uploaded file failed validation.',
            ], 422);
        }

        $mime = str_replace('/', '-', $file->getMimeType());
        $file->move(Storage::path("upload/{$resourceIdentifier}"), 'restore');

        return response()->json([
            'mime_type' => $mime,
        ]);
    }

    private static function hasAllowedExtension(string $name): bool
    {
        return DatabaseBackupFileValidator::hasAllowedExtension($name);
    }

    private static function formatMaxSize(): string
    {
        return (self::MAX_BYTES / (1024 * 1024 * 1024)).' GiB';
    }
}
