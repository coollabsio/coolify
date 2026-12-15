<?php

namespace App\Support\DatabaseImport;

use App\Actions\Database\StartDatabaseImport;
use App\Http\Middleware\LimitLivewireUploads;
use Closure;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Storage;
use League\Flysystem\UnableToRetrieveMetadata;
use Symfony\Component\HttpKernel\Exception\HttpException;

/**
 * Limits the disk space that database backup uploads use on the Coolify host. The first chunk of an
 * upload reserves its declared size, and the received bytes must stay inside the reservation. Staged
 * files count with their size on disk, so the space comes back when an import or a cleanup deletes them.
 */
final class UploadStorage
{
    /** Bytes that the staged files and the unfinished uploads of one team may use. */
    public const MAX_TEAM_BYTES = 2 * StartDatabaseImport::MAX_BYTES;

    /** Bytes that the staged files and the unfinished uploads of all teams may use. */
    public const MAX_TOTAL_BYTES = 100 * 1024 ** 3;

    /** Part of the disk that must stay free, but at least LimitLivewireUploads::MIN_FREE_BYTES. */
    public const MIN_FREE_DISK_RATIO = 0.1;

    /** uploads:clear runs each hour and deletes chunks that are older than one hour. */
    private const RESERVATION_SECONDS = 2 * 3600;

    private const RESERVATIONS_KEY = 'database-import-uploads:reservations';

    /** @var (Closure(): array{free: int, total: int})|null */
    private static ?Closure $measureDisk = null;

    /**
     * Replaces the measurement of the disk, for tests. Pass null to measure the real disk again.
     *
     * @param  (Closure(): array{free: int, total: int})|null  $measure
     */
    public static function measureDiskUsing(?Closure $measure): void
    {
        self::$measureDisk = $measure;
    }

    /**
     * Counts a received chunk or file against the reservation of its upload. The first chunk
     * reserves the declared total size. A complete file without a declared size reserves its own size.
     *
     * @throws HttpException 422 when the upload sends more than its declared size, 507 when the
     *                       limits have no room for it, 429 when other uploads hold the lock too long
     */
    public static function accept(int $teamId, string $uploadKey, int $declaredBytes, int $chunkIndex, UploadedFile $chunk): void
    {
        $bytes = max(0, (int) $chunk->getSize());

        try {
            Cache::lock(self::RESERVATIONS_KEY.':lock', 30)->block(10, function () use ($teamId, $uploadKey, $declaredBytes, $chunkIndex, $bytes): void {
                $reservations = self::activeReservations();
                $reservation = $reservations[$uploadKey] ?? null;

                if ($reservation === null) {
                    if ($declaredBytes > 0 && $bytes > $declaredBytes) {
                        throw new HttpException(422, 'The upload is larger than its declared size.');
                    }
                    $reservation = ['team' => $teamId, 'reserved' => max($declaredBytes, $bytes), 'received' => 0, 'chunks' => []];
                    self::ensureRoomFor($reservation, $reservations);
                    // A client can send the key of a released upload again; the new upload must count.
                    Cache::forget(self::releasedKey($uploadKey));
                }
                // A retried chunk replaces the earlier chunk with its index on disk, so it counts once.
                $received = $reservation['received'] - ($reservation['chunks'][$chunkIndex] ?? 0) + $bytes;
                if ($received > $reservation['reserved']) {
                    throw new HttpException(422, 'The upload is larger than its declared size.');
                }

                if (self::disk()['free'] - $bytes < LimitLivewireUploads::MIN_FREE_BYTES) {
                    throw new HttpException(507, 'Not enough free disk space for uploads.');
                }

                $reservation['received'] = $received;
                $reservation['chunks'][$chunkIndex] = $bytes;
                $reservation['expires_at'] = now()->getTimestamp() + self::RESERVATION_SECONDS;
                $reservations[$uploadKey] = $reservation;
                Cache::put(self::RESERVATIONS_KEY, $reservations, self::RESERVATION_SECONDS);
            });
        } catch (LockTimeoutException) {
            throw new HttpException(429, 'Too many uploads at the same time. Try again later.');
        }
    }

    /**
     * Ends the reservation of a finished upload. Its staged file counts with its size on disk now.
     * The marker needs no lock, so a busy lock cannot keep the reservation until it expires.
     */
    public static function release(string $uploadKey): void
    {
        Cache::put(self::releasedKey($uploadKey), true, self::RESERVATION_SECONDS);
    }

    private static function releasedKey(string $uploadKey): string
    {
        return self::RESERVATIONS_KEY.':released:'.$uploadKey;
    }

    /**
     * @param  array{team: int, reserved: int, received: int, chunks: array<int, int>}  $reservation
     * @param  array<string, array{team: int, reserved: int, received: int, chunks: array<int, int>, expires_at: int}>  $reservations
     */
    private static function ensureRoomFor(array $reservation, array $reservations): void
    {
        $teamReserved = collect($reservations)->where('team', $reservation['team'])->sum('reserved');
        $teamStaged = self::stagedBytes("upload/{$reservation['team']}") + self::stagedBytes("upload/imports/{$reservation['team']}");
        if ($teamStaged + $teamReserved + $reservation['reserved'] > self::MAX_TEAM_BYTES) {
            throw new HttpException(507, 'The backup uploads of this team use their storage limit of '.self::gib(self::MAX_TEAM_BYTES).'. Import the uploaded backups, or wait until unfinished uploads expire, then try again.');
        }

        if (self::stagedBytes('upload') + collect($reservations)->sum('reserved') + $reservation['reserved'] > self::MAX_TOTAL_BYTES) {
            throw new HttpException(507, 'The backup uploads of all teams use their storage limit. Try again later.');
        }

        $disk = self::disk();
        $unreceived = collect($reservations)->sum(fn (array $other): int => $other['reserved'] - $other['received']);
        $minFreeBytes = max(LimitLivewireUploads::MIN_FREE_BYTES, (int) ($disk['total'] * self::MIN_FREE_DISK_RATIO));
        if ($minFreeBytes > $disk['free'] - $unreceived - $reservation['reserved']) {
            throw new HttpException(507, 'Not enough free disk space for this upload.');
        }
    }

    /**
     * @return array<string, array{team: int, reserved: int, received: int, chunks: array<int, int>, expires_at: int}>
     */
    private static function activeReservations(): array
    {
        $now = now()->getTimestamp();

        return array_filter(
            (array) Cache::get(self::RESERVATIONS_KEY, []),
            fn (array $reservation, string $uploadKey): bool => $reservation['expires_at'] > $now && ! Cache::has(self::releasedKey($uploadKey)),
            ARRAY_FILTER_USE_BOTH,
        );
    }

    private static function stagedBytes(string $directory): int
    {
        return collect(Storage::allFiles($directory))->sum(function (string $file): int {
            try {
                return (int) Storage::size($file);
            } catch (UnableToRetrieveMetadata) {
                // An import or a cleanup can delete a file after the listing.
                return 0;
            }
        });
    }

    /**
     * @return array{free: int, total: int}
     */
    private static function disk(): array
    {
        if (self::$measureDisk !== null) {
            return (self::$measureDisk)();
        }
        $free = @disk_free_space(Storage::path(''));
        $total = @disk_total_space(Storage::path(''));

        return ['free' => $free === false ? PHP_INT_MAX : (int) $free, 'total' => $total === false ? 0 : (int) $total];
    }

    private static function gib(int $bytes): string
    {
        return ($bytes / 1024 ** 3).' GiB';
    }
}
