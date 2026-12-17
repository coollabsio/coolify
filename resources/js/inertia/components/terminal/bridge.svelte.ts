// The Svelte side of the Livewire terminal components (Project\Shared\Terminal): the `$wire` that the Alpine data
// of resources/js/terminal.js reads, the state of the mode selector, and the session start through JSON endpoints
// (Web\Terminal\*) instead of Livewire events.
import { requestJson } from '@/components/server/api';
import { toast } from '@/lib/toast';

export type TerminalConfig = { protocol: string; host: string; port: string };

export type TerminalMode = 'shell' | 'attach';

/** The answer of a session start (ContainerTerminalController::issue()). */
export type TerminalAnswer = {
    token: string | null;
    error: string | null;
    target: boolean;
    mode: TerminalMode | null;
    hasShell: boolean | null;
    attachAvailable: boolean | null;
};

/** Same text as Terminal::NOT_ALLOWED_MESSAGE for a refused request. */
const NOT_ALLOWED = 'You are not allowed to open a terminal for this resource.';

type Listener = (payload: unknown) => void;

export class TerminalBridge {
    terminalMode = $state<TerminalMode>('shell');
    hasShell = $state(true);
    attachAvailable = $state(false);
    /** Terminal::$isTerminalConnected: a session runs, so the page keeps the login session alive. */
    connected = $state(false);

    #listeners = new Map<string, Set<Listener>>();

    /** `$wire.on()`: Livewire calls the listener with the event parameters. */
    on(event: string, listener: Listener): () => void {
        const listeners = this.#listeners.get(event) ?? new Set<Listener>();
        listeners.add(listener);
        this.#listeners.set(event, listeners);

        return () => listeners.delete(listener);
    }

    emit(event: string, payload: unknown): void {
        this.#listeners.get(event)?.forEach((listener) => listener(payload));
    }

    /** `$wire.dispatch()`: the toast events of layouts/base.blade.php and the connection state of Terminal. */
    dispatch(event: string, ...params: unknown[]): void {
        if (event === 'error') {
            toast('error', 'Error', String(params[0] ?? ''));
        } else if (event === 'terminalConnected') {
            this.connected = true;
        } else if (event === 'terminalDisconnected') {
            this.connected = false;
        }
    }

    /**
     * Terminal::sendTerminalCommand() through `url`: updates the mode state first (Livewire updates the properties
     * before the events of the response), then sends the token or the failure to the terminal.
     */
    async start(url: string, data: Record<string, unknown>): Promise<TerminalAnswer | null> {
        const answer = await requestJson<TerminalAnswer>(url, { method: 'POST', data });
        if (!answer) {
            this.emit('terminal-session-failed', { message: NOT_ALLOWED });
            return null;
        }
        if (answer.hasShell !== null) {
            this.hasShell = answer.hasShell;
        }
        if (answer.attachAvailable !== null) {
            this.attachAvailable = answer.attachAvailable;
        }
        if (answer.mode !== null) {
            this.terminalMode = answer.mode;
        }
        if (answer.error !== null || !answer.token) {
            this.emit('terminal-session-failed', { message: answer.error ?? '' });
        } else {
            this.emit('send-terminal-token', [answer.token]);
        }

        return answer;
    }

    /** ExecuteContainerCommand::$dispatch('terminal-should-focus'). */
    focus(): void {
        this.emit('terminal-should-focus', {});
    }

    /** Terminal::AUTO_START_CANCELLED_EVENT: the page shows a picker, so the terminal stops waiting. */
    cancelAutoStart(): void {
        this.emit('terminal-auto-start-cancelled', {});
    }
}
