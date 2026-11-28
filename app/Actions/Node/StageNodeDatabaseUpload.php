<?php

namespace App\Actions\Node;

use App\Models\NodeWorkload;
use App\Models\User;
use App\Support\DatabaseBackupFileValidator;
use Illuminate\Http\Request;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;
use Pion\Laravel\ChunkUpload\Handler\HandlerFactory;
use Pion\Laravel\ChunkUpload\Receiver\FileReceiver;
use RuntimeException;
use Throwable;

/**
 * Receives one chunk (v4 chunk upload) or a whole file of an import into a cluster database
 * (decision 0034) and stages the finished file at `upload/imports/<team>/<workload uuid>/<upload id>/restore`.
 * The caller authorizes `update` on the database.
 */
class StageNodeDatabaseUpload
{
    /**
     * @return array{done: bool, percentage?: float, upload?: array{upload_id: string, filename: string, size: int, compression: string, format: string}}
     *
     * @throws RuntimeException with the HTTP status as its code
     */
    public static function receive(Request $request, NodeWorkload $workload, string $uploadId, User $user): array
    {
        if (! ImportNodeDatabase::supports($workload)) {
            throw new RuntimeException('Imports are not available for this database type.', 422);
        }
        if (! ImportNodeDatabase::nodeSupportsImport($workload)) {
            throw new RuntimeException('The server of this database does not support imports. Upgrade Sentinel and try again.', 409);
        }
        if (ImportNodeDatabase::isActive($workload)) {
            throw new RuntimeException('An import of this database is running. Wait until it ends.', 409);
        }
        if (! Str::isUuid($uploadId)) {
            throw new RuntimeException('The upload ID is invalid.', 422);
        }
        $chunk = $request->file('file');
        $name = $chunk instanceof UploadedFile ? $chunk->getClientOriginalName() : '';
        if ($name !== '' && ImportNodeDatabase::refusedExtension($name)) {
            throw new RuntimeException(ImportNodeDatabase::REFUSED_FORMAT_MESSAGE, 422);
        }
        if ($name === '' || ! ImportNodeDatabase::allowedExtension($name)) {
            throw new RuntimeException('Unsupported file type. Allowed extensions: '.implode(', ', [...array_diff(DatabaseBackupFileValidator::ALLOWED_EXTENSIONS, ImportNodeDatabase::REFUSED_EXTENSIONS), 'rdb', 'rdb.gz']).', and each of them with .zst.', 422);
        }

        $chunked = $request->has('dzchunkindex');
        $declared = $chunked ? (int) $request->input('dztotalfilesize', $request->input('dzTotalFilesize', 0)) : (int) $chunk->getSize();
        $offset = $chunked ? (int) $request->input('dzchunkbyteoffset', 0) : 0;
        if ($declared <= 0 || $declared > ImportNodeDatabase::MAX_BYTES) {
            throw new RuntimeException('The file must have a size from 1 byte to 10 GiB.', 422);
        }
        if ($offset < 0 || $offset + (int) $chunk->getSize() > $declared) {
            throw new RuntimeException('The chunk does not fit the declared file size.', 422);
        }
        if ($offset === 0) {
            // The first chunk: one staged upload for each database, and space for the whole file.
            ImportNodeDatabase::discardUploads($workload);
            Storage::makeDirectory(ImportNodeDatabase::uploadDirectory($workload));
            $free = @disk_free_space(Storage::path(ImportNodeDatabase::uploadDirectory($workload)));
            if ($free === false || $free < $declared + ImportNodeDatabase::UPLOAD_RESERVE_BYTES) {
                throw new RuntimeException('The Coolify server does not have enough free disk space for this file. It needs the size of the file and 2 GiB more.', 507);
            }
        }

        $receiver = new FileReceiver('file', $request, HandlerFactory::classFromRequest($request));
        $save = $receiver->receive();
        if (! $save->isFinished()) {
            return ['done' => false, 'percentage' => $save->handler()->getPercentageDone()];
        }

        $file = $save->getFile();
        $directory = ImportNodeDatabase::stagedDirectory($workload, $uploadId);
        try {
            if (! $file instanceof UploadedFile || (int) $file->getSize() !== $declared) {
                throw new RuntimeException('The uploaded file is incomplete. Upload it again.', 422);
            }
            ImportNodeDatabase::discardUploads($workload);
            Storage::makeDirectory($directory);
            $file->move(Storage::path($directory), 'restore');
            $path = Storage::path($directory.'/restore');
            @chmod($path, 0640);
            try {
                $detected = ImportNodeDatabase::inspect($workload, $path);
            } catch (RuntimeException $exception) {
                throw new RuntimeException($exception->getMessage(), 422);
            }
            $upload = [
                'filename' => mb_substr(basename($name), 0, 255),
                'compression' => $detected['compression'],
                'format' => $detected['format'],
                'uploaded_by' => $user->id,
                'uploaded_at' => now()->toIso8601String(),
            ];
            Storage::put($directory.'/upload.json', (string) json_encode($upload));
        } catch (Throwable $exception) {
            Storage::deleteDirectory($directory);
            if ($file instanceof UploadedFile && is_file($file->getPathname())) {
                @unlink($file->getPathname());
            }
            throw $exception instanceof RuntimeException ? $exception : new RuntimeException('The file could not be staged.', 500, $exception);
        }

        return ['done' => true, 'upload' => ImportNodeDatabase::stagedUpload($workload, $uploadId)];
    }
}
