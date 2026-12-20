<?php

namespace App\Http\Controllers\Web\Resource;

use App\Actions\Docker\ListLogContainers;
use App\Actions\Docker\ReadContainerLogs;
use App\Actions\Docker\ReadMergedContainerLogs;
use App\Actions\Shared\SaveLogTimestamps;
use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\Server;
use App\Models\Service;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\ContainerLogArchive;
use App\Support\RuntimeLogTargets;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the runtime logs page of applications, databases, and services
 * (Livewire Project\Shared\Logs with one Project\Shared\GetLogs for the selected stream).
 *
 * The page renders the resource layout; the containers and the log reads come from the JSON endpoints under
 * resources/logs/{type}/{uuid}, not under the project route: SwitchToResourceTeam must not switch the session team
 * on each stream poll. Like the mounted Livewire components, those endpoints look the resource up in the teams of
 * the user, need `view` for the container list, and need `update` for every read (logs can hold secrets).
 */
class ResourceLogsController extends Controller
{
    /** @var array<string, list<string>> The container names of ListLogContainers per server uuid. */
    private array $listedContainerNames = [];

    public function show(Request $request): Response
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $resource = $resolved->resource;
        $this->authorize('view', $resource);
        $routeName = (string) $request->route()?->getName();
        $layoutParameters = ['type' => $resolved->type, 'uuid' => $resource->uuid];

        return Inertia::render('Resource/Logs', [
            'title' => Str::limit((string) $resource->name, 10).' > Logs | Coolify',
            'resource' => ResourceConfigurationController::resourceProp($resolved),
            'layout' => fn () => ResourceLayout::props($resolved, $request, $routeName),
            'navContext' => [['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => $resource->name]],
            'breadcrumbs' => fn () => ResourceLayout::breadcrumbs($resolved),
            // GetLogs::canReadLogs(): the coolify.json read-only lock does not hide logs.
            'canReadLogs' => ManagedResources::canUpdateIgnoringFile($request->user(), $resource),
            'canExportRawLogs' => ReadContainerLogs::canExportRaw($request->user(), $resource),
            // GetLogs::mount(): the page passes no service application or database, so a service reads its own column.
            'timestamps' => (bool) ($resource instanceof Application ? $resource->settings?->is_include_timestamps : data_get($resource, 'is_include_timestamps')),
            'maxLines' => ReadContainerLogs::MAX_LOG_LINES,
            // The #[Url] properties of Logs.
            'selection' => [
                'deployment' => (string) $request->query('pull_request_id', '0'),
                'service' => (string) $request->query('service', ''),
                'archive' => (string) $request->query('archive', ''),
            ],
            'urls' => [
                'targets' => route('resource.logs.targets', $layoutParameters, absolute: false),
                'logs' => route('resource.logs.read', $layoutParameters, absolute: false),
                'copy' => route('resource.logs.copy', $layoutParameters, absolute: false),
                'download' => route('resource.logs.download', $layoutParameters, absolute: false),
                'timestamps' => route('resource.logs.timestamps', $layoutParameters, absolute: false),
            ],
        ]);
    }

    /**
     * Logs::loadAllContainers() and syncLogSelection(): the containers of every server of the resource, grouped into
     * deployments and services (RuntimeLogTargets), for the selection in the request.
     */
    public function targets(Request $request, string $type, string $uuid): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());
        $resource = $resolved->resource;
        $this->authorize('view', $resource);
        $request->validate([
            'deployment' => ['nullable', 'string', 'max:255'],
            'service' => ['nullable', 'string', 'max:255'],
            'archive' => ['nullable', 'string', 'max:512'],
        ]);

        $servers = $this->servers($resource);
        $serverContainers = [];
        $serverErrors = [];
        $archives = [];
        foreach ($servers as $server) {
            $result = ListLogContainers::run($server, $resource);
            $serverContainers[$server->id] = $result['containers'];
            if ($result['error'] !== null) {
                $serverErrors[$server->id] = $result['error'];
            }
            $archives = [...$archives, ...ContainerLogArchive::listForServer($server, (string) $resource->uuid, $result['containers'])];
        }
        usort($archives, fn (array $left, array $right): int => $right['modifiedAt'] <=> $left['modifiedAt']);

        $payload = $servers
            ->filter(fn (Server $server): bool => count($serverContainers[$server->id] ?? []) > 0)
            ->map(fn (Server $server): array => [
                'uuid' => (string) $server->uuid,
                'name' => (string) $server->name,
                'containers' => array_values($serverContainers[$server->id] ?? []),
            ])
            ->values()
            ->all();
        $targets = RuntimeLogTargets::select(
            $payload,
            (string) $request->input('deployment', '0'),
            (string) $request->input('service', ''),
            $resolved->type === 'application',
        );
        $primary = $targets['sources'][0] ?? null;
        $selectedServer = is_array($primary) ? $servers->firstWhere('uuid', $primary['server']) : null;
        // Logs::loadAllContainers() and render(): the Sentinel archives of removed containers.
        $hasContainers = $targets['sources'] !== [];
        $selectedArchive = ContainerLogArchive::select($archives, (string) $request->input('archive', ''), $hasContainers);
        $archiveServer = $selectedArchive ? $servers->firstWhere('uuid', $selectedArchive['server']) : null;

        return response()->json([
            'hasServers' => $servers->isNotEmpty(),
            'hasFunctionalServers' => $servers->contains(fn (Server $server): bool => $server->isFunctional()),
            'totalContainers' => collect($serverContainers)->flatten(1)->count(),
            'serverNotices' => $servers
                ->map(fn (Server $server): ?array => match (true) {
                    ! $server->isFunctional() => ['type' => 'unavailable', 'server' => (string) $server->name, 'message' => null],
                    isset($serverErrors[$server->id]) => ['type' => 'error', 'server' => (string) $server->name, 'message' => (string) $serverErrors[$server->id]],
                    default => null,
                })
                ->filter()
                ->values()
                ->all(),
            'firstError' => collect($serverErrors)->first(),
            'targets' => $targets,
            'server' => $selectedServer instanceof Server ? [
                'uuid' => (string) $selectedServer->uuid,
                'timezone' => getServerTimezone($selectedServer),
            ] : null,
            'hasArchives' => $archives !== [],
            'archiveOptions' => ContainerLogArchive::options($archives, $hasContainers),
            'archive' => $selectedArchive && $archiveServer instanceof Server ? [
                'value' => $selectedArchive['server'].'/'.$selectedArchive['file'],
                'container' => $selectedArchive['container'],
                'serverName' => (string) $archiveServer->name,
                'timezone' => getServerTimezone($archiveServer),
            ] : null,
            'archiveOffServers' => ContainerLogArchive::offServers($servers, $request->user())
                ->map(fn (Server $server): array => [
                    'name' => (string) $server->name,
                    'url' => route('server.sentinel', ['server_uuid' => $server->uuid], absolute: false),
                ])
                ->all(),
        ]);
    }

    /**
     * GetLogs::getLogs($since) and GetLogs::showAllLogs() (lines = -1): the timestamped output for the viewer.
     */
    public function read(Request $request, string $type, string $uuid): JsonResponse
    {
        $resource = $this->resource($request, $type, $uuid);
        $lines = $this->lines($request);
        $since = $request->input('since');
        if ($this->wantsArchive($request)) {
            $archive = $this->archive($request, $resource);
            if (is_string($archive)) {
                return response()->json(['logs' => $archive, 'lines' => $lines]);
            }
            [$server, $file] = $archive;
            $options = is_string($since) || is_array($since) ? '--since' : '-n '.ReadContainerLogs::tail($lines).' -t';

            return response()->json([
                'logs' => ReadContainerLogs::run($server, ContainerLogArchive::serverReadCommand($server, (string) $resource->uuid, $file, $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB'),
                'lines' => $lines,
            ]);
        }
        $sources = $this->sources($request);
        if ($sources !== []) {
            $authorized = $this->listedSources($resource, ReadMergedContainerLogs::authorizedSources($resource, $sources));
            if ($authorized === null) {
                return response()->json(['logs' => 'Unauthorized.', 'lines' => $lines]);
            }

            return response()->json([
                'logs' => ReadMergedContainerLogs::run($authorized, is_array($since) ? $since : null, ReadContainerLogs::tail($lines), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB', export: false, all: false, stripTimestamps: false),
                'lines' => $lines,
            ]);
        }

        $target = $this->singleContainer($request, $resource);
        if (is_string($target)) {
            return response()->json(['logs' => $target, 'lines' => $lines]);
        }
        [$server, $container] = $target;
        $options = is_string($since) && preg_match(ReadContainerLogs::DOCKER_TIMESTAMP_PATTERN, $since)
            ? ReadContainerLogs::sinceOptions($since)
            : '-n '.ReadContainerLogs::tail($lines).' -t';

        return response()->json([
            'logs' => ReadContainerLogs::run($server, ReadContainerLogs::command($server, $container, $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB'),
            'lines' => $lines,
        ]);
    }

    /**
     * GetLogs::copyLogs(): the shown line count, redacted for export.
     */
    public function copy(Request $request, string $type, string $uuid): JsonResponse
    {
        $resource = $this->resource($request, $type, $uuid);
        $timestamps = $request->boolean('timestamps', true);
        $tail = ReadContainerLogs::tail($this->lines($request));
        if ($this->wantsArchive($request)) {
            $archive = $this->archive($request, $resource);
            if (is_string($archive)) {
                return response()->json(['logs' => '']);
            }
            [$server, $file] = $archive;
            $options = "-n {$tail}".($timestamps ? ' -t' : '');
            $logs = ReadContainerLogs::run($server, ContainerLogArchive::serverReadCommand($server, (string) $resource->uuid, $file, $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB', $timestamps);

            return response()->json(['logs' => $this->exportText($request, $resource, $logs, [$file])]);
        }
        $sources = $this->sources($request);
        if ($sources !== []) {
            $authorized = $this->listedSources($resource, ReadMergedContainerLogs::authorizedSources($resource, $sources));
            $logs = $authorized === null
                ? ''
                : ReadMergedContainerLogs::run($authorized, null, $tail, ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB', export: false, all: false, stripTimestamps: ! $timestamps);

            return response()->json(['logs' => $authorized === null ? '' : $this->exportText($request, $resource, $logs, $this->mergedContainerNames($request, $authorized))]);
        }

        $target = $this->singleContainer($request, $resource);
        if (is_string($target)) {
            return response()->json(['logs' => '']);
        }
        [$server, $container] = $target;
        $options = "-n {$tail}".($timestamps ? ' -t' : '');
        $logs = ReadContainerLogs::run($server, ReadContainerLogs::command($server, $container, $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB', $timestamps);

        return response()->json(['logs' => $this->exportText($request, $resource, $logs, [$container])]);
    }

    /**
     * GetLogs::downloadAllLogs(): every line, redacted for export.
     */
    public function download(Request $request, string $type, string $uuid): JsonResponse
    {
        $resource = $this->resource($request, $type, $uuid);
        $timestamps = $request->boolean('timestamps', true);
        if ($this->wantsArchive($request)) {
            $archive = $this->archive($request, $resource);
            if (is_string($archive)) {
                return response()->json(['logs' => '']);
            }
            [$server, $file] = $archive;
            $logs = ReadContainerLogs::run($server, ContainerLogArchive::serverReadCommand($server, (string) $resource->uuid, $file, $timestamps ? '-t' : ''), ReadContainerLogs::MAX_DOWNLOAD_SIZE_BYTES, '50MB', $timestamps);

            return response()->json(['logs' => $this->exportText($request, $resource, $logs, [$file])]);
        }
        $sources = $this->sources($request);
        if ($sources !== []) {
            $authorized = $this->listedSources($resource, ReadMergedContainerLogs::authorizedSources($resource, $sources));
            if ($authorized === null) {
                return response()->json(['logs' => '']);
            }
            $logs = ReadMergedContainerLogs::run($authorized, null, ReadContainerLogs::tail($this->lines($request)), ReadContainerLogs::MAX_DOWNLOAD_SIZE_BYTES, '50MB', export: true, all: true, stripTimestamps: ! $timestamps);

            return response()->json(['logs' => $this->exportText($request, $resource, $logs, $this->mergedContainerNames($request, $authorized))]);
        }

        $target = $this->singleContainer($request, $resource);
        if (is_string($target)) {
            return response()->json(['logs' => '']);
        }
        [$server, $container] = $target;
        $logs = ReadContainerLogs::run($server, ReadContainerLogs::command($server, $container, $timestamps ? '-t' : ''), ReadContainerLogs::MAX_DOWNLOAD_SIZE_BYTES, '50MB', $timestamps);

        return response()->json(['logs' => $this->exportText($request, $resource, $logs, [$container])]);
    }

    /**
     * GetLogs::toggleTimestamps(): remembers the choice when the user can update the resource.
     */
    public function timestamps(Request $request, string $type, string $uuid): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());
        $resource = $resolved->resource;
        $validated = $request->validate([
            'timestamps' => ['required', 'boolean'],
            'container' => ['nullable', 'string', 'max:255'],
        ]);
        if (Gate::allows('update', $resource)) {
            SaveLogTimestamps::run($resource, $validated['container'] ?? null, (bool) $validated['timestamps']);
        }

        return response()->json(['timestamps' => (bool) $validated['timestamps']]);
    }

    /**
     * Logs::mount(): the functional servers of the resource (an application also on its additional servers).
     *
     * @return Collection<int, Server>
     */
    private function servers(Model $resource): Collection
    {
        $servers = collect();
        if ($resource instanceof Application) {
            if ($resource->destination->server->isFunctional()) {
                $servers->push($resource->destination->server);
            }
            foreach ($resource->additional_servers as $server) {
                if ($server->isFunctional()) {
                    $servers->push($server);
                }
            }
        } elseif ($resource instanceof Service) {
            if ($resource->server->isFunctional()) {
                $servers->push($resource->server);
            }
        } elseif ($resource->destination->server->isFunctional()) {
            $servers->push($resource->destination->server);
        }

        return $servers;
    }

    /**
     * The resource of a read. GetLogs::canReadLogs(): logs can hold secrets, so every read needs `update`. The
     * coolify.json read-only lock does not hide logs.
     */
    private function resource(Request $request, string $type, string $uuid): Model
    {
        $resource = ConfigurationResource::fromUuid($type, $uuid, $request->user())->resource;
        abort_unless(ManagedResources::canUpdateIgnoringFile($request->user(), $resource), 403);

        return $resource;
    }

    /**
     * GetLogs::canReadSingleContainer() and singleContainerDenial(): the server must be a server of the resource in
     * the team of the resource (the Livewire component gets it locked from the page), and the container name must be
     * safe for the shell. Answers the denial text of the viewer instead.
     *
     * @return array{0: Server, 1: string}|string
     */
    private function singleContainer(Request $request, Model $resource): array|string
    {
        $request->validate(['server' => ['nullable', 'string'], 'container' => ['nullable', 'string']]);
        $teamId = $resource->team()?->id;
        $server = ReadMergedContainerLogs::serversForResource($resource)
            ->first(fn (Server $server): bool => (string) $server->uuid === (string) $request->input('server') && (int) $server->team_id === (int) $teamId);
        if (! $server instanceof Server) {
            return 'Unauthorized.';
        }
        $container = $request->input('container');
        if (! $server->isFunctional() || ! is_string($container) || $container === '') {
            return '';
        }
        if (! ValidationPatterns::isValidContainerName($container)) {
            return 'Invalid container name.';
        }
        if (! $this->isListedContainer($server, $resource, $container)) {
            return 'Unauthorized.';
        }

        return [$server, $container];
    }

    /**
     * GetLogs::exportText(): redacted, unless a team admin turns off "Hide secrets" (`hide_secrets` false).
     *
     * @param  list<string|null>  $containers
     */
    private function exportText(Request $request, Model $resource, string $logs, array $containers): string
    {
        $request->validate(['hide_secrets' => ['nullable', 'boolean']]);
        if (! $request->boolean('hide_secrets', true) && ReadContainerLogs::canExportRaw($request->user(), $resource)) {
            return $logs;
        }

        return sanitizeLogsForExport($logs, $this->redactionSecrets($resource, $containers));
    }

    private function wantsArchive(Request $request): bool
    {
        return filled($request->input('archive'));
    }

    /**
     * GetLogs with $archiveFile: `<server uuid>/<file>` must name a server of the resource in its team and a file
     * that the Sentinel archive of the resource on that server lists. Answers the denial text of the viewer instead.
     *
     * @return array{0: Server, 1: string}|string
     */
    private function archive(Request $request, Model $resource): array|string
    {
        $request->validate(['archive' => ['nullable', 'string', 'max:512']]);
        [$serverUuid, $file] = array_pad(explode('/', (string) $request->input('archive'), 2), 2, '');
        $teamId = $resource->team()?->id;
        $server = $this->servers($resource)
            ->first(fn (Server $server): bool => (string) $server->uuid === $serverUuid && (int) $server->team_id === (int) $teamId);
        if (! $server instanceof Server || ! ContainerLogArchive::isValidFile($file)) {
            return 'Unauthorized.';
        }
        $listed = collect(ContainerLogArchive::listForServer($server, (string) $resource->uuid, []))->contains('file', $file);

        return $listed ? [$server, $file] : 'Unauthorized.';
    }

    /**
     * Keeps a merged read only when every source is a container that ListLogContainers lists for the resource.
     *
     * @param  list<array{server: Server, container: string, label: string}>|null  $sources
     * @return list<array{server: Server, container: string, label: string}>|null
     */
    private function listedSources(Model $resource, ?array $sources): ?array
    {
        if ($sources === null) {
            return null;
        }
        foreach ($sources as $source) {
            if (! $this->isListedContainer($source['server'], $resource, $source['container'])) {
                return null;
            }
        }

        return $sources;
    }

    /**
     * A container name is readable only when ListLogContainers lists it for the resource on the server.
     */
    private function isListedContainer(Server $server, Model $resource, string $container): bool
    {
        $key = (string) $server->uuid;
        if (! isset($this->listedContainerNames[$key])) {
            $this->listedContainerNames[$key] = collect(ListLogContainers::run($server, $resource)['containers'])
                ->map(fn (array $listed): string => ltrim((string) ($listed['Names'] ?? ''), '/'))
                ->filter()
                ->values()
                ->all();
        }

        return in_array($container, $this->listedContainerNames[$key], true);
    }

    /**
     * The `sources` of a service stream with several containers (GetLogs::$sources). One source is a single container.
     *
     * @return array<int, mixed>
     */
    private function sources(Request $request): array
    {
        $request->validate([
            'sources' => ['nullable', 'array'],
            'sources.*' => ['array'],
            'sources.*.server' => ['nullable', 'string'],
            'sources.*.container' => ['nullable', 'string'],
            'sources.*.label' => ['nullable', 'string'],
        ]);
        $sources = $request->input('sources');

        return is_array($sources) && count($sources) > 1 ? array_values($sources) : [];
    }

    /**
     * The containers of a merged export: every source, and the primary container that GetLogs::mount() reads the
     * pull request from. A pull request container among them adds the preview values to the redaction.
     *
     * @param  array<int, array<string, mixed>>  $sources
     * @return list<string|null>
     */
    private function mergedContainerNames(Request $request, array $sources): array
    {
        $containers = array_map(fn (array $source): ?string => is_string($source['container'] ?? null) ? $source['container'] : null, $sources);
        $primary = $request->input('container');

        return [...$containers, is_string($primary) ? $primary : null];
    }

    /**
     * The `numberOfLines` input: -1 is all lines, an empty or non-positive count is 1000 (GetLogs::resolveLogTail()).
     */
    private function lines(Request $request): int
    {
        $lines = filter_var($request->input('lines'), FILTER_VALIDATE_INT);
        if ($lines === -1) {
            return -1;
        }
        $tail = ReadContainerLogs::tail($lines === false ? null : $lines);

        return is_int($tail) ? $tail : -1;
    }

    /**
     * GetLogs::logRedactionSecrets(): the environment values and database credentials of the resource, with the
     * preview values when one of the exported containers of an application is a pull request container.
     *
     * @param  list<string|null>  $containers
     * @return array{known: array<int, string>, locked: array<int, string>}
     */
    private function redactionSecrets(Model $resource, array $containers): array
    {
        $isPullRequest = $resource instanceof Application
            && collect($containers)->contains(fn (?string $container): bool => str((string) $container)->contains('-pr-'));

        return EnvironmentVariable::logRedactionSecretsFor($resource, includePreview: $isPullRequest);
    }
}
