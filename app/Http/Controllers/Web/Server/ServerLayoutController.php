<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\CoolifyTask\AuthorizeActivityRead;
use App\Actions\CoolifyTask\RunRemoteProcess;
use App\Actions\Proxy\CheckProxy;
use App\Actions\Proxy\StartProxy;
use App\Actions\Proxy\StopProxy;
use App\Http\Controllers\Controller;
use App\Jobs\RestartProxyJob;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Spatie\Activitylog\Models\Activity;

/**
 * The endpoints of components/server/ServerLayout.svelte, the Svelte version of Livewire\Server\Navbar
 * (status summary, proxy actions, Sentinel warning) and of livewire:star-toggle for a server.
 *
 * The routes are not under server/{server_uuid}: SwitchToResourceTeam must not switch the session team on a poll.
 * Like the Livewire navbar, which keeps the server it mounted, the server is looked up in the teams of the user
 * (404 for another team), and each action checks the same policy as the Livewire method.
 */
class ServerLayoutController extends Controller
{
    /**
     * Livewire Navbar: refreshAgentStatus() (30 s poll), showNotification() (ProxyStatusChangedUI), refreshSentinelStatus().
     */
    public function status(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('viewStatus', $server);

        return response()->json(ServerLayout::status($server, $request));
    }

    /**
     * Livewire StarToggle::toggle().
     */
    public function star(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('viewStatus', $server);

        $user = $request->user();
        $stars = fn () => $user->stars()->where('starrable_type', $server->getMorphClass())->where('starrable_id', $server->id);
        $starred = ! $stars()->exists();
        if ($starred) {
            $user->stars()->firstOrCreate([
                'starrable_type' => $server->getMorphClass(),
                'starrable_id' => $server->id,
            ], [
                'position' => ($user->stars()->max('position') ?? -1) + 1,
            ]);
        } else {
            $stars()->delete();
        }

        return response()->json(['starred' => $starred]);
    }

    /**
     * Livewire Navbar: checkProxy(), then startProxy(). Answers the activity of the start for the logs dialog.
     */
    public function startProxy(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('manageProxy', $server);

        try {
            CheckProxy::run($server, true);
            $activity = StartProxy::run($server, force: true);
            auditLog('ui.proxy.started', [
                'team_id' => $server->team_id,
                'server_uuid' => $server->uuid,
                'server_name' => $server->name,
            ]);
        } catch (\Throwable $e) {
            return $this->failed($e);
        }

        return response()->json(['activityId' => $activity instanceof Activity ? $activity->id : null]);
    }

    /**
     * Livewire Navbar::restart(). The job announces its activity with ProxyStatusChangedUI.
     */
    public function restartProxy(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('manageProxy', $server);

        try {
            RestartProxyJob::dispatch($server);
            auditLog('ui.proxy.restarted', [
                'team_id' => $server->team_id,
                'server_uuid' => $server->uuid,
                'server_name' => $server->name,
            ]);
        } catch (\Throwable $e) {
            return $this->failed($e);
        }

        return response()->json(['ok' => true]);
    }

    /**
     * Livewire Navbar::stop(true).
     */
    public function stopProxy(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('manageProxy', $server);

        try {
            StopProxy::dispatch($server, true);
            auditLog('ui.proxy.stopped', [
                'team_id' => $server->team_id,
                'server_uuid' => $server->uuid,
                'server_name' => $server->name,
                'force' => true,
            ]);
        } catch (\Throwable $e) {
            return $this->failed($e);
        }

        return response()->json(['ok' => true]);
    }

    /**
     * Livewire Navbar::checkProxyStatus(): checks the proxy container, then answers the new status.
     */
    public function checkProxy(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('manageProxy', $server);

        $error = null;
        try {
            CheckProxy::run($server, true);
        } catch (\Throwable $e) {
            $error = $e->getMessage();
        }
        $server->refresh();

        return response()->json([...ServerLayout::status($server, $request), 'error' => $error]);
    }

    /**
     * Livewire ActivityMonitor::polling(): the output of an activity of this server (the proxy start or restart logs).
     */
    public function activity(Request $request, string $uuid, int $activity): JsonResponse
    {
        $server = $this->server($request, $uuid);
        $this->authorize('view', $server);

        $record = Activity::find($activity);
        abort_unless($record && AuthorizeActivityRead::run($request->user(), $record), 404);

        return response()->json([
            'output' => RunRemoteProcess::decodeOutput($record),
            'exitCode' => data_get($record, 'properties.exitCode'),
            'error' => RunRemoteProcess::failureWithoutExitCode($record),
        ]);
    }

    private function server(Request $request, string $uuid): Server
    {
        return Server::query()
            ->whereIn('team_id', $request->user()->teams->pluck('id'))
            ->where('uuid', $uuid)
            ->firstOrFail();
    }

    private function failed(\Throwable $e): JsonResponse
    {
        return response()->json(['message' => $e->getMessage()], 422);
    }
}
