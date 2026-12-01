<?php

namespace App\Http\Middleware;

use Closure;
use Illuminate\Http\Request;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\URL;
use League\Flysystem\UnableToRetrieveMetadata;
use Livewire\Features\SupportFileUploads\FileUploadConfiguration;
use Symfony\Component\HttpFoundation\Response;

/**
 * Limits the temporary uploads of Livewire, which are stored on the disk of the Coolify host.
 * A component that needs a larger file than the global rule signs its own limit into the upload URL.
 */
class LimitLivewireUploads
{
    /** Bytes that one user may upload in one hour. */
    public const USER_BYTES_PER_HOUR = 1024 * 1024 * 1024;

    /** Bytes that all temporary uploads together may use. */
    public const MAX_DIRECTORY_BYTES = 2 * 1024 * 1024 * 1024;

    /** Bytes that must stay free on the disk for the database, Redis, and Docker. */
    public const MIN_FREE_BYTES = 2 * 1024 * 1024 * 1024;

    public static function signedUploadUrl(int $maxKilobytes): string
    {
        return URL::to(URL::temporarySignedRoute(
            'livewire.upload-file',
            now()->addMinutes(FileUploadConfiguration::maxUploadTime()),
            ['max_kb' => $maxKilobytes],
            false,
        ));
    }

    public function handle(Request $request, Closure $next): Response
    {
        // The controller rejects an invalid signature; the query values are only trusted when it is valid.
        if (! $request->hasValidRelativeSignature()) {
            return $next($request);
        }

        $maxKilobytes = (int) $request->query('max_kb');
        if ($maxKilobytes > 0) {
            config()->set('livewire.temporary_file_upload.rules', ['file', 'max:'.$maxKilobytes]);
        }

        $incomingBytes = collect(Arr::flatten(Arr::wrap($request->file('files'))))
            ->filter(fn ($file) => $file instanceof UploadedFile)
            ->sum(fn (UploadedFile $file) => (int) $file->getSize());

        $budgetKey = 'livewire-uploads:user:'.$request->user()->id;
        if ((int) Cache::get($budgetKey, 0) + $incomingBytes > self::USER_BYTES_PER_HOUR) {
            abort(429, 'Upload limit reached. Try again later.');
        }

        if (! self::hasRoomFor($incomingBytes)) {
            abort(507, 'Not enough free disk space for uploads.');
        }

        $response = $next($request);

        if ($response->isSuccessful()) {
            Cache::add($budgetKey, 0, now()->addHour());
            Cache::increment($budgetKey, $incomingBytes);
        }

        return $response;
    }

    private static function hasRoomFor(int $incomingBytes): bool
    {
        $storage = FileUploadConfiguration::storage();
        $usedBytes = collect($storage->allFiles(FileUploadConfiguration::path()))
            ->sum(function (string $file) use ($storage): int {
                try {
                    return (int) $storage->size($file);
                } catch (UnableToRetrieveMetadata $e) {
                    // The cleanup job can delete a file after the listing; only a missing file counts as zero.
                    if ($storage->exists($file)) {
                        throw $e;
                    }

                    return 0;
                }
            });
        if ($usedBytes + $incomingBytes > self::MAX_DIRECTORY_BYTES) {
            return false;
        }

        $freeBytes = @disk_free_space($storage->path(''));

        return $freeBytes === false || $freeBytes - $incomingBytes >= self::MIN_FREE_BYTES;
    }
}
