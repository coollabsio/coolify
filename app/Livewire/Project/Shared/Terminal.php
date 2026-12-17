<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Terminal\IssueTerminalSession;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\On;
use Livewire\Component;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

class Terminal extends Component
{
    use AuthorizesRequests;

    /** Browser event: no terminal token was issued. Payload: `message`. */
    public const SESSION_FAILED_EVENT = 'terminal-session-failed';

    /** Browser event: the page did not auto-select a target, so stop the auto-start wait. */
    public const AUTO_START_CANCELLED_EVENT = 'terminal-auto-start-cancelled';

    /** Same text for denied and unknown targets, so other teams' resources stay hidden. */
    public const NOT_ALLOWED_MESSAGE = IssueTerminalSession::NOT_ALLOWED_MESSAGE;

    public bool $hasShell = true;

    public bool $isTerminalConnected = false;

    public bool $autoStart = false;

    public string $variant = 'default';

    /**
     * Whether the selected container can be attached to (its main process keeps stdin open).
     */
    public bool $attachAvailable = false;

    /**
     * Active terminal mode: 'shell' (docker exec) or 'attach' (docker attach).
     */
    public string $terminalMode = 'shell';

    // Remembered target so the mode switch can reconnect without re-selecting a container.
    public bool $currentIsContainer = false;

    public ?string $currentIdentifier = null;

    public ?string $currentServerUuid = null;

    /**
     * Resolve the effective terminal mode. Falls back to shell whenever attach is not available.
     *
     * @return 'shell'|'attach'
     */
    public function resolveMode(?string $requestedMode): string
    {
        return IssueTerminalSession::resolveMode($requestedMode, $this->attachAvailable);
    }

    #[On('send-terminal-command')]
    public function sendTerminalCommand($isContainer, $identifier, $serverUuid, ?string $requestedMode = null): void
    {
        $result = IssueTerminalSession::run(auth()->user(), (bool) $isContainer, $identifier, $serverUuid, $requestedMode, client_ip(request()), request()->userAgent());

        if ($result['target']) {
            // Remember the target so the mode switch can reconnect without re-selecting.
            $this->currentIsContainer = (bool) $isContainer;
            $this->currentIdentifier = $identifier;
            $this->currentServerUuid = $serverUuid;
        }
        if ($result['hasShell'] !== null) {
            $this->hasShell = $result['hasShell'];
        }
        if ($result['attachAvailable'] !== null) {
            $this->attachAvailable = $result['attachAvailable'];
        }
        if ($result['mode'] !== null) {
            $this->terminalMode = $result['mode'];
        }

        if ($result['error'] !== null) {
            $this->failTerminalSession($result['error']);

            return;
        }

        $this->dispatch('send-terminal-token', $result['token']);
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

    private function failTerminalSession(string $message): void
    {
        $this->dispatch(self::SESSION_FAILED_EVENT, message: $message)->self();
    }

    /**
     * Switch between shell and console (attach) mode and reconnect to the current container.
     */
    #[On('set-terminal-mode')]
    public function setMode(string $mode): void
    {
        if (! in_array($mode, ['shell', 'attach'], true)) {
            return;
        }

        if (! $this->currentIsContainer || $this->currentIdentifier === null || $this->currentServerUuid === null) {
            return;
        }

        $this->sendTerminalCommand(true, $this->currentIdentifier, $this->currentServerUuid, $mode);
    }

    #[On('terminalConnected')]
    public function markTerminalConnected(): void
    {
        $this->isTerminalConnected = true;
    }

    #[On('terminalDisconnected')]
    public function markTerminalDisconnected(): void
    {
        $this->isTerminalConnected = false;
    }

    public function keepTerminalPageAlive(): void
    {
        $this->isTerminalConnected = true;
    }

    public function render()
    {
        return view('livewire.project.shared.terminal');
    }
}
