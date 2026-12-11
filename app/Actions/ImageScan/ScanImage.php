<?php

namespace App\Actions\ImageScan;

use App\Enums\ApplicationDeploymentStatus;
use App\Enums\ImageScanErrorCode;
use App\Enums\ImageScanStatus;
use App\Events\ImageScanUpdated;
use App\Jobs\PrepareImageScannerJob;
use App\Jobs\RefreshCandidatesJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ImageSbom;
use App\Models\ImageScan;
use App\Models\Server;
use App\Services\ImageScan\Finding;
use App\Services\ImageScan\GrypeReportParser;
use App\Services\ImageScan\IgnoreMatcher;
use App\Services\ImageScan\ImageRef;
use App\Services\ImageScan\ImageScanPolicyResolver;
use App\Services\ImageScan\Package;
use App\Services\ImageScan\ResolvedImageScanPolicy;
use App\Services\ImageScan\ResourceScans;
use App\Services\ImageScan\ScanFailed;
use App\Services\ImageScan\ScannerCommands;
use App\Services\ImageScan\ScanNotifications;
use App\Services\ImageScan\SecurityStatus;
use App\Services\ImageScan\SyftPackageParser;
use Carbon\CarbonImmutable;
use Illuminate\Contracts\Cache\Lock;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Str;
use InvalidArgumentException;
use Lorisleiva\Actions\Concerns\AsAction;
use Symfony\Component\Yaml\Exception\ParseException;
use Throwable;

/**
 * Scans one local image on a server with Syft and Grype and stores the result for a resource (spec 4.1).
 *
 * A scan row exists only for an image ID that was inspected. Progress lives in the cache
 * (`progressCacheKey()`), the last failure too (`lastErrorCacheKey()`).
 */
class ScanImage
{
    use AsAction;

    /** lockTtl() without its SBOM and its four Grype runs (two database status reads and two scans). */
    private const LOCK_TTL_WITHOUT_SCANNERS = self::TIMEOUT_DB_UPDATE
        + 2 * self::TIMEOUT_DEFAULT + self::TIMEOUT_PULL
        + self::TIMEOUT_DEFAULT + self::TIMEOUT_PACKAGES
        + self::TIMEOUT_DEFAULT;

    /** sbomStepTimeout() at the highest Syft time limit: `docker save` and Syft each get the Syft time limit. */
    private const MAX_SBOM_STEP_SECONDS = 2 * ScannerCommands::MAX_SYFT_TIMEOUT + self::STEP_MARGIN;

    /** Registry SBOM, packages, and two Grype runs at the highest Syft and Grype time limits: one candidate scan at most. */
    public const MAX_SCANNER_STEPS_SECONDS = ScannerCommands::MAX_SYFT_TIMEOUT + self::STEP_MARGIN
        + self::TIMEOUT_PACKAGES + 2 * (ScannerCommands::MAX_GRYPE_TIMEOUT + self::STEP_MARGIN);

    /** lockTtl() at the highest Syft and Grype time limits: for job timeouts and marks that do not know the server. */
    public const MAX_LOCK_TTL = self::LOCK_TTL_WITHOUT_SCANNERS
        + self::MAX_SBOM_STEP_SECONDS
        + 4 * (ScannerCommands::MAX_GRYPE_TIMEOUT + self::STEP_MARGIN);

    /**
     * One wait of a deploy gate for the server lock (spec 5); background scans never wait. The gate waits again while
     * the lock is busy, see `DeploymentImageScan::gateLockWaitSeconds()`.
     */
    public const GATE_LOCK_WAIT_SECONDS = 120;

    public const LAST_ERROR_TTL_DAYS = 7;

    /** ScannerCommands budgets plus 60 s. */
    private const TIMEOUT_DEFAULT = 120;

    private const TIMEOUT_DB_UPDATE = 960;

    private const TIMEOUT_PACKAGES = 360;

    /** SSH time on top of the time limit of a scanner container. */
    private const STEP_MARGIN = 60;

    private const TIMEOUT_PULL = 660;

    private const DB_MAX_AGE_DAYS = 5;

    /** A scan updates a database older than this first, for servers that rescan less often than every day. */
    private const DB_UPDATE_AGE_DAYS = 3;

    private const DISK_RESERVE_BYTES = 1073741824;

    /** Exit codes of `timeout`: stopped, or killed after the grace period. */
    private const EXIT_TIMEOUT = [124, 137];

    /** Exit code of a failed `docker run`, for example a missing bind mount source. */
    private const EXIT_DOCKER_RUN = 125;

    private string $runId = '';

    private int $lockTtl = self::MAX_LOCK_TTL;

    private CarbonImmutable $startedAt;

    private bool $pullWhenMissing = false;

    /**
     * Never throws for scan problems. Callers such as the deploy gate must use the returned scan: on a failure it is an
     * unsaved scan with status Failed and an error code, and a completed scan row of the same image keeps its results.
     * A Failed row is saved only when no row exists yet for the inspected image.
     *
     * @param  int  $lockWaitSeconds  A deploy gate waits for the server lock; 0 tries once (background scans).
     * @param  ?string  $baseImageRef  The base image of the final stage of a Dockerfile build (spec 7.4), stored on the scan.
     * @param  bool  $queueCandidateCheck  Queue the check for newer versions; the deploy gate queues it itself.
     * @param  bool  $retryWhenBusy  The caller retries later when the lock is busy: a busy lock is not recorded as the last error.
     * @param  bool  $pullWhenMissing  Pull an image that is not on the server ("Scan now"). Images that Coolify builds are never pulled.
     * @param  ?string  $imageId  The image ID (`sha256:{hex}`) that a container of the resource runs. The scan inspects this ID,
     *                            not $imageRef, because the tag can point to another image by now. Never pulled.
     */
    public function handle(Server $server, Model $resource, string $imageRef, ?ApplicationDeploymentQueue $deployment = null, int $lockWaitSeconds = 0, ?string $baseImageRef = null, bool $queueCandidateCheck = true, bool $retryWhenBusy = false, bool $pullWhenMissing = false, ?string $imageId = null): ImageScan
    {
        $this->runId = Str::lower(Str::random(24));
        $this->lockTtl = self::lockTtl($server);
        $this->pullWhenMissing = $pullWhenMissing;
        $this->startedAt = CarbonImmutable::now();
        $policy = ImageScanPolicyResolver::for($resource, $server);
        $context = ['server' => (string) $server->name];

        if ($server->isTransferredAway() || ! $policy->scanEnabled) {
            return $this->unsavedFailure($server, $resource, $imageRef, null, ImageScanErrorCode::ScanningOff, $context);
        }

        try {
            ImageRef::parse($imageRef);
        } catch (InvalidArgumentException $e) {
            $failure = new ScanFailed(ImageScanErrorCode::Unknown, detail: "invalid image reference '{$imageRef}' of {$resource->getAttribute('name')}: {$e->getMessage()}");
            $failure->log($server, $imageRef);

            return $this->failBeforeRow($server, $resource, $imageRef, null, ImageScanErrorCode::Unknown, $failure->errorContext($context));
        }

        if ($imageId !== null && preg_match('/\Asha256:[a-f0-9]{64}\z/', $imageId) !== 1) {
            $failure = new ScanFailed(ImageScanErrorCode::Unknown, detail: 'invalid image ID');
            $failure->log($server, $imageRef);

            return $this->failBeforeRow($server, $resource, $imageRef, null, ImageScanErrorCode::Unknown, $failure->errorContext($context));
        }

        $lock = self::serverLock($server);
        if (! self::acquireServerLock($lock, $server, $lockWaitSeconds)) {
            return $retryWhenBusy
                ? $this->unsavedFailure($server, $resource, $imageRef, null, ImageScanErrorCode::LockBusy, $context)
                : $this->failBeforeRow($server, $resource, $imageRef, null, ImageScanErrorCode::LockBusy, $context);
        }

        try {
            $scan = $this->scan($server, $resource, $imageRef, $deployment, $policy, $context, self::validBaseImageRef($baseImageRef), $imageId);
        } finally {
            $lock->release();
        }

        $this->notifyAfterScan($scan, $deployment?->id);
        if ($queueCandidateCheck) {
            $this->queueCandidateCheck($scan);
        }

        return $scan;
    }

    /**
     * Records what the notifications covered and alerts for new problems that attackers are using or are likely to
     * use (spec 15.8). The alert is a queued notification, so a deploy never waits for it.
     */
    private function notifyAfterScan(ImageScan $scan, ?int $deploymentId = null): void
    {
        try {
            ScanNotifications::afterScan($scan, $deploymentId);
        } catch (Throwable $e) {
            report($e);
        }
    }

    /**
     * Looks for a newer version that fixes the findings in a queued job, after the lock is released, so a deploy never waits for it (spec 7.1).
     */
    private function queueCandidateCheck(ImageScan $scan): void
    {
        try {
            if (RefreshCandidates::shouldRefresh($scan)) {
                RefreshCandidatesJob::queueCheck($scan);
            }
        } catch (Throwable $e) {
            report($e);
        }
    }

    /**
     * Rescans one local image for every resource that runs it on the server (spec 4.5): one SBOM and one Grype run,
     * then the row of each resource, with its own summary. Never throws for scan problems; a failure is recorded per
     * resource like in handle(), and completed rows keep their results.
     *
     * @param  list<array{0: Model, 1: string}>  $targets  Each resource with the image ref of its container.
     * @param  bool  $retryWhenBusy  The caller retries later when the lock is busy: a busy lock is not recorded as the last error.
     * @return list<ImageScan>
     */
    public function rescan(Server $server, string $imageId, array $targets, int $lockWaitSeconds = 0, bool $retryWhenBusy = false): array
    {
        $this->runId = Str::lower(Str::random(24));
        $this->lockTtl = self::lockTtl($server);
        $this->startedAt = CarbonImmutable::now();
        $context = ['server' => (string) $server->name];

        if ($server->isTransferredAway()) {
            return [];
        }

        $targets = array_values(array_filter(
            array_map(fn (array $target): array => [...$target, ImageScanPolicyResolver::for($target[0], $server)], $targets),
            fn (array $target): bool => $target[2]->scanEnabled,
        ));
        if ($targets === []) {
            return [];
        }

        if (preg_match('/\Asha256:[a-f0-9]{64}\z/', $imageId) !== 1) {
            $failure = new ScanFailed(ImageScanErrorCode::Unknown, detail: 'invalid image ID');
            $failure->log($server, $imageId);

            return array_map(fn (array $target) => $this->failBeforeRow($server, $target[0], $target[1], null, ImageScanErrorCode::Unknown, $failure->errorContext($context)), $targets);
        }

        $lock = self::serverLock($server);
        if (! self::acquireServerLock($lock, $server, $lockWaitSeconds)) {
            return array_map(fn (array $target) => $retryWhenBusy
                ? $this->unsavedFailure($server, $target[0], $target[1], $imageId, ImageScanErrorCode::LockBusy, $context)
                : $this->failBeforeRow($server, $target[0], $target[1], $imageId, ImageScanErrorCode::LockBusy, $context), $targets);
        }

        try {
            $scans = $this->scanShared($server, $imageId, $targets, $context);
        } finally {
            $lock->release();
        }

        foreach ($scans as $scan) {
            $this->notifyAfterScan($scan);
        }

        return $scans;
    }

    /**
     * The longest run of handle() under the lock: database status, update, and status again, inspect, pull, and
     * inspect again, Grype on a stored SBOM that is gone, disk check, SBOM, packages, Grype, cleanup. The lock must
     * not expire under a scan that still runs.
     */
    public static function lockTtl(Server $server): int
    {
        return self::LOCK_TTL_WITHOUT_SCANNERS + self::sbomStepTimeout($server) + 4 * self::grypeStepTimeout($server);
    }

    /** The deploy time that a gate keeps for its own scan (database update, database status, SBOM, and Grype) after it waited for the lock. */
    public static function gateScanReserveSeconds(Server $server): int
    {
        return self::TIMEOUT_DB_UPDATE + self::sbomStepTimeout($server) + 2 * self::grypeStepTimeout($server);
    }

    /** SSH timeout of one SBOM step on the server: `docker save` of a local image, then Syft. */
    public static function sbomStepTimeout(Server $server): int
    {
        return ScannerCommands::saveTimeout($server) + ScannerCommands::syftTimeout($server) + self::STEP_MARGIN;
    }

    /** SSH timeout of one SBOM step of a registry image on the server: Syft only, no `docker save`. */
    public static function registrySbomStepTimeout(Server $server): int
    {
        return ScannerCommands::syftTimeout($server) + self::STEP_MARGIN;
    }

    /** SSH timeout of one Grype run on the server, also of a database status read. */
    public static function grypeStepTimeout(Server $server): int
    {
        return ScannerCommands::grypeTimeout($server) + self::STEP_MARGIN;
    }

    /**
     * One scan or scan data change at a time per server (spec 4.1).
     */
    public static function serverLock(Server $server): Lock
    {
        return Cache::lock("image-scan:{$server->id}", self::lockTtl($server), Str::random(40));
    }

    /**
     * Takes the server lock. A deploy gate ($lockWaitSeconds > 0) that has to wait marks it with
     * `gateWaitingCacheKey()`, so background scans leave the lock to it. A background run ($lockWaitSeconds 0) tries
     * once and does not take the lock while a gate waits; it retries later.
     */
    public static function acquireServerLock(Lock $lock, Server $server, int $lockWaitSeconds): bool
    {
        if ($lockWaitSeconds <= 0) {
            return ! self::isGateWaiting($server) && (bool) $lock->get();
        }

        if ($lock->get()) {
            return true;
        }

        Cache::put(self::gateWaitingCacheKey($server), true, $lockWaitSeconds + 5);
        try {
            return (bool) $lock->block($lockWaitSeconds);
        } catch (LockTimeoutException) {
            return false;
        } finally {
            Cache::forget(self::gateWaitingCacheKey($server));
        }
    }

    public static function gateWaitingCacheKey(Server $server): string
    {
        return "image-scan:gate-waiting:{$server->id}";
    }

    /**
     * A deploy gate waits for the server lock.
     */
    public static function isGateWaiting(Server $server): bool
    {
        return Cache::has(self::gateWaitingCacheKey($server));
    }

    /**
     * The scan could not run because the server lock was busy and the caller retries later (see `$retryWhenBusy`).
     */
    public static function lockWasBusy(ImageScan $scan): bool
    {
        return ! $scan->exists && $scan->status === ImageScanStatus::Failed && $scan->error_code === ImageScanErrorCode::LockBusy;
    }

    public static function progressCacheKey(Model $resource): string
    {
        return "image-scan:progress:{$resource->getMorphClass()}:{$resource->getKey()}";
    }

    public static function lastErrorCacheKey(Model $resource): string
    {
        return "image-scan:last-error:{$resource->getMorphClass()}:{$resource->getKey()}";
    }

    /**
     * A base image reference that ImageRef accepts, else null.
     */
    private static function validBaseImageRef(?string $ref): ?string
    {
        if ($ref === null || mb_strlen($ref) > 512) {
            return null;
        }

        try {
            ImageRef::parse($ref);
        } catch (InvalidArgumentException) {
            return null;
        }

        return $ref;
    }

    /**
     * @param  array{server: string}  $context
     */
    private function scan(Server $server, Model $resource, string $imageRef, ?ApplicationDeploymentQueue $deployment, ResolvedImageScanPolicy $policy, array $context, ?string $baseImageRef = null, ?string $imageId = null): ImageScan
    {
        $commands = new ScannerCommands($server, $this->runId);
        $isBaseline = ! $this->resourceScans($resource)->where('status', ImageScanStatus::Completed)->exists();
        $image = null;

        try {
            $this->progress($resource, 'database');
            $databaseBuiltAt = $this->databaseBuiltAt($commands);
            $this->progress($resource, 'inspect');
            $image = $imageId === null ? $this->inspectOrPull($commands, $resource, $imageRef) : $this->inspectId($commands, $imageId);
            $this->progress($resource, 'sbom');
            [$sbom, $grype] = $this->sbomAndReport($commands, [$resource], $imageId ?? $imageRef, $image);

            return $this->complete($server, $resource, $imageRef, $deployment, $policy, $sbom, $this->report($grype), $image, $databaseBuiltAt, $isBaseline, $baseImageRef);
        } catch (ScanFailed $e) {
            $e->log($server, $imageRef);
            $errorContext = $e->errorContext($context);

            return $image === null
                ? $this->failBeforeRow($server, $resource, $imageRef, null, $e->errorCode, $errorContext)
                : $this->failAfterInspect($server, $resource, $imageRef, $deployment, $image, $e->errorCode, $errorContext);
        } catch (Throwable $e) {
            $failure = new ScanFailed(ImageScanErrorCode::Unknown, detail: $e::class.': '.$e->getMessage());
            $failure->log($server, $imageRef);
            $this->rememberError($resource, ImageScanErrorCode::Unknown, $failure->errorContext($context));

            throw $e;
        } finally {
            $this->forgetProgress($resource);
            instant_remote_process($commands->cleanup(), $server, throwError: false, timeout: self::TIMEOUT_DEFAULT);
        }
    }

    /**
     * @param  list<array{0: Model, 1: string, 2: ResolvedImageScanPolicy}>  $targets
     * @param  array{server: string}  $context
     * @return list<ImageScan>
     */
    private function scanShared(Server $server, string $imageId, array $targets, array $context): array
    {
        $commands = new ScannerCommands($server, $this->runId);
        $resources = array_map(fn (array $target): Model => $target[0], $targets);
        $isBaseline = array_map(fn (Model $resource): bool => ! $this->resourceScans($resource)->where('status', ImageScanStatus::Completed)->exists(), $resources);
        $image = null;

        try {
            $this->progressAll($resources, 'database');
            $databaseBuiltAt = $this->databaseBuiltAt($commands);
            $this->progressAll($resources, 'inspect');
            $image = $this->inspectId($commands, $imageId);
            $unchanged = $this->unchangedScans($server, $targets, $imageId, $databaseBuiltAt);
            if ($unchanged !== null) {
                return $unchanged;
            }
            $this->progressAll($resources, 'sbom');
            [$sbom, $grype] = $this->sbomAndReport($commands, $resources, $imageId, $image);
            $report = $this->report($grype);

            return array_map(
                fn (array $target, int $index) => $this->complete($server, $target[0], $target[1], null, $target[2], $sbom, $report, $image, $databaseBuiltAt, $isBaseline[$index]),
                $targets,
                array_keys($targets),
            );
        } catch (ScanFailed $e) {
            $e->log($server, $imageId);
            $errorContext = $e->errorContext($context);

            return array_map(fn (array $target) => $image === null
                ? $this->failBeforeRow($server, $target[0], $target[1], null, $e->errorCode, $errorContext)
                : $this->failAfterInspect($server, $target[0], $target[1], null, $image, $e->errorCode, $errorContext), $targets);
        } catch (Throwable $e) {
            $failure = new ScanFailed(ImageScanErrorCode::Unknown, detail: $e::class.': '.$e->getMessage());
            $failure->log($server, $imageId);
            foreach ($resources as $resource) {
                $this->rememberError($resource, ImageScanErrorCode::Unknown, $failure->errorContext($context));
            }

            throw $e;
        } finally {
            foreach ($resources as $resource) {
                $this->forgetProgress($resource);
            }
            instant_remote_process($commands->cleanup(), $server, throwError: false, timeout: self::TIMEOUT_DEFAULT);
        }
    }

    /**
     * The completed rows of the resources, marked as checked now, when Grype would give the same result: each row has
     * this image, its SBOM, and the database that the server has now. Null when one resource needs a scan.
     *
     * @param  list<array{0: Model, 1: string, 2: ResolvedImageScanPolicy}>  $targets
     * @return list<ImageScan>|null
     */
    private function unchangedScans(Server $server, array $targets, string $imageId, CarbonImmutable $databaseBuiltAt): ?array
    {
        $sbom = ImageSbom::query()->where('server_id', $server->id)->where('image_id', $imageId)->first();
        if ($sbom === null) {
            return null;
        }

        $scans = [];
        foreach ($targets as [$resource]) {
            $scan = $this->resourceScans($resource)->where('image_id', $imageId)->first();
            if ($scan === null
                || $scan->status !== ImageScanStatus::Completed
                || (int) $scan->server_id !== (int) $server->id
                || (int) $scan->image_sbom_id !== (int) $sbom->id
                || $scan->grype_db_built_at?->getTimestamp() !== $databaseBuiltAt->getTimestamp()) {
                return null;
            }
            $scans[] = $scan;
        }

        // Keeps the SBOM of a running image used, like a Grype run on it.
        $sbom->forceFill(['last_used_at' => now()])->save();

        return array_map(function (ImageScan $scan, array $target): ImageScan {
            [$resource, $imageRef] = $target;
            $scan->forceFill([
                ...$this->deploymentLink($resource, $scan, null),
                'image_ref' => mb_substr($imageRef, 0, 512),
                'is_baseline' => false,
                'scanned_at' => now(),
            ]);
            $scan->setRelation('resource', $resource);
            SecurityStatus::store($scan);
            $scan->save();
            Cache::forget(self::lastErrorCacheKey($resource));
            $this->forgetProgress($resource);
            $this->broadcast($resource, (string) $scan->uuid);

            return $scan;
        }, $scans, $targets);
    }

    /**
     * @return Builder<ImageScan>
     */
    private function resourceScans(Model $resource): Builder
    {
        return ImageScan::query()
            ->where('resource_type', $resource->getMorphClass())
            ->where('resource_id', $resource->getKey());
    }

    private function progress(Model $resource, string $stage): void
    {
        Cache::put(self::progressCacheKey($resource), [
            'run_id' => $this->runId,
            'stage' => $stage,
            'started_at' => $this->startedAt->toIso8601String(),
        ], $this->lockTtl);
        $this->broadcast($resource, $this->runId, final: false);
    }

    /**
     * @param  list<Model>  $resources
     */
    private function progressAll(array $resources, string $stage): void
    {
        foreach ($resources as $resource) {
            $this->progress($resource, $stage);
        }
    }

    /**
     * Updates a missing database, or one older than DB_UPDATE_AGE_DAYS at most once per hour. The daily rescan keeps it
     * new, but a server with fewer rescans updates it at the next scan. Grype refuses a database older than 5 days.
     */
    public static function databaseBuiltAt(ScannerCommands $commands): CarbonImmutable
    {
        $builtAt = self::databaseStatus($commands);

        if ($builtAt === null) {
            self::updateDatabase($commands);
            $builtAt = self::databaseStatus($commands) ?? throw new ScanFailed(ImageScanErrorCode::DbMissing, detail: 'no valid vulnerability database after the update');
        } elseif ($builtAt->lt(now()->subDays(self::DB_UPDATE_AGE_DAYS))
            && Cache::add("image-scan:db-update-tried:{$commands->server->id}", true, now()->addHour())) {
            // One try per hour, so a failing update does not hold the lock for each image of a rescan or each deployment.
            self::updateDatabase($commands);
            // A failed update keeps the old database, which is still good until DB_MAX_AGE_DAYS.
            $builtAt = self::databaseStatus($commands) ?? $builtAt;
            Cache::put(PrepareImageScannerJob::builtAtCacheKey($commands->server), $builtAt->toIso8601ZuluString(), now()->addDays(7));
        }

        if ($builtAt->lt(now()->subDays(self::DB_MAX_AGE_DAYS))) {
            throw new ScanFailed(ImageScanErrorCode::DbTooOld, ['n' => (int) floor($builtAt->diffInDays(now()))]);
        }

        return $builtAt;
    }

    private static function updateDatabase(ScannerCommands $commands): void
    {
        try {
            $update = $commands->dbUpdate();
        } catch (InvalidArgumentException) {
            return;
        }

        instant_remote_process($update, $commands->server, throwError: false, timeout: self::TIMEOUT_DB_UPDATE);
    }

    private static function databaseStatus(ScannerCommands $commands): ?CarbonImmutable
    {
        $result = self::runStep($commands->server, $commands->dbStatus(), 'db-status', self::grypeStepTimeout($commands->server));
        if (in_array($result['code'], self::EXIT_TIMEOUT, true)) {
            throw new ScanFailed(ImageScanErrorCode::Timeout, ['step' => 'db-status'], "step db-status exited with code {$result['code']} (timeout)");
        }

        $status = $result['code'] === 0 ? json_decode($result['payload'], true) : null;
        $built = is_array($status) && ($status['valid'] ?? false) === true ? ($status['built'] ?? null) : null;

        if (! is_string($built) || preg_match('/\A\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})\z/', $built) !== 1) {
            return null;
        }

        return CarbonImmutable::parse($built);
    }

    /**
     * Inspects the image. With $pullWhenMissing, an image that is not on the server and that Coolify does not build is
     * pulled first.
     *
     * @return array{id: string, hex: string, repo_digest: ?string, platform: string, size: int}
     */
    private function inspectOrPull(ScannerCommands $commands, Model $resource, string $imageRef): array
    {
        try {
            return $this->inspect($commands, $imageRef);
        } catch (ScanFailed $e) {
            if ($e->errorCode !== ImageScanErrorCode::ImageMissing || ! $this->pullWhenMissing || self::buildsImage($resource, $imageRef)) {
                throw $e;
            }
        }

        $this->progress($resource, 'pull');
        $result = self::runStep($commands->server, $commands->pull($imageRef), 'pull', self::TIMEOUT_PULL);
        if ($result['code'] !== 0) {
            throw new ScanFailed(in_array($result['code'], self::EXIT_TIMEOUT, true) ? ImageScanErrorCode::Timeout : ImageScanErrorCode::PullFailed, detail: "step pull exited with code {$result['code']}");
        }
        $this->progress($resource, 'inspect');

        return $this->inspect($commands, $imageRef);
    }

    /**
     * Inspects an image by its ID, not by a tag that can point to another image by now.
     *
     * @return array{id: string, hex: string, repo_digest: ?string, platform: string, size: int}
     */
    private function inspectId(ScannerCommands $commands, string $imageId): array
    {
        $image = $this->inspect($commands, $imageId);
        if ($image['id'] !== $imageId) {
            throw new ScanFailed(ImageScanErrorCode::ImageMissing);
        }

        return $image;
    }

    /**
     * @return array{id: string, hex: string, repo_digest: ?string, platform: string, size: int}
     */
    private function inspect(ScannerCommands $commands, string $imageRef): array
    {
        $result = self::runStep($commands->server, $commands->inspect($imageRef), 'inspect', self::TIMEOUT_DEFAULT);
        if ($result['code'] !== 0) {
            throw new ScanFailed(ImageScanErrorCode::ImageMissing, detail: "step inspect exited with code {$result['code']}");
        }

        $parts = explode('|', trim($result['payload']));
        if (count($parts) !== 4
            || preg_match('/\Asha256:([a-f0-9]{64})\z/', $parts[0], $id) !== 1
            || preg_match('#\A[a-z0-9]+/[a-z0-9_]+\z#', $parts[2]) !== 1
            || preg_match('/\A\d{1,18}\z/', $parts[3]) !== 1) {
            throw new ScanFailed(ImageScanErrorCode::Unknown, detail: 'unexpected docker image inspect output: '.ScanFailed::outputTail($result['payload']));
        }

        $repoDigest = Str::afterLast($parts[1], '@');

        return [
            'id' => $parts[0],
            'hex' => $id[1],
            'repo_digest' => str_contains($parts[1], '@') && ImageRef::isValidDigest($repoDigest) ? $repoDigest : null,
            'platform' => $parts[2],
            'size' => (int) $parts[3],
        ];
    }

    /**
     * `docker save` and the SBOM need image size × 2 + 1 GiB on the Docker root and on the scan directory.
     * Candidate scans from a registry use the same rule (Syft writes the layers to the scratch directory), and host scans
     * use it with the size of the copied package databases.
     *
     * @throws ScanFailed
     */
    public static function checkDiskSpace(ScannerCommands $commands, int $imageSize): void
    {
        $output = instant_remote_process($commands->diskFree(), $commands->server, throwError: false, timeout: self::TIMEOUT_DEFAULT);
        if (preg_match('/(\d+) +(\d+)\s*\z/', (string) $output, $free) !== 1) {
            throw new ScanFailed(ImageScanErrorCode::Unknown, detail: 'could not read the free disk space: '.ScanFailed::outputTail($output));
        }

        $needed = $imageSize * 2 + self::DISK_RESERVE_BYTES;
        if ((int) $free[1] < $needed || (int) $free[2] < $needed) {
            throw new ScanFailed(ImageScanErrorCode::DiskSpace, ['n' => (int) ceil($needed / self::DISK_RESERVE_BYTES)], "needed {$needed} bytes, free {$free[1]} and {$free[2]} bytes");
        }
    }

    /**
     * Reuses the SBOM of the image on this server. When its file is gone, Grype cannot mount it: the file is
     * created once more and the row is updated in place (scans of other resources keep their link).
     *
     * @param  list<Model>  $resources
     * @param  array{id: string, hex: string, repo_digest: ?string, platform: string, size: int}  $image
     * @return array{0: ImageSbom, 1: array{code: int, size: ?int, payload: string, exit_codes: array<string, int>, oom: list<string>}}
     */
    private function sbomAndReport(ScannerCommands $commands, array $resources, string $imageRef, array $image): array
    {
        $sbom = ImageSbom::query()->where('server_id', $commands->server->id)->where('image_id', $image['id'])->first();

        if ($sbom !== null) {
            $this->progressAll($resources, 'vulnerabilities');
            $grype = self::runStep($commands->server, $commands->grype($image['hex']), 'grype', self::grypeStepTimeout($commands->server));

            if ($grype['code'] !== self::EXIT_DOCKER_RUN) {
                $this->assertSucceeded($grype, 'grype');
                $sbom->forceFill(['last_used_at' => now()])->save();

                return [$sbom, $grype];
            }

            $this->progressAll($resources, 'sbom');
        }

        $sbom = $this->createSbom($commands, $imageRef, $image, $sbom);
        $this->progressAll($resources, 'vulnerabilities');
        $grype = self::runStep($commands->server, $commands->grype($image['hex']), 'grype', self::grypeStepTimeout($commands->server));
        $this->assertSucceeded($grype, 'grype');

        return [$sbom, $grype];
    }

    /**
     * @param  array{id: string, hex: string, repo_digest: ?string, platform: string, size: int}  $image
     */
    private function createSbom(ScannerCommands $commands, string $imageRef, array $image, ?ImageSbom $sbom): ImageSbom
    {
        self::checkDiskSpace($commands, $image['size']);

        $result = self::runStep($commands->server, $commands->sbomFromLocal($imageRef, $image['hex']), 'save', self::sbomStepTimeout($commands->server));
        // `docker save` has no memory limit: its 137 is always a timeout kill.
        $this->assertSucceeded($result, 'save');
        $this->assertSucceeded($result, 'sbom');

        $packages = self::runStep($commands->server, $commands->packages($image['hex']), 'packages', self::TIMEOUT_PACKAGES);
        $this->assertSucceeded($packages, 'packages');
        [$payload, $cut] = $this->readPayload($packages);
        $parsed = (new SyftPackageParser)->parse($payload);

        $values = [
            'platform' => $image['platform'],
            'packages' => array_map(fn (Package $package) => $package->toArray(), $parsed['packages']),
            'packages_truncated' => $parsed['truncated'] || $cut,
            'last_used_at' => now(),
        ];

        if ($sbom !== null) {
            $sbom->forceFill($values)->save();

            return $sbom;
        }

        return ImageSbom::query()->create([
            'server_id' => $commands->server->id,
            'image_id' => $image['id'],
            ...$values,
        ]);
    }

    /**
     * Findings of the Grype output, sorted by risk.
     *
     * @param  array{code: int, size: ?int, payload: string, exit_codes: array<string, int>, oom: list<string>}  $grype
     * @return array{findings: list<Finding>, eol: ?array{name: string, version: string}, truncated: bool}
     */
    private function report(array $grype): array
    {
        [$payload, $cut] = $this->readPayload($grype);
        $report = (new GrypeReportParser)->parse($payload);
        $findings = $report['findings'];
        usort($findings, fn (Finding $a, Finding $b) => ($b->risk ?? 0.0) <=> ($a->risk ?? 0.0));

        return ['findings' => $findings, 'eol' => $report['eol'], 'truncated' => $report['truncated'] || $cut];
    }

    /**
     * @param  array{findings: list<Finding>, eol: ?array{name: string, version: string}, truncated: bool}  $report
     * @param  array{id: string, hex: string, repo_digest: ?string, platform: string, size: int}  $image
     */
    private function complete(Server $server, Model $resource, string $imageRef, ?ApplicationDeploymentQueue $deployment, ResolvedImageScanPolicy $policy, ImageSbom $sbom, array $report, array $image, CarbonImmutable $databaseBuiltAt, bool $isBaseline, ?string $baseImageRef = null): ImageScan
    {
        $findings = $report['findings'];

        $buildsImage = self::buildsImage($resource, $imageRef);
        $existing = $this->resourceScans($resource)->where('image_id', $image['id'])->with('deploymentQueue:id,pull_request_id')->first();
        $summary = ResourceScans::summaryFor($findings, IgnoreMatcher::forResource($resource), $report['eol'], $report['truncated']);

        $scan = $this->upsert($resource, $image['id'], [
            'server_id' => $server->id,
            'image_sbom_id' => $sbom->id,
            'repo_digest' => $image['repo_digest'],
            'image_ref' => mb_substr($imageRef, 0, 512),
            ...$this->deploymentLink($resource, $existing, $deployment),
            ...($baseImageRef !== null ? ['base_image_ref' => $baseImageRef] : []),
            'status' => ImageScanStatus::Completed,
            'error_code' => null,
            'error_context' => null,
            'summary' => $summary,
            'findings' => array_map(fn (Finding $finding) => $finding->toArray(), $findings),
            'builds_image' => $buildsImage,
            'is_baseline' => $isBaseline,
            'grype_db_built_at' => $databaseBuiltAt,
            'scanned_at' => now(),
        ]);
        $scan->setRelation('resource', $resource);
        SecurityStatus::store($scan);
        $scan->save();

        Cache::forget(self::lastErrorCacheKey($resource));
        $this->forgetProgress($resource);
        $this->broadcast($resource, (string) $scan->uuid);

        return $scan;
    }

    /**
     * The deployment a scan row belongs to, which decides the current scans of an application (all images of one
     * deployment). A scan without a deployment (rescan, Scan now) joins the latest finished deployment of the
     * application, unless the row belongs to a newer deployment. A preview never takes over the row of the application.
     *
     * @return array{deployment_queue_id?: int}
     */
    private function deploymentLink(Model $resource, ?ImageScan $existing, ?ApplicationDeploymentQueue $deployment): array
    {
        $linked = $existing?->deployment_queue_id;
        $linkedToPreview = $linked !== null && (int) ($existing->deploymentQueue?->pull_request_id ?? 0) !== 0;

        if ($deployment !== null) {
            return (int) $deployment->pull_request_id !== 0 && $existing !== null && ! $linkedToPreview
                ? []
                : ['deployment_queue_id' => (int) $deployment->id];
        }

        if (! $resource instanceof Application || $linkedToPreview) {
            return [];
        }

        $latest = ApplicationDeploymentQueue::query()
            ->where('application_id', (string) $resource->getKey())
            ->where('pull_request_id', 0)
            ->where('status', ApplicationDeploymentStatus::FINISHED->value)
            ->max('id');

        return $latest === null || ($linked !== null && (int) $linked >= (int) $latest)
            ? []
            : ['deployment_queue_id' => (int) $latest];
    }

    /**
     * Creates or updates the row of (resource, image ID). A row that another run inserts at the same time is updated.
     *
     * @param  array<string, mixed>  $values
     */
    private function upsert(Model $resource, string $imageId, array $values): ImageScan
    {
        $scan = $this->firstOrCreateScan($resource, $imageId, $values) ?? throw new ScanFailed(ImageScanErrorCode::Unknown, detail: "could not save the scan row of image {$imageId}");

        if (! $scan->wasRecentlyCreated) {
            $scan->forceFill($values)->save();
        }

        return $scan;
    }

    /**
     * `firstOrCreate` catches a unique violation and reads the other row. Its savepoint can roll back that row inside
     * an outer transaction, so one more attempt is made before giving up.
     *
     * @param  array<string, mixed>  $values
     */
    private function firstOrCreateScan(Model $resource, string $imageId, array $values): ?ImageScan
    {
        $keys = [
            'resource_type' => $resource->getMorphClass(),
            'resource_id' => $resource->getKey(),
            'image_id' => $imageId,
        ];

        for ($attempt = 0; $attempt < 2; $attempt++) {
            try {
                return ImageScan::query()->firstOrCreate($keys, $values);
            } catch (UniqueConstraintViolationException) {
                continue;
            }
        }

        return null;
    }

    /**
     * Keeps an existing row of the image (and its results). Saves a Failed row only for an image without one.
     *
     * @param  array{id: string, hex: string, repo_digest: ?string, platform: string, size: int}  $image
     * @param  array<string, int|string>  $context
     */
    private function failAfterInspect(Server $server, Model $resource, string $imageRef, ?ApplicationDeploymentQueue $deployment, array $image, ImageScanErrorCode $code, array $context): ImageScan
    {
        $values = [
            'server_id' => $server->id,
            'repo_digest' => $image['repo_digest'],
            'image_ref' => mb_substr($imageRef, 0, 512),
            'deployment_queue_id' => $deployment?->id,
            'status' => ImageScanStatus::Failed,
            'error_code' => $code,
            'error_context' => $context,
            'builds_image' => self::buildsImage($resource, $imageRef),
        ];

        $scan = $this->firstOrCreateScan($resource, $image['id'], $values);

        if ($scan === null || ! $scan->wasRecentlyCreated) {
            return $this->failBeforeRow($server, $resource, $imageRef, $image['id'], $code, $context, $image['repo_digest']);
        }

        $scan->setRelation('resource', $resource);
        $this->rememberError($resource, $code, $context);
        $this->forgetProgress($resource);
        $this->broadcast($resource, (string) $scan->uuid);

        return $scan;
    }

    /**
     * @param  array<string, int|string>  $context
     */
    private function failBeforeRow(Server $server, Model $resource, string $imageRef, ?string $imageId, ImageScanErrorCode $code, array $context, ?string $repoDigest = null): ImageScan
    {
        $scan = $this->unsavedFailure($server, $resource, $imageRef, $imageId, $code, $context, $repoDigest);

        // Another run of the resource is scanning: its progress stays, and a busy lock is not its error.
        $otherRun = data_get(Cache::get(self::progressCacheKey($resource)), 'run_id');
        $otherRunActive = is_string($otherRun) && $otherRun !== $this->runId;
        if (! ($otherRunActive && $code === ImageScanErrorCode::LockBusy)) {
            $this->rememberError($resource, $code, $context);
        }
        $this->forgetProgress($resource);
        $this->broadcast($resource, $this->runId);

        return $scan;
    }

    /**
     * Removes the progress of the resource only when it is the progress of this run.
     */
    private function forgetProgress(Model $resource): void
    {
        if (data_get(Cache::get(self::progressCacheKey($resource)), 'run_id') === $this->runId) {
            Cache::forget(self::progressCacheKey($resource));
        }
    }

    /**
     * @param  array<string, int|string>  $context
     */
    private function unsavedFailure(Server $server, Model $resource, string $imageRef, ?string $imageId, ImageScanErrorCode $code, array $context, ?string $repoDigest = null): ImageScan
    {
        $scan = (new ImageScan)->forceFill([
            'server_id' => $server->id,
            'resource_type' => $resource->getMorphClass(),
            'resource_id' => $resource->getKey(),
            'image_id' => $imageId,
            'repo_digest' => $repoDigest,
            'image_ref' => mb_substr($imageRef, 0, 512),
            'status' => ImageScanStatus::Failed,
            'error_code' => $code,
            'error_context' => $context,
        ]);
        $scan->setRelation('resource', $resource);

        return $scan;
    }

    /**
     * @param  array<string, int|string>  $context
     */
    private function rememberError(Model $resource, ImageScanErrorCode $code, array $context): void
    {
        Cache::put(self::lastErrorCacheKey($resource), [
            'code' => $code->value,
            'context' => $context,
            'at' => now()->toIso8601String(),
        ], now()->addDays(self::LAST_ERROR_TTL_DAYS));
    }

    /**
     * Whether the team builds the image: Coolify builds the images of Dockerfile, Nixpacks, Railpack, and static apps,
     * and the Compose images of a service with `build` (see composeBuildsImage). Docker images of the team are built by
     * the team unless it says otherwise; Docker Hub official images are not. Other images are pulled.
     */
    public static function buildsImage(Model $resource, string $imageRef): bool
    {
        if (! $resource instanceof Application) {
            return false;
        }
        if ($resource->build_pack === 'dockercompose') {
            return self::composeBuildsImage($resource, $imageRef);
        }
        if ($resource->build_pack !== 'dockerimage') {
            return true;
        }

        $buildsByTeam = $resource->settings?->image_builds_by_team;
        if ($buildsByTeam !== null) {
            return (bool) $buildsByTeam;
        }

        try {
            return ! ImageRef::parse($imageRef)->isDockerOfficial();
        } catch (InvalidArgumentException) {
            return true;
        }
    }

    /**
     * A Compose image is built by Coolify when its name is `{app uuid}_{service}` (the name the parser gives a service
     * with `build` and no `image`), or when a service with `build` in the app's Compose file names the same image
     * (tag ignored). Every other image of the file is pulled.
     */
    private static function composeBuildsImage(Application $application, string $imageRef): bool
    {
        $name = self::imageName($imageRef);
        if (filled($application->uuid) && str_starts_with($name, strtolower($application->uuid).'_')) {
            return true;
        }

        try {
            $compose = parseDockerComposeYaml((string) ($application->docker_compose ?: $application->docker_compose_raw));
        } catch (ParseException) {
            return false;
        }

        foreach ((array) data_get($compose, 'services', []) as $service) {
            $image = data_get($service, 'image');
            if (data_get($service, 'build') !== null && is_string($image) && $image !== '' && self::imageName($image) === $name) {
                return true;
            }
        }

        return false;
    }

    /**
     * The image reference without tag and digest, lowercase.
     */
    public static function imageName(string $imageRef): string
    {
        $name = strtolower(trim(explode('@', $imageRef, 2)[0]));

        return (string) preg_replace('#:[^/]*$#', '', $name);
    }

    /**
     * Runs one command batch and reads the exit code of $step. No output or no marker means the batch did not run.
     *
     * @param  list<string>  $commands
     * @return array{code: int, size: ?int, payload: string, exit_codes: array<string, int>, oom: list<string>}
     */
    public static function runStep(Server $server, array $commands, string $step, int $timeout): array
    {
        $output = instant_remote_process($commands, $server, throwError: false, timeout: $timeout);
        $parsed = ScannerCommands::parseOutput($output);

        if ($output === null || trim($output) === '' || ! array_key_exists($step, $parsed['exit_codes'])) {
            throw new ScanFailed(ImageScanErrorCode::Unknown, detail: "step {$step} did not report an exit code (the command did not run or the SSH connection failed), output: ".ScanFailed::outputTail($output));
        }

        return [
            'code' => $parsed['exit_codes'][$step],
            'size' => $parsed['sizes'][$step] ?? null,
            'payload' => $parsed['payload'],
            'exit_codes' => $parsed['exit_codes'],
            'oom' => $parsed['oom'],
        ];
    }

    /**
     * Throws for a failed $step of the batch. Only Docker's own `OOMKilled` (the `coolify-scan-oom` line of the
     * memory-limited Syft and Grype containers) means out of memory; a 137 without it was killed by `timeout`.
     *
     * @param  array{code: int, size: ?int, payload: string, exit_codes: array<string, int>, oom: list<string>}  $result
     */
    public static function assertSucceeded(array $result, string $step): void
    {
        $code = $result['exit_codes'][$step] ?? null;
        if ($code !== 0 && $step !== 'save' && in_array($step, $result['oom'], true)) {
            throw new ScanFailed(ImageScanErrorCode::OutOfMemory, ['step' => $step], "step {$step} was killed because it ran out of memory");
        }
        if (in_array($code, self::EXIT_TIMEOUT, true)) {
            throw new ScanFailed(ImageScanErrorCode::Timeout, ['step' => $step], "step {$step} exited with code {$code} (timeout)");
        }
        if ($code !== 0) {
            $codes = json_encode($result['exit_codes']);

            throw new ScanFailed(ImageScanErrorCode::Unknown, detail: 'step '.$step.' exited with code '.($code ?? 'none').", all exit codes: {$codes}");
        }
    }

    /**
     * Output over the limit was cut by `head -c`: keep only the complete lines that were read.
     *
     * @param  array{code: int, size: ?int, payload: string, exit_codes: array<string, int>, oom: list<string>}  $result
     * @return array{0: string, 1: bool}
     */
    public static function readPayload(array $result): array
    {
        $payload = $result['payload'];
        $cut = ($result['size'] ?? 0) > ScannerCommands::OUTPUT_LIMIT || strlen($payload) > ScannerCommands::OUTPUT_LIMIT;

        if ($cut) {
            $payload = substr($payload, 0, ScannerCommands::OUTPUT_LIMIT);
            $lastNewline = strrpos($payload, "\n");
            $payload = $lastNewline === false ? '' : substr($payload, 0, $lastNewline);
        }

        return [$payload, $cut];
    }

    /**
     * @param  bool  $final  False for a progress update while the scan runs.
     */
    private function broadcast(Model $resource, string $scanUuid, bool $final = true): void
    {
        $teamId = method_exists($resource, 'team') ? $resource->team()?->id : null;

        ImageScanUpdated::dispatch($teamId, (string) $resource->getAttribute('uuid'), $scanUuid, $final);
    }
}
