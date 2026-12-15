<?php

namespace App\Support\DatabaseImport;

use Illuminate\Http\Request;
use Pion\Laravel\ChunkUpload\Handler\AbstractHandler;
use Pion\Laravel\ChunkUpload\Handler\DropZoneUploadHandler;
use Pion\Laravel\ChunkUpload\Handler\SingleUploadHandler;

/**
 * Database backup uploads accept DropZone chunks or one file. The other chunk protocols of the
 * upload library are not accepted.
 */
final class ChunkUploadHandler
{
    /**
     * @return class-string<AbstractHandler>
     */
    public static function for(Request $request): string
    {
        return DropZoneUploadHandler::canBeUsedForRequest($request) ? DropZoneUploadHandler::class : SingleUploadHandler::class;
    }

    /**
     * An upload in more than one chunk must declare its total size, because its first chunk reserves
     * the disk space for all chunks. A complete file in one request needs no declared size.
     */
    public static function declaresTotalSize(Request $request): bool
    {
        return (int) $request->input('dztotalchunkcount', 1) <= 1 || (int) $request->input('dztotalfilesize', 0) > 0;
    }

    /**
     * The index of the chunk in the request. A complete file is chunk 0.
     */
    public static function chunkIndex(Request $request): int
    {
        return DropZoneUploadHandler::canBeUsedForRequest($request) ? $request->integer(DropZoneUploadHandler::CHUNK_INDEX) : 0;
    }
}
