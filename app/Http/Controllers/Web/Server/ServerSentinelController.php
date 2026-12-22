<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Docker\ReadContainerLogs;
use App\Actions\Server\RunSentinelCommand;
use App\Actions\Server\UpdateSentinelSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\EnvironmentVariable;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\Rule;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Sentinel" pages of a server: the configuration (Livewire\Server\Sentinel\Show
 * with Livewire\Server\Sentinel) and the logs (Livewire\Server\Sentinel\Logs).
 *
 * The actions answer JSON: `toasts` (like the Livewire dispatches), `restarting` (setSentinelRestarting() ran),
 * and `form` when the Livewire component syncs its properties from the saved settings.
 */
class ServerSentinelController extends Controller
{
    use ToastsHandledErrors;

    private const CONTAINER = 'coolify-sentinel';

    public function show(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);
        $this->authorize('viewSentinel', $server);
        $functional = $server->isFunctional();

        return Inertia::render('Server/Sentinel', [
            'title' => 'Sentinel Configuration | Coolify',
            ...ServerLayout::props($server, $request),
            'functional' => $functional,
            // Livewire Sentinel::getListeners(): the channel of the server team, not the session team.
            'teamId' => $server->team_id,
            // livewire/server/sentinel.blade.php renders only for a functional server: no settings (token) otherwise.
            'sentinel' => $functional ? [
                'unavailableReason' => $server->sentinelUnavailableReason(),
                'buildServerSentinelEnabled' => $server->isBuildServer() && ! $server->isSwarm()
                    ? (bool) $server->settings->is_build_server_sentinel_enabled : null,
                'isLocalhost' => $server->isLocalhost(),
                'isDev' => isDev(),
                'canUpdate' => Gate::allows('update', $server),
                'canManage' => Gate::allows('manageSentinel', $server),
                'form' => $this->form($server),
                'state' => $this->state($server),
                'restartTimeoutSeconds' => $server->firstSentinelReportTimeoutSeconds(),
                'urls' => [
                    'save' => route('server.sentinel.save', ['server_uuid' => $server->uuid], absolute: false),
                    'instantSave' => route('server.sentinel.instant-save', ['server_uuid' => $server->uuid], absolute: false),
                    'command' => route('server.sentinel.command', ['server_uuid' => $server->uuid], absolute: false),
                    'status' => route('server.sentinel.status', ['uuid' => $server->uuid], absolute: false),
                    'logs' => route('server.sentinel.logs', ['server_uuid' => $server->uuid], absolute: false),
                ],
            ] : null,
        ]);
    }

    /**
     * Livewire Sentinel::refreshSentinelStatus() (wire:poll.10s). Not under server/{server_uuid}, so that
     * SwitchToResourceTeam does not switch the session team on each poll.
     */
    public function status(string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $this->authorize('viewSentinel', $server);

        return response()->json($this->state($server));
    }

    /**
     * Livewire Sentinel::submit(): the Connection form.
     */
    public function save(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $values = $this->values($request, $server);
        $restarting = false;
        try {
            $this->authorize('update', $server);
            $restarting = true;
            $changedFields = UpdateSentinelSettings::run($server, $values);
            auditLog('ui.server.sentinel.updated', $this->auditContext($server, [
                'changed_fields' => $changedFields,
            ]));

            return $this->answer([['success', null, 'Sentinel settings updated. Restarting Sentinel.']], $restarting, $this->form($server->refresh()));
        } catch (\Throwable $e) {
            return $this->answer([['error', null, $this->handledErrorMessage($e)]], $restarting);
        }
    }

    /**
     * Livewire Sentinel::instantSave(): the report mode, container log archive, and debug logging listboxes. Like Livewire, it saves the whole form.
     */
    public function instantSave(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $values = $this->values($request, $server);
        try {
            $this->authorize('update', $server);
            $changedFields = UpdateSentinelSettings::run($server, $values);
            if ($changedFields === []) {
                return $this->answer([], false, $this->form($server->refresh()));
            }
            auditLog('ui.server.sentinel.updated', $this->auditContext($server, ['changed_fields' => $changedFields]));

            return $this->answer([['info', null, 'Restarting Sentinel.']], true, $this->form($server->refresh()));
        } catch (\Throwable $e) {
            return $this->answer([['error', null, $this->handledErrorMessage($e)]], false);
        }
    }

    /**
     * Livewire Sentinel::restartSentinel(), regenerateSentinelToken(), and restoreDefaultConfiguration().
     */
    public function command(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $validated = $request->validate([
            'command' => ['required', 'string', Rule::in([RunSentinelCommand::RESTART, RunSentinelCommand::REGENERATE_TOKEN, RunSentinelCommand::RESTORE_DEFAULTS, RunSentinelCommand::TOGGLE_BUILD_SERVER])],
            'customImage' => ['nullable', 'string', 'max:255'],
        ]);
        $command = $validated['command'];
        if ($command === RunSentinelCommand::TOGGLE_BUILD_SERVER) {
            $this->authorize('manageSentinel', $server);
            abort_unless($server->isBuildServer() && ! $server->isSwarm(), 422);
            $enabled = RunSentinelCommand::toggleBuildServer($server);

            return $this->answer([['success', null, $enabled
                ? 'Sentinel turned on. Starting Sentinel.'
                : 'Sentinel turned off. Stopping Sentinel.']], $enabled);
        }

        $restarting = false;
        try {
            $this->authorize('manageSentinel', $server);
            if ($command === RunSentinelCommand::RESTART && ($reason = $server->sentinelUnavailableReason())) {
                return $this->answer([['error', null, $reason]], false);
            }
            // Restart and regenerate show "Restarting" before they run; restore after the configuration is restored.
            $restarting = $command !== RunSentinelCommand::RESTORE_DEFAULTS;
            RunSentinelCommand::run($server, $command, $validated['customImage'] ?? null);

            return match ($command) {
                RunSentinelCommand::RESTART => $this->answer([['info', null, 'Restarting Sentinel.']], true),
                RunSentinelCommand::REGENERATE_TOKEN => $this->answer([['success', null, 'Token regenerated. Restarting Sentinel.']], true),
                RunSentinelCommand::RESTORE_DEFAULTS => $this->answer([['success', null, 'Default Sentinel configuration restored. Restarting Sentinel.']], true, $this->form($server->refresh())),
            };
        } catch (\Throwable $e) {
            return $this->answer([['error', null, $this->handledErrorMessage($e)]], $restarting);
        }
    }

    /**
     * Livewire\Server\Sentinel\Logs. The log viewer reads the coolify-sentinel container.
     */
    public function logs(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);
        $this->authorize('viewSentinel', $server);
        $unavailableReason = $server->sentinelUnavailableReason();
        [$statusLabel, $statusType] = match ($server->sentinelStatus()) {
            'waiting' => ['Waiting for first report', 'neutral'],
            'in_sync' => ['In sync', 'success'],
            default => ['Out of sync', 'warning'],
        };

        return Inertia::render('Server/SentinelLogs', [
            'title' => 'Sentinel Logs | Coolify',
            ...ServerLayout::props($server, $request),
            'unavailableReason' => $unavailableReason,
            'status' => $unavailableReason === null ? ['label' => $statusLabel, 'type' => $statusType] : null,
            // Livewire GetLogs::canReadLogs(): container output can contain secrets.
            'canReadLogs' => Gate::allows('update', $server),
            'canExportRawLogs' => ReadContainerLogs::canExportRaw($request->user(), $server),
            'container' => self::CONTAINER,
            'timezone' => getServerTimezone($server),
            'maxLines' => ReadContainerLogs::MAX_LOG_LINES,
            'urls' => [
                'logs' => route('server.sentinel-logs.logs', ['uuid' => $server->uuid], absolute: false),
                'copy' => route('server.sentinel-logs.copy', ['uuid' => $server->uuid], absolute: false),
                'download' => route('server.sentinel-logs.download', ['uuid' => $server->uuid], absolute: false),
            ],
        ]);
    }

    /**
     * GetLogs::getLogs($since) and showAllLogs() (lines = -1) for the coolify-sentinel container: the timestamped
     * output of components/server-proxy/LogViewer.svelte, with the normalized line count. Not under
     * server/{server_uuid}, so SwitchToResourceTeam does not switch the session team on each stream poll.
     */
    public function readLogs(Request $request, string $uuid): JsonResponse
    {
        $lines = $this->logLines($request);
        $server = $this->logServer($uuid);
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
    public function copyLogs(Request $request, string $uuid): JsonResponse
    {
        $request->validate(['hide_secrets' => ['nullable', 'boolean']]);
        $server = $this->logServer($uuid);
        if (! $server instanceof Server || ! $server->isFunctional()) {
            return response()->json(['logs' => '']);
        }
        $timestamps = $request->boolean('timestamps', true);
        $options = '-n '.ReadContainerLogs::tail($this->logLines($request)).($timestamps ? ' -t' : '');
        $logs = ReadContainerLogs::run($server, ReadContainerLogs::command($server, self::CONTAINER, $options), ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES, '5MB', $timestamps);

        return response()->json(['logs' => ReadContainerLogs::exportText($request->user(), $server, $logs, $request->boolean('hide_secrets', true), EnvironmentVariable::logRedactionSecretsFor(null, includePreview: false))]);
    }

    /**
     * GetLogs::downloadAllLogs(): every line, redacted unless a team admin turns off "Hide secrets" (`hide_secrets` false).
     */
    public function downloadLogs(Request $request, string $uuid): JsonResponse
    {
        $request->validate(['hide_secrets' => ['nullable', 'boolean']]);
        $server = $this->logServer($uuid);
        if (! $server instanceof Server || ! $server->isFunctional()) {
            return response()->json(['logs' => '']);
        }
        $timestamps = $request->boolean('timestamps', true);
        $logs = ReadContainerLogs::run($server, ReadContainerLogs::command($server, self::CONTAINER, $timestamps ? '-t' : ''), ReadContainerLogs::MAX_DOWNLOAD_SIZE_BYTES, '50MB', $timestamps);

        return response()->json(['logs' => ReadContainerLogs::exportText($request->user(), $server, $logs, $request->boolean('hide_secrets', true), EnvironmentVariable::logRedactionSecretsFor(null, includePreview: false))]);
    }

    /**
     * GetLogs::canReadSingleContainer() without the container checks (the container name is fixed): the server of
     * the current team, and `update` on it.
     */
    private function logServer(string $uuid): ?Server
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
    private function logLines(Request $request): int
    {
        $lines = filter_var($request->input('lines'), FILTER_VALIDATE_INT);
        if ($lines === -1) {
            return -1;
        }
        $tail = ReadContainerLogs::tail($lines === false ? null : $lines);

        return is_int($tail) ? $tail : -1;
    }

    /**
     * The Livewire mount(): handleError() turns a missing server into a 404.
     */
    private function server(string $uuid): Server
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($uuid)->first();
        abort_if($server === null, 404);

        return $server;
    }

    /**
     * The form fields. The container log archive and pull mode fields are optional (UpdateSentinelSettings keeps the
     * saved value of a missing one).
     *
     * @return array{isMetricsEnabled: bool, sentinelToken: mixed, sentinelCustomUrl: mixed, isSentinelDebugEnabled: bool, isContainerLogArchiveEnabled?: bool, logArchiveMaxFileMb?: mixed, logArchiveMaxTotalMb?: mixed, logArchiveRetentionDays?: mixed, isSentinelPullEnabled?: bool}
     */
    private function values(Request $request, Server $server): array
    {
        $scalar = fn (string $key): mixed => is_scalar($request->input($key)) ? $request->input($key) : null;

        $values = [
            // Not a field of this page: the saved value (Livewire: the value it mounted).
            'isMetricsEnabled' => (bool) $server->settings->is_metrics_enabled,
            'sentinelToken' => $scalar('sentinelToken'),
            'sentinelCustomUrl' => $scalar('sentinelCustomUrl') === '' ? null : $scalar('sentinelCustomUrl'),
            'isSentinelDebugEnabled' => $request->boolean('isSentinelDebugEnabled'),
        ];
        foreach (['isContainerLogArchiveEnabled', 'isSentinelPullEnabled'] as $field) {
            if ($request->has($field)) {
                $values[$field] = $request->boolean($field);
            }
        }
        foreach (['logArchiveMaxFileMb', 'logArchiveMaxTotalMb', 'logArchiveRetentionDays'] as $field) {
            if ($request->has($field)) {
                $values[$field] = $scalar($field);
            }
        }

        return $values;
    }

    /**
     * The Livewire properties after syncData().
     *
     * @return array{sentinelCustomUrl: ?string, sentinelToken: ?string, isSentinelDebugEnabled: bool, isContainerLogArchiveEnabled: bool, logArchiveMaxFileMb: int, logArchiveMaxTotalMb: int, logArchiveRetentionDays: int, isSentinelPullEnabled: bool}
     */
    private function form(Server $server): array
    {
        return [
            'sentinelCustomUrl' => $server->settings->sentinel_custom_url,
            'sentinelToken' => $server->settings->sentinel_token,
            'isSentinelDebugEnabled' => (bool) $server->settings->is_sentinel_debug_enabled,
            'isContainerLogArchiveEnabled' => (bool) $server->settings->is_container_log_archive_enabled,
            'logArchiveMaxFileMb' => (int) $server->settings->log_archive_max_file_mb,
            'logArchiveMaxTotalMb' => (int) $server->settings->log_archive_max_total_mb,
            'logArchiveRetentionDays' => (int) $server->settings->log_archive_retention_days,
            'isSentinelPullEnabled' => (bool) $server->settings->is_sentinel_pull_enabled,
        ];
    }

    /**
     * @return array{status: string, pushProblem: ?string}
     */
    private function state(Server $server): array
    {
        return [
            'status' => $server->sentinelStatus(),
            'pushProblem' => $server->sentinelPushProblem(),
        ];
    }

    /**
     * @param  list<array{0: string, 1: ?string, 2: string}>  $toasts
     * @param  array<string, mixed>|null  $form
     */
    private function answer(array $toasts, bool $restarting, ?array $form = null): JsonResponse
    {
        return response()->json(array_filter([
            'toasts' => $toasts,
            'restarting' => $restarting,
            'form' => $form,
        ], fn (mixed $value): bool => $value !== null));
    }

    /**
     * @param  array<string, mixed>  $context
     * @return array<string, mixed>
     */
    private function auditContext(Server $server, array $context = []): array
    {
        return array_merge([
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ], $context);
    }
}
