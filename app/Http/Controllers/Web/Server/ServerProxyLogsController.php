<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Docker\ReadContainerLogs;
use App\Http\Controllers\Controller;
use App\Models\EnvironmentVariable;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the proxy logs page of a server (Livewire\Server\Proxy\Logs with
 * Livewire\Project\Shared\GetLogs for the coolify-proxy container). The log endpoints are not under
 * server/{server_uuid}, so SwitchToResourceTeam does not switch the session team on each stream poll.
 * Like GetLogs, each read needs the server in the current team and the `update` ability (logs can hold secrets).
 */
class ServerProxyLogsController extends Controller
{
    private const CONTAINER = 'coolify-proxy';

    public function show(Request $request, string $server_uuid): Response|RedirectResponse
    {
        // Livewire Logs::mount().
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (is_null($server)) {
            return redirect()->route('server.index');
        }
        $status = (string) data_get($server->proxy, 'status');

        return Inertia::render('Server/Proxy/Logs', [
            'title' => 'Proxy Logs | Coolify',
            ...ServerLayout::props($server, $request),
            'status' => str($status)->headline()->value(),
            'running' => str($status)->contains('running'),
            'canReadLogs' => Gate::allows('update', $server),
            'canExportRawLogs' => ReadContainerLogs::canExportRaw($request->user(), $server),
            'container' => self::CONTAINER,
            'timezone' => getServerTimezone($server),
            'maxLines' => ReadContainerLogs::MAX_LOG_LINES,
            'urls' => [
                'logs' => route('server.proxy-logs.logs', ['uuid' => $server->uuid], absolute: false),
                'copy' => route('server.proxy-logs.copy', ['uuid' => $server->uuid], absolute: false),
                'download' => route('server.proxy-logs.download', ['uuid' => $server->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * GetLogs::getLogs($since) and GetLogs::showAllLogs() (lines = -1): the timestamped output for the viewer.
     * Answers the normalized line count, like the Livewire `numberOfLines` property after the read.
     */
    public function logs(Request $request, string $uuid): JsonResponse
    {
        $lines = $this->lines($request);
        $server = $this->server($uuid);
        if (! $server instanceof Server) {
            return response()->json(['logs' => 'Unauthorized.', 'lines' => $lines]);
        }
        if (! $server->isFunctional()) {
            return response()->json(['logs' => '', 'lines' => $lines]);
        }

        $since = $request->input('since');
        $options = is_string($since) && preg_match(ReadContainerLogs::DOCKER_TIMESTAMP_PATTERN, $since)
            ? ReadContainerLogs::sinceOptions($since)
            : '-n '.ReadContainerLogs::tail($lines).' -t';

        return response()->json([
            'logs' => ReadContainerLogs::run($server, ReadContainerLogs::command($server, self::CONTAINER, $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB'),
            'lines' => $lines,
        ]);
    }

    /**
     * GetLogs::copyLogs(): the shown line count, redacted unless a team admin turns off "Hide secrets" (`hide_secrets` false).
     */
    public function copy(Request $request, string $uuid): JsonResponse
    {
        $request->validate(['hide_secrets' => ['nullable', 'boolean']]);
        $server = $this->server($uuid);
        if (! $server instanceof Server || ! $server->isFunctional()) {
            return response()->json(['logs' => '']);
        }
        $timestamps = $request->boolean('timestamps', true);
        $options = '-n '.ReadContainerLogs::tail($this->lines($request)).($timestamps ? ' -t' : '');
        $logs = ReadContainerLogs::run($server, ReadContainerLogs::command($server, self::CONTAINER, $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB', $timestamps);

        return response()->json(['logs' => ReadContainerLogs::exportText($request->user(), $server, $logs, $request->boolean('hide_secrets', true), $this->redactionSecrets())]);
    }

    /**
     * GetLogs::downloadAllLogs(): every line, redacted unless a team admin turns off "Hide secrets" (`hide_secrets` false).
     */
    public function download(Request $request, string $uuid): JsonResponse
    {
        $request->validate(['hide_secrets' => ['nullable', 'boolean']]);
        $server = $this->server($uuid);
        if (! $server instanceof Server || ! $server->isFunctional()) {
            return response()->json(['logs' => '']);
        }
        $timestamps = $request->boolean('timestamps', true);
        $logs = ReadContainerLogs::run($server, ReadContainerLogs::command($server, self::CONTAINER, $timestamps ? '-t' : ''), ReadContainerLogs::MAX_DOWNLOAD_SIZE_BYTES, '50MB', $timestamps);

        return response()->json(['logs' => ReadContainerLogs::exportText($request->user(), $server, $logs, $request->boolean('hide_secrets', true), $this->redactionSecrets())]);
    }

    /**
     * GetLogs::canReadSingleContainer() without the container checks (the container name is fixed).
     */
    private function server(string $uuid): ?Server
    {
        $server = Server::ownedByCurrentTeam()->where('uuid', $uuid)->first();
        if (! $server instanceof Server || Gate::denies('update', $server)) {
            return null;
        }

        return $server;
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
     * GetLogs::logRedactionSecrets() without a resource: no resource secrets, only the generic patterns.
     *
     * @return array{known: array<int, string>, locked: array<int, string>}
     */
    private function redactionSecrets(): array
    {
        return EnvironmentVariable::logRedactionSecretsFor(null, includePreview: false);
    }
}
