<?php

namespace App\Support\DatabaseImport;

use App\Actions\Database\StartDatabaseImport;
use App\Http\Middleware\LimitLivewireUploads;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\RateLimiter;
use Symfony\Component\HttpKernel\Exception\HttpException;

/**
 * Limits the bytes that one user can upload as database backup chunks. The declared total size
 * and chunk count come from the client, so only the received bytes can limit the disk use.
 * Chunks are deleted after an hour (config/chunk-upload.php), so the limit is per hour.
 */
class UploadByteQuota
{
    /**
     * One full upload and one retry of it.
     */
    public const BYTES_PER_HOUR = 2 * StartDatabaseImport::MAX_BYTES;

    private const DECAY_SECONDS = 3600;

    /**
     * Counts the bytes of a received chunk for the user.
     *
     * @throws HttpException 429 when the user would go over the limit, 507 when the disk of the
     *                       Coolify host would have less than the minimum free space. The bytes are not counted then.
     */
    public static function consume(int $userId, UploadedFile $chunk): void
    {
        $bytes = max(0, (int) $chunk->getSize());

        $freeBytes = @disk_free_space(storage_path('app'));
        if ($freeBytes !== false && $freeBytes - $bytes < LimitLivewireUploads::MIN_FREE_BYTES) {
            throw new HttpException(507, 'Not enough free disk space for uploads.');
        }

        $key = self::key($userId);
        if (RateLimiter::increment($key, self::DECAY_SECONDS, $bytes) > self::BYTES_PER_HOUR) {
            RateLimiter::decrement($key, self::DECAY_SECONDS, $bytes);

            throw new HttpException(429, 'Upload limit reached. Please try again in an hour.');
        }
    }

    public static function key(int $userId): string
    {
        return "database-import-upload-bytes:{$userId}";
    }
}
