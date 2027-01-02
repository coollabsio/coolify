<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\CheckUpdates;
use App\Actions\Server\ConfigureAutomaticSecurityUpdates;
use App\Actions\Server\Patching\SaveServerPatchSettings;
use App\Actions\Server\Patching\ServerPatching;
use App\Actions\Server\Patching\StartRemoveUnusedPackages;
use App\Actions\Server\Patching\StartServerPackageUpdate;
use App\Actions\Server\Patching\StartServerReboot;
use App\Actions\Server\RemoveUnusedPackages;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Jobs\ServerPatchCheckJob;
use App\Models\Server;
use App\Notifications\Server\ServerPatchCheck;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Patching" page of a server (Livewire\Server\Security\Patches). The page
 * searches, selects, and pages the package updates of the last check in the browser.
 */
class ServerSecurityPatchesController extends Controller
{
    use AnswersWithServerPage;

    /**
     * @param  array{patchCheckFrequency: string, autoSecurityUpdatesTime: string}|null  $form  the saved values when null
     */
    public function show(Request $request, string $server_uuid, ?array $form = null): Response
    {
        // Livewire mount(): firstOrFail() (404) and authorize('viewSecurity').
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('viewSecurity', $server);
        $parameters = ['server_uuid' => $server->uuid];
        $route = fn (string $name): string => route($name, $parameters, absolute: false);

        return Inertia::render('Server/SecurityPatches', [
            'title' => Str::limit($server->name, 10).' > Patching | Coolify',
            ...ServerLayout::props($server, $request),
            'functional' => (bool) $server->isFunctional(),
            'serverName' => $server->name,
            'canUpdate' => Gate::allows('update', $server),
            'isDev' => isDev(),
            'patch' => $this->patchState($server),
            'form' => $form ?? $this->savedForm($server),
            'riskLabels' => CheckUpdates::RISK_LABELS,
            'heldReasonLabels' => CheckUpdates::HELD_REASON_LABELS,
            'urls' => [
                'save' => $route('server.security.patches.save'),
                'state' => $route('server.security.patches.state'),
                'check' => $route('server.security.patches.check'),
                'autoUpdates' => $route('server.security.patches.auto-updates'),
                'autoUpdatesLog' => $route('server.security.patches.auto-updates.log'),
                'update' => $route('server.security.patches.update'),
                'removeUnused' => $route('server.security.patches.remove-unused'),
                'reboot' => $route('server.security.patches.reboot'),
                'testEmail' => $route('server.security.patches.test-email'),
                'notifications' => route('notifications.email', absolute: false),
            ],
        ]);
    }

    /**
     * Livewire Patches::submit(): a refused save puts the saved values back, like syncSettings().
     */
    public function save(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $input = $request->validate([
            'patchCheckFrequency' => ['nullable', 'string', 'max:255'],
            'autoSecurityUpdatesTime' => ['nullable', 'string', 'max:255'],
        ]);
        try {
            SaveServerPatchSettings::run($server, (string) ($input['patchCheckFrequency'] ?? ''), (string) ($input['autoSecurityUpdatesTime'] ?? ''));
            $this->flashToast('success', 'Patch settings saved.');
        } catch (\Throwable $e) {
            $server->settings->refresh();
            $this->flashToast('error', e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.security.patches'), $server_uuid);
    }

    /**
     * Livewire Patches::toggleAutomaticSecurityUpdates() after the confirmation (no password). The time is the
     * maintenance window that the page shows (also when it is not saved yet, like the Livewire property).
     */
    public function toggleAutomaticSecurityUpdates(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $time = $request->validate(['autoSecurityUpdatesTime' => ['nullable', 'string', 'max:255']])['autoSecurityUpdatesTime'] ?? '';
        try {
            $enabled = SaveServerPatchSettings::toggleAutomaticSecurityUpdates($server, (string) $time);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => $enabled ? 'Automatic security updates turned on.' : 'Automatic security updates turned off.']]);
    }

    /**
     * Livewire Patches::loadAutomaticUpdatesLog(): the timers, the journal, and the log of the automatic updates on
     * the server ("Show update log").
     */
    public function automaticUpdatesLog(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('viewSecurity', $server);
        try {
            ServerPatching::ensureManagedHere($server);
            $log = SaveServerPatchSettings::automaticUpdatesLog($server);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['log' => $log]);
    }

    /**
     * Livewire Patches::loadResult() (wire:poll.10s while checking, and ServerPatchCheckFinished). POST, so that
     * SwitchToResourceTeam does not switch the team on each poll.
     */
    public function state(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('viewSecurity', $server);
        $server->settings->refresh();

        return response()->json(['patch' => $this->patchState($server)]);
    }

    /**
     * Livewire Patches::checkForUpdates().
     */
    public function check(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        try {
            ServerPatching::ensureManagedHere($server);
            ServerPatchCheckJob::dispatchManual($server);
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        return response()->json(['patch' => [...$this->patchState($server), 'checking' => true]]);
    }

    /**
     * Livewire Patches::updateAllPackages(), updateSelectedPackages(), and updatePackage(): the packages must be in the
     * last check.
     *
     * @return JsonResponse {activityId} or {toast} (refused)
     */
    public function update(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $validated = $request->validate([
            'all' => ['sometimes', 'boolean'],
            'packages' => ['sometimes', 'array', 'max:10000'],
            'packages.*' => ['string', 'max:255'],
        ]);
        $all = (bool) ($validated['all'] ?? false);
        $saved = collect(data_get($server->settings->patch_check_result, 'updates', []))->pluck('package')->all();
        $packages = array_values(array_intersect($saved, $validated['packages'] ?? []));
        $error = fn (string $message): JsonResponse => response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($message)]]);
        if (! $all && $packages === []) {
            return $error(count($validated['packages'] ?? []) === 1 ? 'This package has no update in the last check.' : 'Select the packages to update.');
        }
        try {
            $activity = StartServerPackageUpdate::run($server, $all, $all ? [] : $packages);
        } catch (\Throwable $e) {
            return $error($e->getMessage());
        }

        return response()->json(['activityId' => $activity->id]);
    }

    /**
     * ManagesServerPackageUpdates::removeUnusedPackages().
     */
    public function removeUnused(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        try {
            $activity = StartRemoveUnusedPackages::run($server);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['activityId' => $activity->id]);
    }

    /**
     * ManagesServerPackageUpdates::rebootServer(), confirmed with the server name.
     */
    public function reboot(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        try {
            StartServerReboot::run($server);
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => StartServerReboot::STARTED_MESSAGE]]);
    }

    /**
     * Livewire Patches::sendTestEmail() (development only).
     */
    public function testEmail(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        // Livewire mount() authorizes viewSecurity; the menu item shows to users who can update.
        $this->authorize('update', $server);
        if (! isDev()) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => 'Test email functionality is only available in development mode.']]);
        }
        try {
            $result = $server->settings->patch_check_result;
            $data = count(data_get($result, 'updates', [])) > 0 ? $result : [
                'total_updates' => 3,
                'updates' => [
                    ['package' => 'docker-ce', 'current_version' => '24.0.7-1', 'new_version' => '25.0.1-1', 'architecture' => 'amd64', 'repository' => 'stable'],
                    ['package' => 'openssh-server', 'current_version' => '8.9p1-3', 'new_version' => '9.0p1-1', 'architecture' => 'amd64', 'repository' => 'noble-security'],
                    ['package' => 'curl', 'current_version' => '7.81.0-1', 'new_version' => '7.85.0-1', 'architecture' => 'amd64', 'repository' => 'noble-updates'],
                ],
                'osId' => 'ubuntu',
                'package_manager' => 'apt',
            ];
            $server->team->notify(new ServerPatchCheck($server, $data));
        } catch (\Exception $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e('Failed to send test email: '.$e->getMessage())]]);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Test email sent successfully! Check your email inbox.']]);
    }

    /**
     * @return array{patchCheckFrequency: string, autoSecurityUpdatesTime: string}
     */
    private function savedForm(Server $server): array
    {
        return [
            'patchCheckFrequency' => (string) $server->settings->patch_check_frequency,
            'autoSecurityUpdatesTime' => (string) ($server->settings->auto_security_updates_time ?? '03:00'),
        ];
    }

    /**
     * Livewire Patches: the saved result of the last check and the values that render() derives from it.
     *
     * @return array<string, mixed>
     */
    private function patchState(Server $server): array
    {
        $settings = $server->settings;
        $result = $settings->patch_check_result;
        $updates = collect(data_get($result, 'updates', []))
            ->sortBy(fn ($update) => [data_get($update, 'security') ? 0 : 1, filled(data_get($update, 'risk')) ? 0 : 1, data_get($update, 'package')])
            ->values();
        $packageManager = data_get($result, 'package_manager');
        $checkedAt = $settings->patch_checked_at;

        return [
            'checking' => Cache::has(ServerPatchCheckJob::runningCacheKey($server)),
            'error' => $settings->patch_check_error,
            'checkedAt' => $checkedAt ? ['human' => $checkedAt->diffForHumans(), 'exact' => $checkedAt->toDateTimeString()] : null,
            'updates' => $updates->map(fn ($update): array => [
                'package' => (string) data_get($update, 'package'),
                'architecture' => (string) data_get($update, 'architecture'),
                'newVersion' => (string) data_get($update, 'new_version'),
                'currentVersion' => data_get($update, 'current_version'),
                'security' => (bool) data_get($update, 'security'),
                'risk' => filled(data_get($update, 'risk')) ? (string) data_get($update, 'risk') : null,
            ])->all(),
            'heldUpdates' => collect(data_get($result, 'held_updates', []))->sortBy('package')->values()->map(fn ($update): array => [
                'package' => (string) data_get($update, 'package'),
                'architecture' => (string) data_get($update, 'architecture'),
                'newVersion' => (string) data_get($update, 'new_version'),
                'currentVersion' => (string) data_get($update, 'current_version'),
                'heldReason' => data_get($update, 'held_reason'),
            ])->all(),
            'packageManager' => $packageManager,
            'securityUpdates' => data_get($result, 'security_updates'),
            'rebooting' => \App\Actions\Server\RebootServer::isRebooting($server),
            'rebootRequired' => data_get($result, 'reboot_required') === true,
            'newerRelease' => filled(data_get($result, 'newer_release')) ? (string) data_get($result, 'newer_release') : null,
            'fullUpgradeOnly' => in_array($packageManager, CheckUpdates::FULL_UPGRADE_ONLY, true),
            'autoUpdatesSupported' => ConfigureAutomaticSecurityUpdates::supportFor($packageManager),
            'removeUnusedSupported' => RemoveUnusedPackages::supports($packageManager),
            'autoSecurityUpdates' => (bool) $settings->is_auto_security_updates_enabled,
            // livewire/server/security/patches.blade.php: "Last run … (server time)" under the switch.
            'lastAutoRun' => $this->lastAutoRun($settings->is_auto_security_updates_enabled ? $settings->auto_security_updates_last_run : null),
        ];
    }

    /**
     * @return array{startedAt: string, failed: bool, packages: int}|null
     */
    private function lastAutoRun(mixed $lastRun): ?array
    {
        if (blank(data_get($lastRun, 'started_at'))) {
            return null;
        }

        return [
            'startedAt' => (string) data_get($lastRun, 'started_at'),
            'failed' => (bool) data_get($lastRun, 'failed'),
            'packages' => count((array) data_get($lastRun, 'packages', [])),
        ];
    }
}
