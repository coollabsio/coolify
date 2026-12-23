<?php

namespace App\Services\ImageScan;

use App\Actions\ImageScan\ScanImage;
use App\Enums\AccessLevel;
use App\Enums\ImageScanErrorCode;
use App\Jobs\ScanResourceImagesJob;
use App\Models\Application;
use App\Models\ImageScan;
use App\Models\ImageScanIgnore;
use App\Models\Server;
use App\Models\Service;
use App\Models\User;
use App\Services\Access\AccessResolver;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The findings of the images a resource runs, for its Security page (Livewire\ImageScan\Vulnerabilities and the
 * Svelte component components/image-scan/Vulnerabilities.svelte): one row per finding of the current scans with its
 * fix state and ignore, the filters, the By package groups, the scan progress, and the exports. The scans, owners,
 * and rows are loaded once per instance; forget() and forgetRows() drop them after a change.
 *
 * @phpstan-type FindingRow array{key: string, scan: string, finding: Finding, state: string, ignore: ?ImageScanIgnore, image: string, owner: string, base: ?string, never_allowed: bool, package_never_allowed: bool}
 */
final class ResourceFindings
{
    public const SEVERITIES = ['critical', 'high', 'medium', 'low', 'unknown'];

    public const SEVERITY_RANK = ['critical' => 4, 'high' => 3, 'medium' => 2, 'low' => 1, 'unknown' => 0];

    public const VIEWS = ['package', 'cve'];

    public const EXPIRES = ['30', '90', 'never'];

    /** The fix states of the findings table: a fixed version exists (or an action fixes it), or none exists yet. */
    public const FIX_STATES = ['fixed' => 'Fix available upstream', 'no_fix' => 'No fix yet'];

    /** "Start scan" covers the wait in the queue and for the scan lock of the server; it does not get the scanner. */
    private const CHECKPOINTS = ['Start scan', 'Update database', 'Read image', 'Find vulnerabilities'];

    /** Progress stage of ScanImage => index in CHECKPOINTS. */
    private const STAGE_CHECKPOINT = [ScanResourceImagesJob::QUEUED_STAGE => 0, 'database' => 1, 'pull' => 2, 'inspect' => 2, 'sbom' => 2, 'vulnerabilities' => 3];

    /** @var Collection<int, Model>|null */
    private ?Collection $owners = null;

    /** @var Collection<int, ImageScan>|null */
    private ?Collection $scans = null;

    /** @var list<FindingRow>|null */
    private ?array $rows = null;

    /** @var array<string, RelevanceRules> */
    private array $relevanceRules = [];

    public function __construct(public readonly Model $resource) {}

    /**
     * Loads the resource only in the user's teams and checks that the user may see it (404 / 403).
     */
    public static function find(string $resourceType, string $resourceUuid, ?User $user): Model
    {
        abort_unless($user !== null, 403);

        $resource = ResourceScans::find($resourceType, $resourceUuid, $user->teams->pluck('id')->all());
        abort_unless($resource instanceof Model, 404);
        Gate::forUser($user)->authorize('view', $resource);

        return $resource;
    }

    /**
     * Drops the owners, scans, and rows (after an image update).
     */
    public function forget(): void
    {
        $this->owners = null;
        $this->scans = null;
        $this->rows = null;
    }

    /**
     * Drops the rows and relevance rules (after a new ignore).
     */
    public function forgetRows(): void
    {
        $this->rows = null;
        $this->relevanceRules = [];
    }

    /**
     * @return Collection<int, Model>
     */
    public function owners(): Collection
    {
        return $this->owners ??= ResourceScans::owners($this->resource);
    }

    /**
     * @return Collection<int, ImageScan>
     */
    public function currentScans(): Collection
    {
        return $this->scans ??= ResourceScans::current($this->resource, $this->owners());
    }

    public function rulesFor(Model $owner): RelevanceRules
    {
        return $this->relevanceRules[$owner->getMorphClass().':'.$owner->getKey()] ??= RelevanceRules::forResource($owner);
    }

    /**
     * The uuids whose ImageScanUpdated events concern this page: the resource and its owners.
     *
     * @return list<string>
     */
    public function eventUuids(): array
    {
        return $this->owners()
            ->map(fn (Model $owner): string => (string) $owner->getAttribute('uuid'))
            ->push((string) $this->resource->getAttribute('uuid'))
            ->unique()
            ->values()
            ->all();
    }

    /**
     * @return list<string>
     */
    public static function applicationImageRefs(Application $application): array
    {
        $ref = ResourceScans::currentImageRef($application);
        if ($ref !== null) {
            return [$ref];
        }

        return ResourceScans::currentFor($application, ['id', 'resource_type', 'resource_id', 'deployment_queue_id', 'image_ref', 'scanned_at'])
            ->pluck('image_ref')
            ->filter()
            ->unique()
            ->values()
            ->all();
    }

    /**
     * The findings of the owner's current scans that an ignore of $target would match.
     *
     * @return list<Finding>
     */
    public function ownerFindings(Model $owner, string $kind, string $target): array
    {
        $target = $kind === 'package' ? $target : mb_strtolower($target);
        $scans = $this->currentScans()->filter(fn (ImageScan $scan): bool => $scan->resource->is($owner));

        $matching = [];
        foreach ($scans as $scan) {
            foreach (ResourceScans::findings($scan) as $finding) {
                $matches = $kind === 'package'
                    ? $finding->package === $target
                    : in_array($target, array_map('mb_strtolower', [$finding->id, ...$finding->aliases]), true);

                if ($matches) {
                    $matching[] = $finding;
                }
            }
        }

        return $matching;
    }

    /**
     * A finding whose ignore must expire (spec 15.2): an exploit signal, and not a CPE-only OS match.
     */
    public static function hasExploitSignal(Finding $finding): bool
    {
        return SecurityRules::exploitSignal($finding) !== null && ! SecurityRules::isCpeOnlyOsMatch($finding);
    }

    /**
     * The scan progress of the first owner that is being scanned.
     *
     * @return array<string, mixed>|null
     */
    public function progress(): ?array
    {
        foreach ($this->owners() as $owner) {
            $progress = Cache::get(ScanImage::progressCacheKey($owner));
            if (is_array($progress)) {
                return $progress;
            }
        }

        return null;
    }

    /**
     * The checkpoint list of a running scan. ScanImage reports the stages database, inspect, sbom (Syft reads the
     * image), and vulnerabilities (Grype). The scanner images are ready before the first stage.
     *
     * @param  array<string, mixed>|null  $progress
     * @return list<array{title: string, status: string}>
     */
    public static function checkpoints(?array $progress): array
    {
        if ($progress === null) {
            return [];
        }

        $current = self::STAGE_CHECKPOINT[(string) ($progress['stage'] ?? '')] ?? 0;

        return array_map(fn (string $title, int $index): array => [
            'title' => $title,
            'status' => match (true) {
                $index < $current => 'success',
                $index === $current => 'running',
                default => 'pending',
            },
        ], self::CHECKPOINTS, array_keys(self::CHECKPOINTS));
    }

    /**
     * The last scan errors of the owners, as their fixed messages, with the error log for users who can update the resource.
     *
     * @return list<array{message: string, detail: ?string}>
     */
    public function errorMessages(bool $showDetail): array
    {
        $messages = [];
        foreach ($this->owners() as $owner) {
            $error = Cache::get(ScanImage::lastErrorCacheKey($owner));
            $code = is_array($error) ? ImageScanErrorCode::tryFrom((string) ($error['code'] ?? '')) : null;
            if ($code !== null) {
                $context = (array) ($error['context'] ?? []);
                $detail = $showDetail && is_string($context['detail'] ?? null) ? $context['detail'] : null;
                $messages[$code->message($context)."\n".$detail] = ['message' => $code->message($context), 'detail' => $detail];
            }
        }

        return array_values($messages);
    }

    /**
     * One row per finding of the current scans, with its fix state and the ignore that matches it. Built once.
     *
     * @return list<FindingRow>
     */
    public function findingRows(): array
    {
        if ($this->rows !== null) {
            return $this->rows;
        }

        $rows = [];
        foreach ($this->currentScans() as $scan) {
            $owner = $scan->resource;
            $rules = $this->rulesFor($owner);
            $classify = SecurityActions::fixStates($scan, $rules);
            $baseIds = self::baseIds($scan);

            foreach (ResourceScans::findings($scan) as $index => $finding) {
                $fromBase = $baseIds !== [] && collect([$finding->id, ...$finding->aliases])
                    ->contains(fn (string $id): bool => isset($baseIds[mb_strtolower($id)]));
                $rows[] = [
                    'key' => $scan->uuid.'-'.$index,
                    'scan' => (string) $scan->uuid,
                    'finding' => $finding,
                    'state' => $classify($finding)->value,
                    'ignore' => $rules->ignores->matches($finding),
                    'image' => (string) $scan->image_ref,
                    'owner' => (string) $owner->getAttribute('uuid'),
                    'base' => $fromBase ? (string) $scan->base_image_ref : null,
                ];
            }
        }

        // The ignore modal offers "Never" only when no finding the ignore would match has an exploit signal.
        $signalIds = [];
        $signalPackages = [];
        foreach ($rows as $row) {
            if (self::hasExploitSignal($row['finding'])) {
                foreach ([$row['finding']->id, ...$row['finding']->aliases] as $id) {
                    $signalIds[$row['owner']][mb_strtolower($id)] = true;
                }
                $signalPackages[$row['owner']][$row['finding']->package] = true;
            }
        }
        foreach ($rows as $index => $row) {
            $rows[$index]['never_allowed'] = ! isset($signalIds[$row['owner']][mb_strtolower($row['finding']->id)]);
            $rows[$index]['package_never_allowed'] = ! isset($signalPackages[$row['owner']][$row['finding']->package]);
        }

        return $this->rows = $rows;
    }

    /**
     * The IDs of the findings that the current base image of a Dockerfile build has too, from the last base check.
     *
     * @return array<string, true>
     */
    private static function baseIds(ImageScan $scan): array
    {
        $base = data_get($scan->candidates, 'base');
        if (blank($scan->base_image_ref) || ! is_array($base) || ($base['image'] ?? null) !== $scan->base_image_ref) {
            return [];
        }

        $ids = [];
        foreach ((array) ($base['attributable_ids'] ?? []) as $id) {
            if (is_string($id) && $id !== '') {
                $ids[mb_strtolower($id)] = true;
            }
        }

        return $ids;
    }

    /**
     * @param  list<FindingRow>  $rows
     * @param  list<string>  $severities
     * @param  list<string>  $images
     * @return list<FindingRow>
     */
    public static function filterRows(array $rows, array $severities, array $images, string $search): array
    {
        $search = mb_strtolower(trim($search));
        $severities = array_values(array_intersect($severities, self::SEVERITIES));

        return array_values(array_filter($rows, function (array $row) use ($search, $severities, $images): bool {
            $finding = $row['finding'];

            if ($severities !== [] && ! in_array(self::severityOf($finding), $severities, true)) {
                return false;
            }

            if ($images !== [] && ! in_array($row['image'], $images, true)) {
                return false;
            }

            if ($search === '') {
                return true;
            }

            $haystack = mb_strtolower(implode(' ', [$finding->id, ...$finding->aliases, $finding->package, $finding->version]));

            return str_contains($haystack, $search);
        }));
    }

    public static function severityOf(Finding $finding): string
    {
        $severity = strtolower($finding->severity);

        return in_array($severity, self::SEVERITIES, true) ? $severity : 'unknown';
    }

    /**
     * Rows of the By package view: one per package version of an image, worst first.
     *
     * @param  list<FindingRow>  $rows
     * @return list<array<string, mixed>>
     */
    public static function packageGroups(array $rows): array
    {
        $groups = [];
        foreach ($rows as $row) {
            $finding = $row['finding'];
            $key = md5($row['owner']."\0".$row['image']."\0".$finding->package."\0".$finding->version);
            $groups[$key] ??= [
                'key' => $key,
                'package' => $finding->package,
                'version' => $finding->version,
                'type' => $finding->type,
                'image' => $row['image'],
                'owner' => $row['owner'],
                'severity' => 'unknown',
                'kev' => false,
                'never_allowed' => $row['package_never_allowed'],
                'fixed' => [],
                'rows' => [],
            ];

            $group = &$groups[$key];
            $group['rows'][] = $row;
            $group['kev'] = $group['kev'] || $finding->kev;
            if (self::SEVERITY_RANK[self::severityOf($finding)] > self::SEVERITY_RANK[$group['severity']]) {
                $group['severity'] = self::severityOf($finding);
            }
            if ($finding->fixedIn !== null && $finding->fixedIn !== '') {
                $group['fixed'][] = $finding->fixedIn;
            }
            unset($group);
        }

        $groups = array_map(function (array $group): array {
            $fixed = array_values(array_unique($group['fixed']));
            usort($fixed, fn (string $a, string $b): int => version_compare($b, $a) ?: strnatcmp($b, $a));
            $group['fixed'] = $fixed[0] ?? null;
            $group['count'] = count($group['rows']);

            return $group;
        }, array_values($groups));

        usort($groups, fn (array $a, array $b): int => [$b['kev'], self::SEVERITY_RANK[$b['severity']], $b['count'], $a['package']]
            <=> [$a['kev'], self::SEVERITY_RANK[$a['severity']], $a['count'], $b['package']]);

        return $groups;
    }

    /**
     * @param  list<FindingRow>  $rows
     * @return list<FindingRow>
     */
    public static function sortRows(array $rows): array
    {
        usort($rows, fn (array $a, array $b): int => [$b['finding']->kev, self::SEVERITY_RANK[self::severityOf($b['finding'])], $b['finding']->risk ?? 0.0]
            <=> [$a['finding']->kev, self::SEVERITY_RANK[self::severityOf($a['finding'])], $a['finding']->risk ?? 0.0]);

        return $rows;
    }

    /**
     * The findings that the list shows on all its pages: the ignored ones, or the fix state, with the filters, worst
     * first. The By package view groups these rows.
     *
     * @param  list<string>  $severities
     * @param  list<string>  $images
     * @return list<FindingRow>
     */
    public function shownRows(string $fixState, bool $showIgnored, array $severities, array $images, string $search): array
    {
        $rows = array_values(array_filter($this->findingRows(), fn (array $row): bool => $showIgnored
            ? $row['ignore'] !== null
            : $row['ignore'] === null && $row['state'] === $fixState));

        return self::sortRows(self::filterRows($rows, $severities, $images, $search));
    }

    /**
     * The state of the Security page before results: instance off, server off, or app scan off (null when on), with
     * the scan server and what the user may do.
     *
     * @return array{offState: ?string, serverName: string, serverUrl: ?string, canUpdate: bool}
     */
    public function base(User $user): array
    {
        $server = ImageScanPolicyResolver::for($this->resource)->scanServer;

        return [
            'offState' => ImageScanPolicyResolver::offState($this->resource, $server),
            'serverName' => (string) ($server?->name ?? 'this server'),
            'serverUrl' => $server instanceof Server && $user->can('update', $server)
                ? route('server.security.vulnerabilities', ['server_uuid' => $server->uuid])
                : null,
            'canUpdate' => $user->can('update', $this->resource),
        ];
    }

    /**
     * Everything the Security page shows when scanning is on: the main card, the progress, the errors, the counts, and
     * the rows of the findings list on all pages (package groups in the By package view).
     *
     * @param  list<string>  $severities
     * @param  list<string>  $images
     * @return array<string, mixed>
     */
    public function results(User $user, bool $canUpdate, string $fixState, bool $showIgnored, array $severities, array $images, string $search, string $view): array
    {
        $resource = $this->resource;
        $owners = $this->owners();
        $scans = $this->currentScans();
        $allRows = $this->findingRows();
        $activeRows = array_values(array_filter($allRows, fn (array $row): bool => $row['ignore'] === null));

        $stateCounts = array_fill_keys(array_keys(self::FIX_STATES), 0);
        foreach (self::filterRows($activeRows, $severities, $images, $search) as $row) {
            $stateCounts[$row['state']]++;
        }

        $listRows = $this->shownRows($fixState, $showIgnored, $severities, $images, $search);
        $grouped = ! $showIgnored && $view === 'package';

        $progress = $this->progress();
        // One status per image, with the relevance rules of the findings table, shared by the resource status and the rows.
        $imageStatuses = $scans->mapWithKeys(fn (ImageScan $scan): array => [(string) $scan->uuid => SecurityStatus::forScan($scan, $this->rulesFor($scan->resource))])->all();
        $security = $scans->isEmpty() ? null : SecurityStatus::forResource($resource, $scans, $imageStatuses);
        $checkedAt = $security?->checkedAt ?? $scans->max('scanned_at');
        $imageOptions = $scans->pluck('image_ref')->map(fn ($ref) => (string) $ref)->unique()->values()->all();

        return [
            'scans' => $scans,
            'progress' => $progress,
            'checkpoints' => self::checkpoints($progress),
            'errorMessages' => $this->errorMessages($canUpdate),
            'card' => $security === null ? null : SecurityCard::for($resource, $security, $owners, $scans, $user, $imageStatuses, fn (Model $owner): RelevanceRules => $this->rulesFor($owner)),
            'isApplication' => $resource instanceof Application,
            'checkedAt' => $checkedAt === null ? null : Carbon::instance($checkedAt),
            'truncated' => $scans->contains(fn (ImageScan $scan): bool => (bool) data_get($scan->summary, 'truncated', false)),
            'findingCount' => count($activeRows),
            'stateCounts' => $stateCounts,
            'fixStates' => self::FIX_STATES,
            'ignoredCount' => count($allRows) - count($activeRows),
            'shownCount' => count($listRows),
            'listItems' => $grouped ? self::packageGroups($listRows) : $listRows,
            'groupedFindingCount' => $grouped ? count($listRows) : null,
            'imageOptions' => count($imageOptions) > 1 ? $imageOptions : [],
            'showsImage' => count($imageOptions) > 1,
            'isService' => $resource instanceof Service,
            'canIgnoreForTeam' => $canUpdate && app(AccessResolver::class)->allowsTeamWide($user, AccessLevel::Write, (int) $resource->team()?->id),
            'hasFilters' => $severities !== [] || $images !== [] || trim($search) !== '',
            'severityOptions' => self::SEVERITIES,
        ];
    }

    /**
     * The shown findings as text for the clipboard: a Markdown table or the IDs.
     *
     * @param  list<FindingRow>  $rows
     */
    public function copyText(string $format, array $rows, string $fixState, bool $showIgnored): string
    {
        if ($format === 'ids') {
            return FindingsExport::ids($rows);
        }

        $count = trans_choice('{1} 1 finding|[2,*] :count findings', count($rows), ['count' => number_format(count($rows))]);
        $scope = $showIgnored ? 'ignored' : self::FIX_STATES[$fixState];
        $title = 'Vulnerabilities of '.$this->resource->getAttribute('name')." ({$count}, {$scope})";

        return FindingsExport::markdown($title, $rows, $this->currentScans()->pluck('image_ref')->unique()->count() > 1, $showIgnored);
    }

    /**
     * The shown findings as a CSV or JSON download.
     *
     * @param  list<FindingRow>  $rows
     */
    public function download(string $format, array $rows, string $resourceType): StreamedResponse
    {
        $resource = $this->resource;
        $content = $format === 'csv'
            ? FindingsExport::csv($rows, self::FIX_STATES)
            : FindingsExport::json([
                'type' => $resourceType,
                'name' => (string) $resource->getAttribute('name'),
                'uuid' => (string) $resource->getAttribute('uuid'),
            ], $rows, self::FIX_STATES);
        $name = (Str::slug((string) $resource->getAttribute('name')) ?: 'resource').'-vulnerabilities-'.now()->toDateString().'.'.$format;

        return response()->streamDownload(function () use ($content): void {
            echo $content;
        }, $name, ['Content-Type' => $format === 'csv' ? 'text/csv; charset=UTF-8' : 'application/json']);
    }
}
