<?php

namespace App\Jobs;

use App\Actions\ImageScan\ScanImage;
use App\Enums\ApplicationDeploymentStatus;
use App\Enums\ImageScanErrorCode;
use App\Enums\ImageScanStatus;
use App\Events\ImageScanUpdated;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ImageScan;
use App\Models\Server;
use App\Models\Service;
use App\Services\ImageScan\ImageScanPolicyResolver;
use App\Services\ImageScan\ResourceScans;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Facades\Cache;
use Throwable;

/**
 * Scans the images of a resource one at a time, after it started, so the scan is not in the critical path of a
 * deploy (spec 4.4).
 */
class ScanResourceImagesJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    /** Waits before the next attempt when the scan lock of the server is busy or a deploy gate waits for it. */
    public const LOCK_RETRY_DELAYS = [60, 120, 300];

    /** Attempts of a job, for a busy lock and for an image that is still being pulled. */
    public const MAX_ATTEMPTS = 10;

    /** Images scanned when the job derives them from the resource. */
    public const MAX_DERIVED_IMAGES = 5;

    /** A service or database scan waits this long after the start was queued, so the image is pulled first. */
    public const START_DELAY_SECONDS = 30;

    /** Attempts of a job after a start: later ones wait for an image that is still being pulled. */
    public const START_MAX_ATTEMPTS = 3;

    public const START_RETRY_DELAY_SECONDS = 120;

    /** Progress stage of a scan that "Scan now" queued and that has not started yet. */
    public const QUEUED_STAGE = 'queued';

    public $tries = self::MAX_ATTEMPTS;

    /** An unexpected error fails the job; only a busy lock or a missing image retry it. */
    public $maxExceptions = 1;

    public $timeout;

    /** A resource deleted before the delayed scan runs needs no scan. */
    public $deleteWhenMissingModels = true;

    /**
     * @param  list<string>  $imageRefs  Empty: the images of the resource (imageRefsFor()).
     * @param  bool  $retryWhenImageMissing  A job after a service or database start retries an image that is not pulled yet.
     * @param  ?string  $baseImageRef  The base image of the Dockerfile build of the application.
     * @param  bool  $pullWhenMissing  "Scan now": pull an image that is not on the server.
     */
    public function __construct(public Model $resource, public ?int $deploymentQueueId = null, public array $imageRefs = [], public bool $retryWhenImageMissing = false, public ?string $baseImageRef = null, public bool $pullWhenMissing = false)
    {
        // Self-hosted Horizon works through 'high' first, so scans there would delay deployments.
        $this->onQueue(isCloud() ? maintenance_queue() : 'default');
        $images = $imageRefs === [] ? $this->derivedImageCount() : count($imageRefs);
        if ($resource instanceof Application && $deploymentQueueId === null) {
            // "Scan now" scans the images of the containers, which can be more than the given images.
            $images = max($images, self::MAX_DERIVED_IMAGES, count(ResourceScans::composeServiceNames($resource)));
        }
        // The limits of the scan server, not the highest ones: a service with many images stays below `retry_after`.
        $server = $this->server($this->deployment());
        $this->timeout = $images * ($server instanceof Server ? ScanImage::lockTtl($server) : ScanImage::MAX_LOCK_TTL);
    }

    /**
     * Queues the scan of a service or standalone database that was started. Never blocks or fails the start.
     */
    public static function dispatchAfterStart(Model $resource): void
    {
        try {
            if (! ImageScanPolicyResolver::isScanOn($resource)) {
                return;
            }

            self::dispatch($resource, null, [], true)->delay(now()->addSeconds(self::START_DELAY_SECONDS));
        } catch (Throwable $e) {
            report($e);
        }
    }

    /**
     * Shows a scan that "Scan now" queued as running at once: marks each scanned owner as queued and hides its last
     * error. The scan replaces the mark with its progress; the job removes marks that are left when it ends.
     *
     * @param  list<string>  $imageRefs
     */
    public static function markQueued(Model $resource, array $imageRefs = []): void
    {
        foreach (self::markedOwners($resource, $imageRefs) as $owner) {
            Cache::put(ScanImage::progressCacheKey($owner), [
                'run_id' => self::QUEUED_STAGE,
                'stage' => self::QUEUED_STAGE,
                'started_at' => now()->toIso8601String(),
            ], ScanImage::MAX_LOCK_TTL);
            Cache::forget(ScanImage::lastErrorCacheKey($owner));
        }
    }

    public function handle(): void
    {
        $deployment = $this->deployment();
        $server = $this->server($deployment);
        if (! $server instanceof Server) {
            $this->clearQueuedMarks();

            return;
        }

        $done = $this->doneTargets();
        $missing = [];
        $lastAttempt = $this->attempts() >= $this->tries;
        $targets = $this->scanTargets($server, $deployment);
        if ($deployment === null && $this->resource instanceof Application) {
            $this->unlinkStoppedImages($server, array_values(array_filter(array_column($targets, 2))));
        }

        foreach ($targets as [$resource, $imageRef, $imageId]) {
            $key = $this->targetKey($resource, $imageRef, $imageId);
            if (in_array($key, $done, true)) {
                continue;
            }

            $baseImageRef = $resource === $this->resource && $resource instanceof Application ? $this->baseImageRef : null;
            // Never sleeps on the server lock: a deploy gate may need it. A busy lock retries the job later.
            $scan = ScanImage::run($server, $resource, $imageRef, $deployment, 0, $baseImageRef, retryWhenBusy: ! $lastAttempt, pullWhenMissing: $this->pullWhenMissing, imageId: $imageId);

            if (! $lastAttempt && ScanImage::lockWasBusy($scan)) {
                $this->rememberDoneTargets($done);
                $this->release(self::lockRetryDelay($this->attempts()));

                return;
            }

            if ($this->shouldRetry($scan)) {
                // Only the last attempt leaves the error visible.
                Cache::forget(ScanImage::lastErrorCacheKey($resource));
                $missing[] = $key;
            } else {
                $done[] = $key;
            }
        }

        if ($missing !== []) {
            $this->rememberDoneTargets($done);
            $this->release(self::START_RETRY_DELAY_SECONDS);

            return;
        }

        $this->clearQueuedMarks();
    }

    public function failed(?Throwable $exception = null): void
    {
        $this->clearQueuedMarks();
    }

    /**
     * The owners that markQueued() marks: the application, or the scanned applications and databases of a service.
     *
     * @param  list<string>  $imageRefs
     * @return list<Model>
     */
    private static function markedOwners(Model $resource, array $imageRefs): array
    {
        if ($resource instanceof Application) {
            return $imageRefs === [] ? [] : [$resource];
        }

        return array_map(fn (array $target): Model => $target[0], ResourceScans::scanTargets($resource));
    }

    /**
     * Removes the queued marks that no scan replaced (for example a scan that could not start), and tells open pages.
     */
    private function clearQueuedMarks(): void
    {
        foreach (self::markedOwners($this->resource, $this->imageRefs) as $owner) {
            $key = ScanImage::progressCacheKey($owner);
            if (data_get(Cache::get($key), 'stage') !== self::QUEUED_STAGE) {
                continue;
            }

            Cache::forget($key);
            $teamId = method_exists($owner, 'team') ? $owner->team()?->id : null;
            ImageScanUpdated::dispatch($teamId, (string) $owner->getAttribute('uuid'), self::QUEUED_STAGE, true);
        }
    }

    /**
     * The wait before attempt $attempt + 1 after a busy lock: 60, 120, then 300 seconds.
     */
    public static function lockRetryDelay(int $attempt): int
    {
        return self::LOCK_RETRY_DELAYS[min(max($attempt, 1), count(self::LOCK_RETRY_DELAYS)) - 1];
    }

    private function shouldRetry(ImageScan $scan): bool
    {
        return $this->retryWhenImageMissing
            && $this->attempts() < min(self::START_MAX_ATTEMPTS, $this->tries)
            && $scan->status === ImageScanStatus::Failed
            && $scan->error_code === ImageScanErrorCode::ImageMissing;
    }

    private function targetKey(Model $resource, string $imageRef, ?string $imageId = null): string
    {
        return $resource->getMorphClass().':'.$resource->getKey().':'.$imageRef.($imageId === null ? '' : '@'.$imageId);
    }

    /**
     * A released job runs again from its stored payload, so the targets of earlier attempts are kept in the cache.
     *
     * @return list<string>
     */
    private function doneTargets(): array
    {
        $uuid = $this->job?->uuid();

        return $uuid === null ? [] : (array) Cache::get("image-scan:start-done:{$uuid}", []);
    }

    /**
     * @param  list<string>  $done
     */
    private function rememberDoneTargets(array $done): void
    {
        $uuid = $this->job?->uuid();
        if ($uuid !== null) {
            Cache::put("image-scan:start-done:{$uuid}", $done, now()->addHours(2));
        }
    }

    /**
     * The images a resource runs. Applications: the images of their latest completed scans. Services: the images of
     * their applications and databases. Standalone databases: their image.
     *
     * @return list<string>
     */
    public function imageRefsFor(Model $resource): array
    {
        if ($resource instanceof Application) {
            return ImageScan::query()
                ->where('resource_type', $resource->getMorphClass())
                ->where('resource_id', $resource->getKey())
                ->where('status', ImageScanStatus::Completed)
                ->orderByDesc('scanned_at')
                ->orderByDesc('id')
                ->pluck('image_ref')
                ->unique()
                ->take(self::MAX_DERIVED_IMAGES)
                ->values()
                ->all();
        }

        return array_map(fn (array $target): string => $target[1], $this->scanTargetsFor($resource));
    }

    /**
     * Each image with the resource its result belongs to, and the image ID to scan when Coolify knows it. A service
     * keeps results per application and database.
     *
     * @return list<array{0: Model, 1: string, 2: ?string}>
     */
    private function scanTargets(Server $server, ?ApplicationDeploymentQueue $deployment): array
    {
        $targets = match (true) {
            $this->resource instanceof Application => $this->applicationTargets($server, $deployment),
            $this->imageRefs !== [] => array_map(fn ($imageRef): array => [$this->resource, $imageRef, null], $this->imageRefs),
            default => array_map(fn (array $target): array => [...$target, null], $this->scanTargetsFor($this->resource)),
        };

        $seen = [];

        return array_values(array_filter($targets, function (array $target) use (&$seen): bool {
            [$resource, $imageRef, $imageId] = $target;
            if (! is_string($imageRef)) {
                return false;
            }
            $key = $this->targetKey($resource, $imageRef, $imageId);
            if (isset($seen[$key])) {
                return false;
            }
            $seen[$key] = true;

            return true;
        }));
    }

    /**
     * The images of an application with the image ID that its containers on the server run. A tag can point to
     * another image than a container runs (a later build, or another application that builds the same tag), so the
     * ID decides what is scanned. Without a deployment ("Scan now"), every image that a container of the application
     * runs is scanned, and the given images only when Coolify finds no container.
     *
     * @return list<array{0: Model, 1: string, 2: ?string}>
     */
    private function applicationTargets(Server $server, ?ApplicationDeploymentQueue $deployment): array
    {
        $containers = $this->containerImages($server, (int) ($deployment?->pull_request_id ?? 0));
        if ($deployment === null && $containers !== []) {
            return array_map(fn (array $container): array => [$this->resource, $container['ref'], $container['id']], $containers);
        }

        $refs = $this->imageRefs !== [] ? $this->imageRefs : $this->imageRefsFor($this->resource);

        return array_map(fn ($imageRef): array => [
            $this->resource,
            $imageRef,
            collect($containers)->firstWhere('ref', $imageRef)['id'] ?? null,
        ], $refs);
    }

    /**
     * The image ID and the image ref of each container of the application (also stopped ones) with the pull request
     * ID, each image ID once. Empty when the containers cannot be listed.
     *
     * @return list<array{id: string, ref: string}>
     */
    private function containerImages(Server $server, int $pullRequestId): array
    {
        $script = containerIdsByOwnerScript('application', (string) $this->resource->getAttribute('uuid'), ["label=coolify.pullRequestId={$pullRequestId}"])
            .'; [ -z "$container_ids" ] || docker container inspect --format '.escapeshellarg('{{.Image}} {{.Config.Image}}').' $container_ids';

        try {
            $output = (string) instant_remote_process(['sh -c '.escapeshellarg($script)], $server, false);
        } catch (Throwable $e) {
            report($e);

            return [];
        }

        return collect(explode("\n", $output))
            ->map(fn (string $line): array => preg_split('/\s+/', trim($line), 2, PREG_SPLIT_NO_EMPTY) ?: [])
            ->filter(fn (array $parts): bool => preg_match('/\Asha256:[a-f0-9]{64}\z/', $parts[0] ?? '') === 1)
            ->map(fn (array $parts): array => ['id' => $parts[0], 'ref' => trim($parts[1] ?? '') ?: $parts[0]])
            ->unique('id')
            ->values()
            ->all();
    }

    /**
     * "Scan now" links its results to the latest finished deployment of the application (see `ScanImage`). Rows of
     * images that no container of the application runs leave that deployment first, so they stop being current
     * results. They stay as history.
     *
     * @param  list<string>  $runningImageIds
     */
    private function unlinkStoppedImages(Server $server, array $runningImageIds): void
    {
        if ($runningImageIds === []) {
            return;
        }

        $latest = ApplicationDeploymentQueue::query()
            ->where('application_id', (string) $this->resource->getKey())
            ->where('pull_request_id', 0)
            ->where('status', ApplicationDeploymentStatus::FINISHED->value)
            ->max('id');
        if ($latest === null) {
            return;
        }

        $this->resource->imageScans()
            ->where('server_id', $server->id)
            ->where('deployment_queue_id', $latest)
            ->whereNotIn('image_id', $runningImageIds)
            ->update(['deployment_queue_id' => null]);
    }

    /**
     * @return list<array{0: Model, 1: string}>
     */
    private function scanTargetsFor(Model $resource): array
    {
        return ResourceScans::scanTargets($resource);
    }

    private function derivedImageCount(): int
    {
        if ($this->resource instanceof Service) {
            return max(self::MAX_DERIVED_IMAGES, $this->resource->applications()->count() + $this->resource->databases()->count());
        }

        return self::MAX_DERIVED_IMAGES;
    }

    private function deployment(): ?ApplicationDeploymentQueue
    {
        if ($this->deploymentQueueId === null || ! $this->resource instanceof Application) {
            return null;
        }

        return ApplicationDeploymentQueue::query()
            ->whereKey($this->deploymentQueueId)
            ->where('application_id', (string) $this->resource->getKey())
            ->first();
    }

    /**
     * The server of the deployment (an additional server runs its own copy of the image), else the server the
     * scan policy of the resource uses.
     */
    private function server(?ApplicationDeploymentQueue $deployment): ?Server
    {
        $server = $deployment?->server ?? ImageScanPolicyResolver::mainServerOf($this->resource);

        return $server instanceof Server ? $server : null;
    }
}
