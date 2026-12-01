<?php

namespace App\Http\Middleware;

use Closure;
use Illuminate\Contracts\Cache\LockTimeoutException;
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
    /** Bytes that one user may upload in one hour after the last upload. */
    public const USER_BYTES_PER_HOUR = 1024 * 1024 * 1024;

    /** Bytes that all temporary uploads together may use. */
    public const MAX_DIRECTORY_BYTES = 2 * 1024 * 1024 * 1024;

    /** Bytes that must stay free on the disk for the database, Redis, and Docker. */
    public const MIN_FREE_BYTES = 2 * 1024 * 1024 * 1024;

    /** Cache key with the bytes of uploads that passed the checks and are not stored yet. */
    private const RESERVED_KEY = 'livewire-uploads:reserved';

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
        self::reserve($budgetKey, $incomingBytes);

        $successful = false;
        try {
            $response = $next($request);
            $successful = $response->isSuccessful();

            return $response;
        } finally {
            Cache::decrement(self::RESERVED_KEY, $incomingBytes);
            if (! $successful) {
                Cache::decrement($budgetKey, $incomingBytes);
            }
        }
    }

    /**
     * Checks the limits and reserves the incoming bytes in one locked step, so that concurrent uploads see each other.
     */
    private static function reserve(string $budgetKey, int $incomingBytes): void
    {
        try {
            Cache::lock(self::RESERVED_KEY.':lock', 30)->block(10, function () use ($budgetKey, $incomingBytes) {
                $userBytes = max(0, (int) Cache::get($budgetKey, 0));
                if ($userBytes + $incomingBytes > self::USER_BYTES_PER_HOUR) {
                    abort(429, 'Upload limit reached. Try again later.');
                }

                $reservedBytes = max(0, (int) Cache::get(self::RESERVED_KEY, 0));
                if (! self::hasRoomFor($reservedBytes + $incomingBytes)) {
                    abort(507, 'Not enough free disk space for uploads.');
                }

                // put() also sets the expiry again and clears a negative value that a late release left behind.
                Cache::put($budgetKey, $userBytes + $incomingBytes, now()->addHour());
                Cache::put(self::RESERVED_KEY, $reservedBytes + $incomingBytes, now()->addMinutes(FileUploadConfiguration::maxUploadTime()));
            });
        } catch (LockTimeoutException) {
            abort(429, 'Too many uploads at the same time. Try again later.');
        }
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
