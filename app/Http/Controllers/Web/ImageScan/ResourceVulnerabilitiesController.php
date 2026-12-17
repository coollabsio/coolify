<?php

namespace App\Http\Controllers\Web\ImageScan;

use App\Actions\ImageScan\IgnoreImageScanFinding;
use App\Actions\ImageScan\RebuildRunningCommit;
use App\Actions\ImageScan\RemoveComposeImageOverride;
use App\Actions\ImageScan\StartResourceImageScan;
use App\Actions\ImageScan\UpdateImageFromSecurityCard;
use App\Http\Controllers\Controller;
use App\Models\ImageScanIgnore;
use App\Services\ImageScan\ResourceFindings;
use App\Services\ImageScan\ResourcePackages;
use App\Services\ImageScan\ResourceScans;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * JSON endpoints of the Svelte versions of the Security page sections of a resource (Livewire\ImageScan\Vulnerabilities
 * and Livewire\ImageScan\Packages): components/image-scan/Vulnerabilities.svelte and Packages.svelte. Like the
 * Livewire components, every request loads the resource only in the user's teams and authorizes `view`
 * (ResourceFindings::find); each mutation authorizes `update` (`deploy` for a rebuild) in its action, and a team-wide
 * ignore needs team-wide write. The routes have no team-owned route parameter, so SwitchToResourceTeam never switches
 * the session team for them.
 *
 * The list state (filters, view, page) is in the query, like the public properties of the Livewire component.
 * Mutations answer `{toasts: [[type, title|null, description]]}` (components/server/api.ts ServerToast), a failed
 * validation 422 `{errors}`.
 */
class ResourceVulnerabilitiesController extends Controller
{
    /** The Livewire render() of Vulnerabilities as JSON, for the list state of the query. */
    public function show(Request $request, string $resource_type, string $resource_uuid): JsonResponse
    {
        $findings = $this->findings($request, $resource_type, $resource_uuid);
        $user = $request->user();
        $base = $findings->base($user);
        $base['serverUrl'] = self::relative($base['serverUrl']);
        $state = $this->listState($request);

        $data = [
            ...$base,
            'eventUuids' => $findings->eventUuids(),
            'state' => $state,
        ];
        if ($base['offState'] !== null) {
            return response()->json($data);
        }

        $results = $findings->results($user, $base['canUpdate'], $state['fixState'], $state['showIgnored'], $state['severities'], $state['images'], $state['search'], $state['view']);
        $items = $results['listItems'];
        $lastPage = max(1, (int) ceil(count($items) / $state['perPage']));
        $page = max(1, min($state['page'], $lastPage));
        $pageItems = array_slice($items, ($page - 1) * $state['perPage'], $state['perPage']);
        $grouped = $results['groupedFindingCount'] !== null;
        $checkedAt = $results['checkedAt'];
        $card = $results['card'];

        return response()->json([
            ...$data,
            'state' => [...$state, 'page' => $page],
            'hasScans' => $results['scans']->isNotEmpty(),
            'progress' => $results['progress'] !== null,
            'checkpoints' => $results['checkpoints'],
            'errorMessages' => $results['errorMessages'],
            'card' => $card === null ? null : [...$card, 'rows' => array_map($this->cardRow(...), $card['rows'])],
            'isApplication' => $results['isApplication'],
            'checkedAt' => $checkedAt === null ? null : ['human' => $checkedAt->diffForHumans(), 'title' => $checkedAt->toDayDateTimeString()],
            'truncated' => $results['truncated'],
            'findingCount' => $results['findingCount'],
            'stateCounts' => $results['stateCounts'],
            'fixStates' => $results['fixStates'],
            'ignoredCount' => $results['ignoredCount'],
            'shownCount' => $results['shownCount'],
            'grouped' => $grouped,
            'items' => $grouped ? array_map($this->group(...), $pageItems) : array_map($this->row(...), $pageItems),
            'pagination' => [
                'from' => $pageItems === [] ? 0 : ($page - 1) * $state['perPage'] + 1,
                'to' => $pageItems === [] ? 0 : ($page - 1) * $state['perPage'] + count($pageItems),
                'total' => count($items),
                'currentPage' => $page,
                'lastPage' => $lastPage,
            ],
            'groupedFindingCount' => $results['groupedFindingCount'],
            'imageOptions' => $results['imageOptions'],
            'showsImage' => $results['showsImage'],
            'isService' => $results['isService'],
            'canIgnoreForTeam' => $results['canIgnoreForTeam'],
            'hasFilters' => $results['hasFilters'],
            'severityOptions' => $results['severityOptions'],
            'urls' => $this->urls($resource_type, $resource_uuid),
        ]);
    }

    /** copyList() (`format=markdown|ids`, JSON `{text}`) and downloadList() (`format=csv|json`) of the shown rows. */
    public function export(Request $request, string $resource_type, string $resource_uuid): JsonResponse|StreamedResponse
    {
        $format = (string) $request->query('format');
        abort_unless(in_array($format, ['markdown', 'ids', 'csv', 'json'], true), 404);
        $findings = $this->findings($request, $resource_type, $resource_uuid);
        abort_if($findings->base($request->user())['offState'] !== null, 404);

        $state = $this->listState($request);
        $rows = $findings->shownRows($state['fixState'], $state['showIgnored'], $state['severities'], $state['images'], $state['search']);

        if (in_array($format, ['markdown', 'ids'], true)) {
            return response()->json(['text' => $findings->copyText($format, $rows, $state['fixState'], $state['showIgnored'])]);
        }

        return $findings->download($format, $rows, $resource_type);
    }

    public function scan(Request $request, string $resource_type, string $resource_uuid): JsonResponse
    {
        $findings = $this->findings($request, $resource_type, $resource_uuid);

        return $this->toasts(StartResourceImageScan::run($findings, $request->user()));
    }

    public function updateImage(Request $request, string $resource_type, string $resource_uuid): JsonResponse
    {
        $findings = $this->findings($request, $resource_type, $resource_uuid);
        $input = $request->validate([
            'candidateRef' => ['required', 'string', 'max:2048'],
            'ownerUuid' => ['nullable', 'string', 'max:255'],
        ]);

        return $this->toasts(UpdateImageFromSecurityCard::run($findings, $input['candidateRef'], $input['ownerUuid'] ?? null, $request->user()));
    }

    public function updateImages(Request $request, string $resource_type, string $resource_uuid): JsonResponse
    {
        $findings = $this->findings($request, $resource_type, $resource_uuid);
        $input = $request->validate(['actionKey' => ['required', 'string', 'max:2048']]);

        return $this->toasts(UpdateImageFromSecurityCard::make()->handleMerged($findings, $input['actionKey'], $request->user()));
    }

    public function rebuild(Request $request, string $resource_type, string $resource_uuid): JsonResponse
    {
        $findings = $this->findings($request, $resource_type, $resource_uuid);

        return $this->toasts(RebuildRunningCommit::run($findings->resource, $request->user()));
    }

    public function removeOverride(Request $request, string $resource_type, string $resource_uuid): JsonResponse
    {
        $findings = $this->findings($request, $resource_type, $resource_uuid);
        $input = $request->validate(['service' => ['required', 'string', 'max:255']]);

        $toast = RemoveComposeImageOverride::run($findings->resource, $input['service'], $request->user());

        return $this->toasts($toast ?? []);
    }

    /** ignore() of the ignore modal. A validation error answers 422 with the errors; the modal stays open. */
    public function ignore(Request $request, string $resource_type, string $resource_uuid): JsonResponse
    {
        $findings = $this->findings($request, $resource_type, $resource_uuid);
        $input = $request->validate([
            'target' => ['required', 'string', 'max:1024'],
            'kind' => ['required', 'string'],
            'scope' => ['required', 'string'],
            'expires' => ['required', 'string'],
            'reason' => ['present', 'nullable', 'string'],
            'owner' => ['nullable', 'string', 'max:255'],
        ]);

        try {
            IgnoreImageScanFinding::run($findings, $input['target'], $input['kind'], $input['scope'], $input['expires'], (string) ($input['reason'] ?? ''), $input['owner'] ?? null, $request->user());
        } catch (ValidationException $e) {
            return response()->json(['message' => $e->validator->errors()->first(), 'errors' => $e->errors()], 422);
        }

        return $this->toasts(['success', 'Ignored']);
    }

    /** The Livewire Packages render() as JSON. */
    public function packages(Request $request, string $resource_type, string $resource_uuid): JsonResponse
    {
        $findings = $this->findings($request, $resource_type, $resource_uuid);
        $input = Validator::make($request->query(), [
            'search' => ['nullable', 'string', 'max:255'],
            'types' => ['nullable', 'array'],
            'types.*' => ['string', 'max:255'],
            'images' => ['nullable', 'array'],
            'images.*' => ['string', 'max:2048'],
            'perPage' => ['nullable', 'integer'],
            'page' => ['nullable', 'integer'],
        ])->validate();

        $list = ResourcePackages::for($findings->resource, $resource_type, (string) ($input['search'] ?? ''), array_values($input['types'] ?? []), array_values($input['images'] ?? []));
        $filtered = $list['filtered'];
        $perPage = max(1, min(100, (int) ($input['perPage'] ?? 10)));
        $lastPage = max(1, (int) ceil($filtered->count() / $perPage));
        $page = max(1, min((int) ($input['page'] ?? 1), $lastPage));
        $pageItems = $filtered->forPage($page, $perPage)->values();

        return response()->json([
            'hasScans' => $list['scans']->isNotEmpty(),
            'eventUuids' => $findings->eventUuids(),
            'total' => $list['total'],
            'items' => $pageItems,
            'pagination' => [
                'from' => $pageItems->isEmpty() ? 0 : ($page - 1) * $perPage + 1,
                'to' => $pageItems->isEmpty() ? 0 : ($page - 1) * $perPage + $pageItems->count(),
                'total' => $filtered->count(),
                'currentPage' => $page,
                'lastPage' => $lastPage,
            ],
            'images' => $list['images'],
            'typeOptions' => $list['typeOptions'],
            'imageOptions' => $list['imageOptions'],
            'showsImage' => $list['showsImage'],
            'truncated' => $list['truncated'],
            'downloads' => array_map(fn (array $download): array => [...$download, 'cyclonedx' => self::relative($download['cyclonedx']), 'spdx' => self::relative($download['spdx'])], $list['downloads']),
        ]);
    }

    /** The path and query of an absolute URL of this app (the client uses relative URLs). */
    private static function relative(?string $url): ?string
    {
        if ($url === null) {
            return null;
        }
        $query = parse_url($url, PHP_URL_QUERY);

        return (parse_url($url, PHP_URL_PATH) ?: '/').($query ? '?'.$query : '');
    }

    private function findings(Request $request, string $resourceType, string $resourceUuid): ResourceFindings
    {
        abort_unless(in_array($resourceType, ResourceScans::RESOURCE_TYPES, true), 404);

        return new ResourceFindings(ResourceFindings::find($resourceType, $resourceUuid, $request->user()));
    }

    /**
     * The public properties of the Livewire component, from the query, normalized like the component does.
     *
     * @return array{fixState: string, showIgnored: bool, severities: list<string>, images: list<string>, view: string, search: string, perPage: int, page: int}
     */
    private function listState(Request $request): array
    {
        $input = Validator::make($request->query(), [
            'fixState' => ['nullable', 'string'],
            'showIgnored' => ['nullable', 'boolean'],
            'severities' => ['nullable', 'array'],
            'severities.*' => ['string'],
            'images' => ['nullable', 'array'],
            'images.*' => ['string', 'max:2048'],
            'view' => ['nullable', 'string'],
            'search' => ['nullable', 'string', 'max:255'],
            'perPage' => ['nullable', 'integer'],
            'page' => ['nullable', 'integer'],
        ])->validate();

        $fixState = (string) ($input['fixState'] ?? 'fixed');
        $view = (string) ($input['view'] ?? 'package');

        return [
            'fixState' => array_key_exists($fixState, ResourceFindings::FIX_STATES) ? $fixState : 'fixed',
            'showIgnored' => (bool) ($input['showIgnored'] ?? false),
            'severities' => array_values(array_unique(array_intersect($input['severities'] ?? [], ResourceFindings::SEVERITIES))),
            'images' => array_values(array_unique($input['images'] ?? [])),
            'view' => in_array($view, ResourceFindings::VIEWS, true) ? $view : 'package',
            'search' => (string) ($input['search'] ?? ''),
            'perPage' => max(1, min(100, (int) ($input['perPage'] ?? 10))),
            'page' => max(1, (int) ($input['page'] ?? 1)),
        ];
    }

    /**
     * @return array<string, string>
     */
    private function urls(string $resourceType, string $resourceUuid): array
    {
        $parameters = ['resource_type' => $resourceType, 'resource_uuid' => $resourceUuid];

        return collect(['show', 'export', 'scan', 'ignore', 'updateImage', 'updateImages', 'rebuild', 'removeOverride'])
            ->mapWithKeys(fn (string $name): array => [$name => route('image-scan.vulnerabilities.'.$name, $parameters, absolute: false)])
            ->all();
    }

    /**
     * A row of the main card without the Livewire submit expression (the `call` of a button carries it as data).
     *
     * @param  array<string, mixed>  $row
     * @return array<string, mixed>
     */
    private function cardRow(array $row): array
    {
        $action = fn (?array $action): ?array => $action === null ? null : [
            ...$action,
            'button' => $action['button'] === null ? null : collect($action['button'])->except('submit')->all(),
        ];

        return [
            ...$row,
            'primary' => $action($row['primary']),
            'others' => array_map($action, $row['others']),
        ];
    }

    /**
     * A finding row of the list (partials/finding-row.blade.php).
     *
     * @param  array<string, mixed>  $row
     * @return array<string, mixed>
     */
    private function row(array $row): array
    {
        $finding = $row['finding'];
        /** @var ImageScanIgnore|null $ignore */
        $ignore = $row['ignore'];
        $aliases = array_values(array_filter($finding->aliases, fn (string $alias): bool => $alias !== $finding->id && ResourceScans::isAdvisoryId($alias)));

        return [
            'key' => $row['key'],
            'id' => $finding->id,
            'url' => ResourceScans::advisoryUrl($finding->id),
            'aliases' => array_map(fn (string $alias): array => ['id' => $alias, 'url' => ResourceScans::advisoryUrl($alias)], $aliases),
            'likelihood' => ResourceScans::exploitLikelihood($finding->epss),
            'summary' => $finding->summary,
            'package' => $finding->package,
            'version' => $finding->version,
            'fixedIn' => $finding->fixedIn,
            'severity' => strtolower($finding->severity),
            'kev' => $finding->kev,
            'image' => $row['image'],
            'owner' => $row['owner'],
            'base' => $row['base'] ?? null,
            'neverAllowed' => $row['never_allowed'] ?? true,
            'ignore' => $ignore === null ? null : [
                'reason' => $ignore->reason,
                'expires' => $ignore->expires_at?->toFormattedDateString(),
            ],
        ];
    }

    /**
     * A package group of the By package view.
     *
     * @param  array<string, mixed>  $group
     * @return array<string, mixed>
     */
    private function group(array $group): array
    {
        return [
            'key' => $group['key'],
            'package' => $group['package'],
            'version' => $group['version'],
            'fixed' => $group['fixed'],
            'image' => $group['image'],
            'owner' => $group['owner'],
            'severity' => $group['severity'],
            'kev' => $group['kev'],
            'neverAllowed' => $group['never_allowed'],
            'count' => $group['count'],
            'rows' => array_map($this->row(...), $group['rows']),
        ];
    }

    /**
     * The arguments of a Livewire dispatch (type, message) or (type, title, message) as ServerToast tuples.
     *
     * @param  array<int, string>  $dispatch
     */
    private function toasts(array $dispatch): JsonResponse
    {
        if ($dispatch === []) {
            return response()->json(['toasts' => []]);
        }
        $type = $dispatch[0];
        $toast = count($dispatch) >= 3 ? [$type, e($dispatch[1]), e($dispatch[2])] : [$type, null, e($dispatch[1])];

        return response()->json(['toasts' => [$toast]]);
    }
}
