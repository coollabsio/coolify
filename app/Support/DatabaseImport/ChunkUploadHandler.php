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
}
