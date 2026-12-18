<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\ChangeServerHostKey;
use App\Actions\Server\ToggleServerTerminalAccess;
use App\Helpers\SshMultiplexingHelper;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Support\ServerLayout;
use DanHarrin\LivewireRateLimiting\Exceptions\TooManyRequestsException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Security" page of a server (Livewire\Server\Security\Index with its
 * Security\HostKey and Security\TerminalAccess sections). The route has the can.update.resource middleware;
 * every endpoint authorizes `update` on the server again, like the Livewire components.
 */
class ServerSecurityController extends Controller
{
    public function show(Request $request, string $server_uuid): Response|RedirectResponse
    {
        // Livewire mount(): a missing server opens the server list; the others need `update`.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server) {
            return redirect()->route('server.index');
        }
        $this->authorize('update', $server);
        $parameters = ['server_uuid' => $server->uuid];

        return Inertia::render('Server/Security', [
            'title' => Str::limit($server->name, 10).' > Security | Coolify',
            ...ServerLayout::props($server, $request),
            'hostKey' => $this->hostKey($server),
            'terminalEnabled' => (bool) $server->settings->is_terminal_enabled,
            'urls' => [
                'hostKey' => route('server.security.host-key.change', $parameters, absolute: false),
                'terminal' => route('server.security.terminal.toggle', $parameters, absolute: false),
                'connection' => route('server.security.connection', $parameters, absolute: false),
                'patches' => route('server.security.patches', $parameters, absolute: false),
            ],
        ]);
    }

    /**
     * Livewire HostKey::trustPendingKey(), resetHostKey(), setHostKeyCheckDisabled() (password confirmed), and
     * setHostKeyCheckMode() (no password). A refused change answers with an error toast, like handleError().
     *
     * @return JsonResponse {toast, changed: bool}, or 422 {errors: {password}}
     */
    public function changeHostKey(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $validated = $request->validate([
            'change' => ['required', Rule::in(['trust', 'reset', 'disable', 'mode'])],
            'pendingKeyHash' => ['required_if:change,trust', 'nullable', 'string', 'max:128'],
            'disabled' => ['required_if:change,disable', 'boolean'],
            'mode' => ['required_if:change,mode', 'nullable', Rule::in(['warn', 'enforce'])],
        ]);
        try {
            ChangeServerHostKey::ensureManagedHere($server);
            if ($validated['change'] !== 'mode') {
                $this->confirmPassword($request->input('password'));
            }
            ChangeServerHostKey::run($server, $validated['change'], [
                'pendingKeyHash' => (string) ($validated['pendingKeyHash'] ?? ''),
                'disabled' => (bool) ($validated['disabled'] ?? false),
                'mode' => $validated['mode'] ?? null,
            ]);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Throwable $e) {
            return response()->json(['changed' => false, 'toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($this->errorMessage($e))]]);
        }

        return response()->json(['changed' => true, 'toast' => ['type' => 'success', 'title' => 'Success', 'description' => ChangeServerHostKey::SAVED_MESSAGE]]);
    }

    /**
     * Livewire TerminalAccess::toggleTerminal() (password confirmed).
     *
     * @return JsonResponse {toast}, or 422 {errors: {password}}
     */
    public function toggleTerminal(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $this->confirmPassword($request->input('password'));
        try {
            $status = ToggleServerTerminalAccess::run($server) ? 'enabled' : 'disabled';
        } catch (\Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($e->getMessage())]]);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => "Terminal access has been {$status}."]]);
    }

    /**
     * Livewire Index::pollConnectionCheck(): whether the server is functional now. POST, so that SwitchToResourceTeam
     * does not switch the team on each poll.
     */
    public function connection(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $server->settings->refresh();

        return response()->json(['functional' => (bool) $server->isFunctional()]);
    }

    /**
     * Livewire HostKey::render().
     *
     * @return array<string, mixed>
     */
    private function hostKey(Server $server): array
    {
        $settings = $server->settings;
        $mode = SshMultiplexingHelper::hostKeyCheckingMode($server);
        $instanceMode = config('constants.ssh.host_key_checking');
        $fingerprints = ServerSetting::sshHostKeyFingerprints($settings->ssh_host_key);

        return [
            'mode' => $mode,
            'instanceMode' => $instanceMode,
            'fingerprints' => $fingerprints,
            'pendingFingerprints' => ServerSetting::sshHostKeyFingerprints($settings->ssh_host_key_pending),
            'pendingKeyHash' => $settings->ssh_host_key_pending ? hash('sha256', $settings->ssh_host_key_pending) : null,
            'checkDisabled' => (bool) $settings->is_ssh_host_key_check_disabled,
            'checkMode' => $settings->is_ssh_host_key_check_enforced ? 'enforce' : 'warn',
            // The dropdown only changes something when the instance warns; an instance "enforce" or "off" decides alone.
            'showModeChoice' => $instanceMode !== 'enforce' && $instanceMode !== 'off' && ! $settings->is_ssh_host_key_check_disabled,
            'details' => count($fingerprints) > 0
                ? collect([
                    match ($settings->ssh_host_key_source) {
                        'tofu' => 'Saved on the first connection',
                        'upgrade' => 'Saved on the first connection after the Coolify upgrade',
                        'transfer' => 'Moved with the server transfer',
                        'manual' => 'Saved by a user',
                        default => 'Saved',
                    },
                    $settings->ssh_host_key_trusted_at ? 'Trusted '.$settings->ssh_host_key_trusted_at->toDateTimeString().' UTC' : null,
                ])->filter()->implode(' · ').' · '
                : 'Saved on the next connection · ',
            'modeLabel' => 'Mode: '.$mode.($mode === 'enforce' && $instanceMode !== 'enforce' ? ' (set for this server)' : ''),
        ];
    }

    private function errorMessage(\Throwable $e): string
    {
        // handleError(): the message of a rate limit.
        if ($e instanceof TooManyRequestsException) {
            return "Too many requests. Please try again in {$e->secondsUntilAvailable} seconds.";
        }

        return $e->getMessage();
    }

    /**
     * Livewire HostKey and TerminalAccess return "The provided password is incorrect." to the dialog, also while the
     * attempts are throttled (the throttle message goes to an error bag that the wire:ignore dialog does not show).
     *
     * @throws ValidationException
     */
    private function confirmPassword(mixed $password): void
    {
        if (! verifyPasswordConfirmation($password)) {
            throw ValidationException::withMessages(['password' => 'The provided password is incorrect.']);
        }
    }
}
