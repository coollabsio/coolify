<?php

namespace App\Actions\Terminal;

use App\Models\Server;
use App\Models\User;
use App\Services\TerminalSessionService;
use App\Support\ValidationPatterns;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Support\Facades\Gate;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * Livewire Project\Shared\Terminal::sendTerminalCommand() and its Svelte endpoints (Web\Terminal\*): checks a
 * terminal target and issues the one-time token that the browser sends to the terminal server.
 *
 * The user needs the canAccessTerminal gate and `view` on a server of the session team. The server needs terminal
 * access enabled, must not be force-disabled or transferred away, and a container must be running, with a shell in
 * shell mode.
 */
class IssueTerminalSession
{
    /** Same text for denied and unknown targets, so other teams' resources stay hidden. */
    public const NOT_ALLOWED_MESSAGE = 'You are not allowed to open a terminal for this resource.';

    /**
     * @return array{
     *     token: string|null,
     *     error: string|null,
     *     target: bool,
     *     mode: 'shell'|'attach'|null,
     *     hasShell: bool|null,
     *     attachAvailable: bool|null,
     * } `target` is true once the target passed the access checks (the mode switch reconnects to it). `mode`,
     *   `hasShell`, and `attachAvailable` are null when the checks did not get that far.
     */
    public static function run(?User $user, bool $isContainer, mixed $identifier, mixed $serverUuid, ?string $requestedMode, string $ip, ?string $userAgent): array
    {
        $result = ['token' => null, 'error' => null, 'target' => false, 'mode' => null, 'hasShell' => null, 'attachAvailable' => null];
        $fail = fn (string $message, array $state = []): array => [...$result, ...$state, 'error' => $message];

        if ($user === null) {
            return $fail(self::NOT_ALLOWED_MESSAGE);
        }

        $server = is_string($serverUuid) ? Server::ownedByCurrentTeam()->whereUuid($serverUuid)->first() : null;
        if (Gate::forUser($user)->denies('canAccessTerminal') || ! $server instanceof Server || Gate::forUser($user)->denies('view', $server)) {
            return $fail(self::NOT_ALLOWED_MESSAGE);
        }

        if (! $server->isTerminalEnabled() || $server->isForceDisabled() || $server->isTransferredAway()) {
            return $fail('Terminal access is disabled on this server.');
        }

        $result['target'] = true;

        if ($isContainer) {
            // Validate container identifier format (alphanumeric, dashes, and underscores only)
            if (! is_string($identifier) || ! ValidationPatterns::isValidContainerName($identifier)) {
                return $fail('The container name is not valid.');
            }

            // Verify the container is running on the authorized server
            if (getContainerStatus($server, $identifier) !== 'running') {
                return $fail('The container is not running.');
            }

            // Check shell availability and whether the container can be attached to.
            $hasShell = self::checkShellAvailability($server, $identifier);
            $attachAvailable = self::containerKeepsStdinOpen($server, $identifier);
            $mode = self::resolveMode($requestedMode, $attachAvailable);
            $state = ['hasShell' => $hasShell, 'attachAvailable' => $attachAvailable, 'mode' => $mode];

            // Shell mode needs a shell; console (attach) mode does not.
            if ($mode === 'shell' && ! $hasShell) {
                return $fail('No shell is available in this container.', $state);
            }
        } else {
            $mode = 'shell';
            $state = ['hasShell' => null, 'attachAvailable' => false, 'mode' => $mode];
        }

        $token = app(TerminalSessionService::class)->issue($user, $server, $isContainer ? $identifier : null, $mode, $ip, $userAgent);

        return [...$result, ...$state, 'token' => $token];
    }

    /**
     * The effective terminal mode. Falls back to shell whenever attach is not available.
     *
     * @return 'shell'|'attach'
     */
    public static function resolveMode(?string $requestedMode, bool $attachAvailable): string
    {
        if ($requestedMode === 'attach') {
            return $attachAvailable ? 'attach' : 'shell';
        }

        if ($requestedMode === 'shell') {
            return 'shell';
        }

        return $attachAvailable ? 'attach' : 'shell';
    }

    private static function checkShellAvailability(Server $server, string $container): bool
    {
        $escapedContainer = escapeshellarg($container);
        // Non-root SSH users need sudo to reach the Docker socket.
        $sudo = $server->isNonRoot() ? 'sudo ' : '';
        try {
            instant_remote_process([
                "{$sudo}docker exec {$escapedContainer} bash -c 'exit 0' 2>/dev/null || ".
                "{$sudo}docker exec {$escapedContainer} sh -c 'exit 0' 2>/dev/null",
            ], $server, no_sudo: true);

            return true;
        } catch (Throwable) {
            return false;
        }
    }

    private static function containerKeepsStdinOpen(Server $server, string $container): bool
    {
        $escapedContainer = escapeshellarg($container);
        // Non-root SSH users need sudo to reach the Docker socket.
        $sudo = $server->isNonRoot() ? 'sudo ' : '';
        try {
            $output = instant_remote_process([
                "{$sudo}docker inspect --format '{{.Config.OpenStdin}}' {$escapedContainer} 2>/dev/null",
            ], $server, false, no_sudo: true);

            return is_string($output) && str_starts_with(trim($output), 'true');
        } catch (Throwable) {
            return false;
        }
    }

    /**
     * Message for an exception on the terminal start path. Denied and missing
     * resources get the same text, so the message does not reveal other teams' data.
     */
    public static function sessionFailureMessage(Throwable $exception): string
    {
        $isDenied = $exception instanceof AuthorizationException
            || $exception instanceof ModelNotFoundException
            || ($exception instanceof HttpExceptionInterface && in_array($exception->getStatusCode(), [403, 404], true));

        if ($isDenied) {
            return self::NOT_ALLOWED_MESSAGE;
        }

        return $exception->getMessage() ?: 'Could not start the terminal session.';
    }
}
