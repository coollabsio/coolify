// The link between a terminal page and its TerminalSession: the mode state of the container (Terminal::$terminalMode,
// $hasShell, $attachAvailable), the connection state, and the session start through the JSON endpoints
// (Web\Terminal\*). The session registers its TerminalController here; the page and the toolbar call the bridge.
import type { TerminalController } from '../../../terminal-core';
import { requestJson } from '@/components/server/api';

export type TerminalConfig = { protocol: string; host: string; port: string };

export type TerminalMode = 'shell' | 'attach';

export type TerminalModeDetail = { attachAvailable: boolean; hasShell: boolean; mode: TerminalMode };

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

export class TerminalBridge {
    terminalMode = $state<TerminalMode>('shell');
    hasShell = $state(true);
    attachAvailable = $state(false);
    /** Terminal::$isTerminalConnected: a session runs, so the page keeps the login session alive. */
    connected = $state(false);

    /** The toolbar: the mode of the session that just got its token. */
    onModeApplied: ((detail: TerminalModeDetail) => void) | null = null;
    /** The toolbar: a session start was requested. */
    onStarting: (() => void) | null = null;
    /** The server page: the WebSocket (re)opened. */
    onWebSocketReady: (() => void) | null = null;

    #session: TerminalController | null = null;

    /** TerminalSession registers its controller on mount; returns the unregister. */
    attach(session: TerminalController): () => void {
        this.#session = session;

        return () => {
            if (this.#session === session) {
                this.#session = null;
            }
        };
    }

    modeApplied(): void {
        this.onModeApplied?.({ attachAvailable: this.attachAvailable, hasShell: this.hasShell, mode: this.terminalMode });
    }

    /**
     * Terminal::sendTerminalCommand() through `url`: updates the mode state first (Livewire updates the properties
     * before the events of the response), then gives the token or the failure to the terminal.
     */
    async start(url: string, data: Record<string, unknown>): Promise<TerminalAnswer | null> {
        const answer = await requestJson<TerminalAnswer>(url, { method: 'POST', data });
        if (!answer) {
            this.#session?.failTerminalSessionStart(NOT_ALLOWED);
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
            this.#session?.failTerminalSessionStart(answer.error ?? '');
        } else {
            this.#session?.receiveToken(answer.token);
        }

        return answer;
    }

    /** The `terminal-starting` window event of the Livewire pages: a target or a mode was chosen. */
    beginSessionStart(): void {
        this.#session?.beginTerminalSessionStart();
        this.#session?.setTerminalTheme(localStorage.getItem('coolify-console-theme') ?? 'system');
        this.onStarting?.();
    }

    /** The `terminal-theme-change` window event of the Livewire pages. */
    setTheme(theme: string): void {
        this.#session?.setTerminalTheme(theme);
    }

    /** ExecuteContainerCommand::$dispatch('terminal-should-focus'). */
    focus(): void {
        this.#session?.focusWhenReady();
    }

    /** Terminal::AUTO_START_CANCELLED_EVENT: the page shows a picker, so the terminal stops waiting. */
    cancelAutoStart(): void {
        this.#session?.cancelTerminalAutoStart();
    }
}
