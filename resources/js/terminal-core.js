// The framework-free terminal: xterm, the terminal WebSocket (token handshake, keepalive, reconnect), the session
// timer, console (attach) mode, fullscreen, copy and paste. The Alpine component of the Livewire terminal
// (terminal.js) and the Svelte terminal (inertia/components/terminal/TerminalSession.svelte) wrap it.
import {
    MAX_TERMINAL_SESSION_SECONDS,
    terminalSessionRemainingLabel,
    terminalSessionTimerClass,
} from './terminal-session-timer.js';
import {
    TERMINAL_CONNECT_TIMEOUT_MS,
    TERMINAL_CONNECTION_ERRORS,
    isTerminalOutputFrame,
    isTerminalSessionEndedNotice,
    isTerminalStartupRejection,
    resolveTerminalCloseOutcome,
    terminalSessionStartMethods,
} from './terminal-connection.js';
import { isTerminalTheme, refreshSystemTerminalTheme, terminalTheme, terminalThemeNames } from './terminal-themes.js';

export const TERMINAL_RECONNECT = Object.freeze({
    maxAttempts: 10,
    baseDelayMs: 1000,
    maxDelayMs: 30000,
    /** Open timeout of a reconnect; the first attempt waits TERMINAL_CONNECT_TIMEOUT_MS. */
    connectTimeoutMs: 10000,
});

export const TERMINAL_KEEPALIVE = Object.freeze({
    intervalMs: 30000,
    /** 5 seconds longer than the ping interval. */
    pingTimeoutMs: 35000,
    maxMissedHeartbeats: 3,
    /** Ping timeout after the tab becomes visible again. */
    visibilityProbeMs: 5000,
});

/** Pause the server output above this many unfinished xterm writes; resume at half of it. */
export const TERMINAL_MAX_PENDING_WRITES = 5;

export const TERMINAL_CONSOLE_HISTORY_LIMIT = 50;

const TERMINAL_CONTROL_SEQUENCES = Object.freeze({
    arrowUp: '\x1b[A',
    arrowDown: '\x1b[B',
    arrowRight: '\x1b[C',
    arrowLeft: '\x1b[D',
    tab: '\t',
    escape: '\x1b',
    ctrlC: '\x03',
    ctrlD: '\x04',
    ctrlBackslash: '\x1c',
    ctrlS: '\x13',
    ctrlZ: '\x1a',
});

export function logTerminal(level, message, ...context) {
    let enabled = Boolean(import.meta.env?.DEV);
    try {
        enabled ||= localStorage.getItem('coolify-terminal-debug') === '1';
    } catch (_) {
        // No browser storage: debug stays off.
    }
    if (enabled) {
        console[level](message, ...context);
    }
}

/**
 * The WebSocket URL of the terminal server: the page host on port 6002 (no port when the page has none),
 * overridden by the `constants.terminal.*` config of the instance.
 *
 * @param {{ protocol: string, hostname: string, port: string }} location
 * @param {{ protocol?: string, host?: string, port?: string|number }} config
 */
export function terminalWebSocketUrl(location, config = {}) {
    const protocol = config.protocol || (location.protocol === 'https:' ? 'wss' : 'ws');
    const host = config.host || location.hostname;
    let port = location.port ? ':6002' : '';
    if (config.port) {
        port = `:${config.port}`;
    }

    return `${protocol}://${host}${port}/terminal/ws`;
}

/** Exponential backoff with up to one second of jitter, capped at 30 seconds. */
export function terminalReconnectDelay(reconnectAttempts, random = Math.random()) {
    return Math.min(
        TERMINAL_RECONNECT.baseDelayMs * Math.pow(2, reconnectAttempts) + random * 1000,
        TERMINAL_RECONNECT.maxDelayMs,
    );
}

/**
 * The kind of a text frame from the terminal server. PTY output arrives as binary frames instead
 * (isTerminalOutputFrame), so output can never be read as one of these.
 *
 * @returns {'pong'|'pty-ready'|'unprocessable'|'pty-exited'|'session-ended'|'startup-rejected'|'unknown'}
 */
export function terminalControlMessageKind(data) {
    if (data === 'pong' || data === 'pty-ready' || data === 'unprocessable' || data === 'pty-exited') {
        return data;
    }
    if (isTerminalSessionEndedNotice(data)) {
        return 'session-ended';
    }
    if (isTerminalStartupRejection(data)) {
        return 'startup-rejected';
    }

    return 'unknown';
}

/** Whether xterm should ask the server to pause or resume output after a write finished. */
export function terminalFlowControl(pendingWrites, paused, maxPendingWrites = TERMINAL_MAX_PENDING_WRITES) {
    if (pendingWrites > maxPendingWrites && !paused) {
        return 'pause';
    }
    if (pendingWrites <= Math.floor(maxPendingWrites / 2) && paused) {
        return 'resume';
    }

    return null;
}

/** The bytes of a key of the mobile key row (`ESC`, `tab`, `^C`, …), or undefined. */
export function terminalControlSequence(name) {
    return Object.hasOwn(TERMINAL_CONTROL_SEQUENCES, name) ? TERMINAL_CONTROL_SEQUENCES[name] : undefined;
}

/** A character key of the mobile key row with the sticky ctrl or alt modifier applied. */
export function terminalKeyInput(key, modifier) {
    if (modifier === 'ctrl') {
        return String.fromCharCode(key.toUpperCase().charCodeAt(0) & 31);
    }
    if (modifier === 'alt') {
        return `\x1b${key}`;
    }

    return key;
}

/** Console mode sends one printable line to the process stdin, never terminal control bytes. */
export function isSendableConsoleLine(command) {
    return command.trim() !== '' && !/[\x00-\x1f\x7f]/.test(command);
}

/**
 * A paste into the console command box. Text without a line break pastes normally (null). One non-empty line
 * is appended to the command; more lines wait for Enter, the current command prefixed to the first line.
 *
 * @returns {null | { command: string, pendingLines: string[] }}
 */
export function consolePaste(text, command) {
    if (!/[\r\n]/.test(text)) {
        return null;
    }

    const lines = text.split(/\r?\n|\r/).filter((line) => line.trim() !== '');
    if (lines.length === 0) {
        return { command, pendingLines: [] };
    }
    if (lines.length === 1) {
        return { command: command + lines[0], pendingLines: [] };
    }
    if (command.trim() !== '') {
        lines[0] = command + lines[0];
    }

    return { command: '', pendingLines: lines };
}

/**
 * Arrow up (-1) or down (+1) in the console history. Index -1 means "not browsing"; one past the newest entry
 * is the empty command.
 *
 * @returns {null | { index: number, command: string }}
 */
export function recallConsoleHistory(history, index, direction) {
    if (history.length === 0) {
        return null;
    }
    const start = index === -1 ? history.length : index;
    const next = Math.max(0, Math.min(history.length, start + direction));

    return { index: next, command: next >= history.length ? '' : history[next] };
}

/** The text next to the spinner while no session runs. */
export function terminalLoadingLabel({ connectionState, reconnectAttempts, starting }) {
    if (connectionState === 'reconnecting') {
        return `reconnecting… (attempt ${reconnectAttempts})`;
    }
    if (starting || connectionState === 'connecting') {
        return 'connecting…';
    }

    return 'choose a container to start a session';
}

/**
 * The state that the terminal markup shows. The host passes it to the controller, made reactive the host's way
 * (Alpine data or Svelte `$state`); the controller writes every change through it.
 */
export function createTerminalState() {
    let selectedTheme = 'system';
    try {
        const saved = localStorage.getItem('coolify-console-theme');
        selectedTheme = isTerminalTheme(saved) ? saved : 'system';
    } catch (_) {
        // No browser storage: use the system theme.
    }

    return {
        fullscreen: false,
        terminalActive: false,
        starting: false,
        message: '(connection closed)',
        // 'connecting', 'connected', 'disconnected', 'reconnecting'
        connectionState: 'disconnected',
        reconnectAttempts: 0,
        // Shown instead of "connecting…" once a connection or session start failed.
        connectionError: null,
        mobileToolbarCollapsed: false,
        terminalModifier: null,
        // Console (attach) mode: line-oriented command input, like a game-server panel.
        consoleCommand: '',
        // Lines from a multi-line paste, waiting for the user to confirm with Enter.
        consolePendingLines: [],
        consoleSentFlash: false,
        consoleForegroundColor: '#ffffff',
        keyboardInset: 0,
        keyboardAnchorTop: 0,
        terminalSessionRemainingSeconds: null,
        selectedTheme,
    };
}

const STATE_KEYS = Object.keys(createTerminalState());

/**
 * @typedef {object} TerminalControllerOptions
 * @property {ReturnType<typeof createTerminalState>} state Reactive state of the host.
 * @property {{ root: () => HTMLElement|undefined, wrapper: () => HTMLElement|undefined, terminal: () => HTMLElement|null|undefined, consoleInput: () => HTMLInputElement|undefined }} elements
 *     `root` is #terminal-container, `wrapper` the element that goes fullscreen, `terminal` the xterm host (#terminal).
 * @property {(options: object) => { term: any, fitAddon: any }} createXterm
 * @property {(callback: () => void) => void} nextTick Runs after the host rendered the latest state.
 * @property {() => boolean} isConsoleMode Whether the session is in console (attach) mode.
 * @property {() => object} [getConfig] The `constants.terminal.*` config (protocol, host, port).
 * @property {boolean} [autoStart] A session is requested without a user action; wait for it from the start.
 * @property {(message: string) => void} [onError] Show an error toast.
 * @property {() => void} [onConnected] A PTY is ready.
 * @property {() => void} [onDisconnected] The PTY ended or the connection was lost.
 * @property {() => void} [onWebSocketReady] The WebSocket (re)opened.
 * @property {() => void} [onConsoleModeApplied] A token arrived and the console mode was applied.
 */

export class TerminalController {
    /** @param {TerminalControllerOptions} options */
    constructor(options) {
        this.options = options;
        this.state = options.state;

        this.term = null;
        this.fitAddon = null;
        this.socket = null;
        this.commandBuffer = '';
        this.pendingWrites = 0;
        this.paused = false;
        this.keepAliveInterval = null;
        this.reconnectInterval = null;
        this.connectionTimeoutId = null;
        // Set when the server rejected authentication; disables automatic reconnects.
        this.authRejected = false;
        this.sessionStartTimeoutId = null;
        this.lastPingTime = null;
        this.pingTimeoutId = null;
        this.heartbeatMissed = 0;
        // A token issued before the WebSocket was ready.
        this.pendingCommand = null;
        this.resizeObserver = null;
        this.resizeTimeout = null;
        // Size last sent to the current PTY. The server starts each PTY at 80x30.
        this.ptySize = null;
        // Visibility handling: prevent disconnects when the tab loses focus.
        this.isDocumentVisible = true;
        this.wasConnectedBeforeHidden = false;
        this.consoleHistory = [];
        this.consoleHistoryIndex = -1;
        this.consoleSentFlashTimeout = null;
        this.keyboardViewportHeight = 0;
        this.keyboardViewportWidth = 0;
        this.keyboardInsetSettleTimeout = null;
        // Inline style snapshots for ancestors unlocked while fullscreen (no DOM reparenting).
        this.fullscreenAncestorPatches = null;
        this.pageScrollLocked = false;
        this.scrollLockY = 0;
        this.scrollLockStyles = null;
        this.preventPageScrollHandler = null;
        this.themeObserver = null;
        this.initialConnectTimeout = null;
        // Set once the host tears the terminal down; nothing may open a socket after it.
        this.destroyed = false;
        this.terminalSessionStartedAt = null;
        this.terminalSessionCountdownInterval = null;
        this.watchedTerminalActive = false;
        this.terminalActiveWatchQueued = false;

        this.updateKeyboardInset = this.updateKeyboardInset.bind(this);
        this.syncKeyboardInset = this.syncKeyboardInset.bind(this);
        this.handleVisibilityChange = this.handleVisibilityChange.bind(this);
        this.handleBeforeUnload = () => this.cleanup();
        this.handleWindowResize = () => this.resizeTerminal();
    }

    get terminalActive() {
        return this.state.terminalActive;
    }

    /** Runs `onTerminalActiveChanged` once the value settled, like Alpine `$watch`. */
    set terminalActive(active) {
        this.state.terminalActive = active;
        if (this.terminalActiveWatchQueued) {
            return;
        }
        this.terminalActiveWatchQueued = true;
        queueMicrotask(() => {
            this.terminalActiveWatchQueued = false;
            const current = this.state.terminalActive;
            if (current !== this.watchedTerminalActive) {
                this.watchedTerminalActive = current;
                this.onTerminalActiveChanged(current);
            }
        });
    }

    nextTick(callback) {
        this.options.nextTick(callback);
    }

    notifyError(message) {
        this.options.onError?.(message);
    }

    element(name) {
        return this.options.elements[name]?.() ?? null;
    }

    mount() {
        this.starting = this.options.autoStart === true;
        // Auto-start requests a token without a user action. If no token or error
        // arrives, the session-start timeout ends "connecting…" with an error.
        if (this.starting) {
            this.armTerminalSessionStartTimeout();
        }
        this.updateKeyboardInset();
        window.visualViewport?.addEventListener('resize', this.syncKeyboardInset);
        window.visualViewport?.addEventListener('scroll', this.syncKeyboardInset);
        window.addEventListener('resize', this.syncKeyboardInset);
        this.themeObserver = new MutationObserver(() => {
            if (this.selectedTheme === 'system') {
                refreshSystemTerminalTheme();
                this.setTerminalTheme('system');
            }
        });
        this.themeObserver.observe(document.documentElement, {
            attributes: true,
            attributeFilter: ['class', 'data-theme', 'style'],
        });

        // Recover if a previous portal build left the terminal on <body>.
        this.nextTick(() => this.salvageStrayFullscreenNodes());

        this.setupTerminal();

        // Add a small delay for initial connection to ensure everything is ready
        this.initialConnectTimeout = setTimeout(() => {
            this.initialConnectTimeout = null;
            this.initializeWebSocket();
        }, 100);

        this.setupTerminalEventListeners();

        // Leaving with wire:navigate or a client-side page change runs destroy(). A full page unload does not.
        window.addEventListener('beforeunload', this.handleBeforeUnload);

        // Handle visibility changes to prevent disconnects when tab loses focus
        document.addEventListener('visibilitychange', this.handleVisibilityChange);

        window.onresize = this.handleWindowResize;

        // Set up ResizeObserver for more reliable terminal resizing
        if (window.ResizeObserver) {
            this.resizeObserver = new ResizeObserver(() => {
                // Debounce resize calls to avoid performance issues
                clearTimeout(this.resizeTimeout);
                this.resizeTimeout = setTimeout(() => {
                    this.resizeTerminal();
                }, 50);
            });
        }
    }

    /** Coolify issued a single-use terminal token for the requested session. */
    receiveToken(token) {
        // A token requested before the rejection arrived must not reconnect;
        // only a user-initiated start (beginTerminalSessionStart) retries.
        if (this.authRejected) {
            logTerminal('warn', '[Terminal] Ignoring terminal token after authentication was rejected.');
            return;
        }
        this.applyConsoleMode();
        this.beginTerminalSessionStart();
        this.sendCommandWhenReady({ terminalToken: token });
    }

    /** Focus the terminal (or the console command box) once a session runs. */
    focusWhenReady() {
        const focusWhenReady = () => {
            if (this.terminalActive && this.term) {
                this.focusActiveInput();
            } else {
                setTimeout(focusWhenReady, 100);
            }
        };
        focusWhenReady();
    }

    onTerminalActiveChanged(active) {
        if (!active && this.keepAliveInterval) {
            clearInterval(this.keepAliveInterval);
        }
        this.nextTick(() => {
            const wrapper = this.element('wrapper');
            if (!wrapper) {
                return;
            }
            if (active) {
                wrapper.style.removeProperty('display');
                this.resizeTerminal();

                // Start observing terminal wrapper for resize changes
                this.resizeObserver?.observe(wrapper);
            } else {
                if (this.element('terminal')?.dataset.terminalStyle === 'application') {
                    wrapper.style.removeProperty('display');
                } else {
                    wrapper.style.display = 'none';
                }

                // Stop observing when terminal is inactive
                this.resizeObserver?.disconnect();
            }
        });
    }

    /** Leave the page: end the process, close the socket, leave fullscreen. Safe to call more than once. */
    cleanup() {
        if (this.socket) {
            const socket = this.socket;
            this.checkIfProcessIsRunningAndKillIt();
            this.socket = null;
            socket.onopen = null;
            socket.onmessage = null;
            socket.onerror = null;
            socket.onclose = null;
            socket.close(1000, 'Client cleanup');
        }
        clearTimeout(this.initialConnectTimeout);
        this.initialConnectTimeout = null;
        window.visualViewport?.removeEventListener('resize', this.syncKeyboardInset);
        window.visualViewport?.removeEventListener('scroll', this.syncKeyboardInset);
        window.removeEventListener('resize', this.syncKeyboardInset);
        clearTimeout(this.keyboardInsetSettleTimeout);
        this.clearAllTimers();
        this.clearSessionStartTimeout();
        this.connectionState = 'disconnected';
        this.pendingCommand = null;
        this.resetTerminalSessionCountdown();
        this.exitFullscreen();
        this.unlockPageScroll();

        if (this.resizeObserver) {
            this.resizeObserver.disconnect();
            this.resizeObserver = null;
        }

        if (this.resizeTimeout) {
            clearTimeout(this.resizeTimeout);
        }
    }

    /** The terminal element left the page (Alpine `destroy`, also on wire:navigate). */
    destroy() {
        this.destroyed = true;
        this.cleanup();
        this.themeObserver?.disconnect();
        window.removeEventListener('beforeunload', this.handleBeforeUnload);
        document.removeEventListener('visibilitychange', this.handleVisibilityChange);
        if (window.onresize === this.handleWindowResize) {
            window.onresize = null;
        }
    }

    /**
     * Tear everything down when the host unmounts without a page load (a client-side page change): no reconnect,
     * no error toast for a socket that is still connecting, and no listener left behind.
     */
    dispose() {
        this.authRejected = true;
        this.destroy();
        this.term?.dispose();
    }

    clearAllTimers() {
        if (this.keepAliveInterval) {
            clearInterval(this.keepAliveInterval);
        }
        [this.reconnectInterval, this.connectionTimeoutId, this.pingTimeoutId, this.resizeTimeout]
            .forEach((timer) => timer && clearTimeout(timer));
        if (this.terminalSessionCountdownInterval) {
            clearInterval(this.terminalSessionCountdownInterval);
        }
        this.keepAliveInterval = null;
        this.reconnectInterval = null;
        this.connectionTimeoutId = null;
        this.pingTimeoutId = null;
        this.resizeTimeout = null;
        this.terminalSessionCountdownInterval = null;
    }

    resetTerminalSessionCountdown() {
        if (this.terminalSessionCountdownInterval) {
            clearInterval(this.terminalSessionCountdownInterval);
        }

        this.terminalSessionStartedAt = null;
        this.terminalSessionRemainingSeconds = null;
        this.terminalSessionCountdownInterval = null;
    }

    startTerminalSessionCountdown() {
        this.resetTerminalSessionCountdown();
        this.terminalSessionStartedAt = Date.now();
        this.updateTerminalSessionCountdown();
        this.terminalSessionCountdownInterval = setInterval(() => {
            this.updateTerminalSessionCountdown();
        }, 1000);
    }

    updateTerminalSessionCountdown() {
        if (!this.terminalSessionStartedAt) {
            this.terminalSessionRemainingSeconds = null;
            return;
        }

        const elapsedSeconds = (Date.now() - this.terminalSessionStartedAt) / 1000;
        this.terminalSessionRemainingSeconds = Math.max(0, MAX_TERMINAL_SESSION_SECONDS - elapsedSeconds);
    }

    terminalSessionRemainingLabel() {
        return terminalSessionRemainingLabel(this.terminalSessionRemainingSeconds);
    }

    terminalSessionTimerClass() {
        return terminalSessionTimerClass(this.terminalSessionRemainingSeconds);
    }

    setTerminalTheme(themeName) {
        if (!isTerminalTheme(themeName)) {
            logTerminal('warn', '[Terminal Theme] Unknown theme', {
                requestedTheme: themeName,
                availableThemes: terminalThemeNames(),
            });
            return;
        }

        logTerminal('log', '[Terminal Theme] Applying theme', this.terminalThemeDebugSnapshot(themeName));

        if (themeName === 'system') {
            refreshSystemTerminalTheme();
        }

        this.selectedTheme = themeName;
        localStorage.setItem('coolify-console-theme', themeName);

        if (this.term) {
            const cursorBlink = this.term.options.cursorBlink;
            this.term.options.cursorBlink = false;
            this.term.options.theme = { ...terminalTheme(themeName) };
            this.syncConsoleForeground();
            this.term.refresh(0, Math.max(0, this.term.rows - 1));

            requestAnimationFrame(() => {
                if (!this.term) {
                    return;
                }

                this.term.options.cursorBlink = cursorBlink;
                this.term.refresh(0, Math.max(0, this.term.rows - 1));
                this.focusActiveInput();
                logTerminal('log', '[Terminal Theme] Theme applied', this.terminalThemeDebugSnapshot(themeName));
            });
        }
    }

    terminalThemeDebugSnapshot(themeName) {
        const shell = this.element('root')?.closest('.application-console-shell');
        const viewport = this.term?.element?.querySelector('.xterm-viewport');
        const screen = this.term?.element?.querySelector('.xterm-screen');

        return {
            requestedTheme: themeName,
            selectedTheme: this.selectedTheme,
            terminalExists: Boolean(this.term),
            terminalOpened: Boolean(this.term?.element),
            terminalActive: this.terminalActive,
            connectionState: this.connectionState,
            shellTheme: shell?.dataset.consoleTheme,
            shellBackground: shell ? getComputedStyle(shell).background : null,
            shellThemeBackground: shell ? getComputedStyle(shell).getPropertyValue('--console-theme-background') : null,
            shellThemeOpacity: shell ? getComputedStyle(shell).getPropertyValue('--console-theme-opacity') : null,
            shellPseudoBackground: shell ? getComputedStyle(shell, '::before').background : null,
            viewportBackground: viewport ? getComputedStyle(viewport).background : null,
            screenBackground: screen ? getComputedStyle(screen).background : null,
            xtermBackground: this.term?.options.theme?.background,
            xtermForeground: this.term?.options.theme?.foreground,
            xtermCursor: this.term?.options.theme?.cursor,
        };
    }

    resetTerminal() {
        if (this.term) {
            this.notifyError('Terminal websocket connection lost. Reconnecting...');
            // Preserve scrollback so the user keeps the context of their previous
            // session. Print a visible marker so they know where the disconnect
            // happened. Old PTY shell state cannot be restored — this is purely
            // a visual carry-over.
            try {
                const stamp = new Date().toLocaleTimeString();
                this.term.write(`\r\n\x1b[33m── Connection lost at ${stamp}, reconnecting... ──\x1b[0m\r\n`);
            } catch (_) {
                // ignore — terminal not ready to receive writes
            }
            this.pendingWrites = 0;
            this.paused = false;
            this.commandBuffer = '';
            this.pendingCommand = null;
            this.resetTerminalSessionCountdown();

            this.options.onDisconnected?.();

            // Force a refresh
            this.nextTick(() => {
                this.resizeTerminal();
                this.focusActiveInput();
            });
        }
    }

    setupTerminal() {
        const terminalElement = this.element('terminal');
        if (terminalElement) {
            // The Back button restores the page from the Livewire history snapshot, with the old xterm in it.
            terminalElement.replaceChildren();
            const isApplicationConsole = terminalElement.dataset.terminalStyle === 'application';
            const { term, fitAddon } = this.options.createXterm({
                cols: 80,
                rows: 30,
                fontFamily: '"Geist Mono", "SFMono-Regular", Menlo, Monaco, Consolas, "Liberation Mono", monospace, "Powerline Extra Symbols"',
                fontSize: isApplicationConsole ? 13 : 14,
                fontWeight: isApplicationConsole ? 550 : 'normal',
                fontWeightBold: 700,
                lineHeight: isApplicationConsole ? 1.15 : 1,
                cursorBlink: true,
                cursorStyle: 'block',
                rendererType: 'canvas',
                disableStdin: false,
                scrollback: 5000,
                theme: isApplicationConsole
                    ? terminalTheme(this.selectedTheme) ?? terminalTheme('system')
                    : undefined,
            });
            this.term = term;
            this.fitAddon = fitAddon;
            this.syncConsoleForeground();
            this.nextTick(() => {
                this.resizeTerminal();
            });
        }
    }

    initializeWebSocket() {
        if (this.destroyed) {
            return;
        }

        if (this.socket && this.socket.readyState !== WebSocket.CLOSED) {
            logTerminal('log', '[Terminal] WebSocket already connecting/connected, skipping');
            return; // Already connecting or connected
        }

        this.connectionState = 'connecting';
        this.clearAllTimers();

        const url = terminalWebSocketUrl(window.location, this.options.getConfig?.() ?? {});
        logTerminal('log', `[Terminal] Attempting connection to: ${url}`);

        try {
            this.socket = new WebSocket(url);
            // PTY output arrives in binary frames; text frames are control messages.
            this.socket.binaryType = 'arraybuffer';

            // Set connection timeout - increased for initial connection
            const timeoutMs = this.reconnectAttempts === 0 ? TERMINAL_CONNECT_TIMEOUT_MS : TERMINAL_RECONNECT.connectTimeoutMs;
            this.connectionTimeoutId = setTimeout(() => {
                if (this.connectionState === 'connecting') {
                    logTerminal('error', `[Terminal] Connection timeout after ${timeoutMs}ms`);
                    if (this.isTerminalSessionPending()) {
                        this.failTerminalConnection(TERMINAL_CONNECTION_ERRORS.timeout);
                    }
                    // The resulting close event schedules the (bounded) reconnect.
                    this.socket.close();
                }
            }, timeoutMs);

            this.socket.onopen = this.handleSocketOpen.bind(this);
            this.socket.onmessage = this.handleSocketMessage.bind(this);
            this.socket.onerror = this.handleSocketError.bind(this);
            this.socket.onclose = this.handleSocketClose.bind(this);
        } catch (error) {
            logTerminal('error', '[Terminal] Failed to create WebSocket:', error);
            this.handleConnectionError(`Failed to create WebSocket connection: ${error.message}`);
        }
    }

    handleSocketOpen() {
        logTerminal('log', '[Terminal] WebSocket connection established.');
        this.connectionState = 'connected';
        this.reconnectAttempts = 0;
        this.heartbeatMissed = 0;
        this.lastPingTime = Date.now();

        if (this.connectionTimeoutId) {
            clearTimeout(this.connectionTimeoutId);
            this.connectionTimeoutId = null;
        }

        // Flush a token that was issued before the WebSocket was ready. Issued
        // tokens are single-use and must never be replayed after a reconnect.
        if (this.pendingCommand) {
            this.sendMessage(this.pendingCommand);
            this.pendingCommand = null;
            this.connectionError = null;
            this.starting = true;
        }

        // (Re)start application-level keepalive on every successful connect.
        // Server-side WebSocket protocol pings are the primary heartbeat; this
        // adds a JSON-level ping in case the server-side is older or restarting.
        if (!this.keepAliveInterval) {
            this.keepAliveInterval = setInterval(this.keepAlive.bind(this), TERMINAL_KEEPALIVE.intervalMs);
        }

        this.resetPingTimeout();

        this.options.onWebSocketReady?.();
    }

    handleSocketError(error) {
        logTerminal('error', '[Terminal] WebSocket error:', error);
        logTerminal('error', '[Terminal] WebSocket state:', this.socket ? this.socket.readyState : 'No socket');
        logTerminal('error', '[Terminal] Connection attempt:', this.reconnectAttempts + 1);
        // Browsers always follow an error event with a close event, which
        // schedules the reconnect. Only surface the failure here.
        if (this.isTerminalSessionPending()) {
            this.failTerminalConnection(TERMINAL_CONNECTION_ERRORS.connectionFailed);
        }
    }

    handleSocketClose(event) {
        logTerminal('warn', `[Terminal] WebSocket connection closed. Code: ${event.code}, Reason: ${event.reason || 'No reason provided'}`);
        logTerminal('log', '[Terminal] Was clean close:', event.code === 1000);
        logTerminal('log', '[Terminal] Connection attempt:', this.reconnectAttempts + 1);

        const outcome = resolveTerminalCloseOutcome({
            code: event.code,
            sessionPending: this.isTerminalSessionPending(),
            reconnectAttempts: this.reconnectAttempts,
            maxReconnectAttempts: TERMINAL_RECONNECT.maxAttempts,
        });

        this.connectionState = 'disconnected';
        this.clearAllTimers();
        this.resetTerminalSessionCountdown();

        if (outcome.authRejected) {
            // Reconnecting would be rejected again; wait for a reload or a new session request.
            logTerminal('error', '[Terminal] Server rejected terminal authentication:', event.reason);
            this.authRejected = true;
            this.pendingCommand = null;
            if (this.terminalActive) {
                this.exitFullscreen();
                this.terminalActive = false;
                this.options.onDisconnected?.();
            }
            this.failTerminalConnection(outcome.error, { override: true });
            return;
        }

        // Only reset terminal and reconnect if it wasn't a clean close
        if (event.code !== 1000) {
            // Don't show terminal reset message on first connection attempt
            if (this.reconnectAttempts > 0) {
                this.resetTerminal();
                this.message = '(connection closed)';
                this.terminalActive = false;
            }
            if (outcome.error) {
                this.failTerminalConnection(outcome.error);
            }
            this.scheduleReconnect();
        }
    }

    handleConnectionError(reason) {
        logTerminal('error', `[Terminal] Connection error: ${reason} (attempt ${this.reconnectAttempts + 1})`);
        this.connectionState = 'disconnected';

        if (this.isTerminalSessionPending() || this.reconnectAttempts >= 2) {
            this.failTerminalConnection(TERMINAL_CONNECTION_ERRORS.connectionFailed);
        }

        this.scheduleReconnect();
    }

    /** Reconnect immediately for a user-requested session if the socket is closed. */
    ensureWebSocketConnection() {
        if (this.socket && this.socket.readyState !== WebSocket.CLOSED) {
            return;
        }

        if (this.reconnectInterval) {
            clearTimeout(this.reconnectInterval);
            this.reconnectInterval = null;
        }
        this.reconnectAttempts = 0;
        this.initializeWebSocket();
    }

    reloadTerminalPage() {
        window.location.reload();
    }

    scheduleReconnect() {
        if (this.authRejected) {
            return;
        }

        if (this.reconnectAttempts >= TERMINAL_RECONNECT.maxAttempts) {
            logTerminal('error', '[Terminal] Max reconnection attempts reached');
            this.message = '(connection failed - max retries exceeded)';
            this.failTerminalConnection(TERMINAL_CONNECTION_ERRORS.connectionFailed);
            return;
        }

        if (this.reconnectInterval) {
            return; // A reconnect is already scheduled.
        }

        this.connectionState = 'reconnecting';

        const delay = terminalReconnectDelay(this.reconnectAttempts);

        logTerminal('warn', `[Terminal] Scheduling reconnect attempt ${this.reconnectAttempts + 1} in ${delay}ms`);

        this.reconnectInterval = setTimeout(() => {
            this.reconnectInterval = null;
            this.reconnectAttempts++;
            this.initializeWebSocket();
        }, delay);
    }

    sendMessage(message) {
        if (this.socket && this.socket.readyState === WebSocket.OPEN) {
            this.socket.send(JSON.stringify(message));
        } else {
            logTerminal('warn', '[Terminal] WebSocket not ready, message not sent:', message);
        }
    }

    sendCommandWhenReady(message) {
        if (this.isWebSocketReady()) {
            this.sendMessage(message);
        } else {
            this.pendingCommand = message;
        }
    }

    isConsoleMode() {
        return this.options.isConsoleMode() === true;
    }

    /** Focus the console command box in attach mode, otherwise the xterm. */
    focusActiveInput() {
        if (this.isConsoleMode()) {
            this.element('consoleInput')?.focus();
        } else {
            this.term?.focus();
        }
    }

    /** Keep the xterm read-only while in console mode and reset its command history. */
    applyConsoleMode() {
        const consoleMode = this.isConsoleMode();
        if (this.term) {
            this.term.options.disableStdin = consoleMode;
            this.term.options.cursorBlink = !consoleMode;
            // The output cannot take input, so do not draw a cursor in it.
            this.term.options.cursorInactiveStyle = consoleMode ? 'none' : 'outline';
        }
        if (consoleMode) {
            this.loadConsoleHistory();
            this.nextTick(() => this.element('consoleInput')?.focus());
        }
        this.options.onConsoleModeApplied?.();
    }

    loadConsoleHistory() {
        // Keep commands in this connection only: names can be reused, and
        // localStorage is shared by users and teams on the same browser.
        this.consoleHistory = [];
        this.consoleHistoryIndex = -1;
        this.consoleCommand = '';
        this.consolePendingLines = [];
        try {
            for (let index = localStorage.length - 1; index >= 0; index--) {
                const key = localStorage.key(index);
                if (key?.startsWith('coolify-console-history:')) {
                    localStorage.removeItem(key);
                }
            }
        } catch (_) {
            // History does not depend on browser storage being available.
        }
    }

    /** Text color of the command box: the foreground of the active terminal theme. */
    syncConsoleForeground() {
        this.consoleForegroundColor = this.term?.options.theme?.foreground || '#ffffff';
    }

    canSubmitConsoleCommand() {
        return this.consolePendingLines.length > 0 || this.consoleCommand.trim() !== '';
    }

    /** Send one printable command line to the process stdin, never terminal control bytes. */
    sendConsoleLine(command) {
        if (!isSendableConsoleLine(command)) {
            return false;
        }
        this.sendMessage({ message: `${command}\n` });

        if (this.consoleHistory[this.consoleHistory.length - 1] !== command) {
            this.consoleHistory.push(command);
            this.consoleHistory = this.consoleHistory.slice(-TERMINAL_CONSOLE_HISTORY_LIMIT);
        }

        return true;
    }

    submitConsoleCommand() {
        if (!this.terminalActive || !this.isConsoleMode()) {
            return;
        }

        const lines = this.consolePendingLines.length > 0 ? this.consolePendingLines : [this.consoleCommand];
        const sent = lines.filter((line) => this.sendConsoleLine(line)).length;

        this.consolePendingLines = [];
        this.consoleHistoryIndex = -1;
        if (sent > 0) {
            this.consoleCommand = '';
            this.flashConsoleSent();
            // Show the response even when the user scrolled up to read older output.
            this.term?.scrollToBottom();
        }
        // Clicking Send moves focus to the button; return it to the input.
        this.element('consoleInput')?.focus();
    }

    flashConsoleSent() {
        clearTimeout(this.consoleSentFlashTimeout);
        this.consoleSentFlash = true;
        this.consoleSentFlashTimeout = setTimeout(() => {
            this.consoleSentFlash = false;
        }, 300);
    }

    /** A multi-line paste waits for confirmation, so pasted logs are not sent to the process by mistake. */
    pasteConsoleText(event) {
        const paste = consolePaste(event.clipboardData?.getData('text') ?? '', this.consoleCommand);
        if (!paste) {
            return;
        }
        event.preventDefault();
        this.consoleCommand = paste.command;
        if (paste.pendingLines.length > 0) {
            this.consolePendingLines = paste.pendingLines;
        }
    }

    /** Esc cancels a pending paste first, then clears the input. */
    cancelConsoleInput() {
        if (this.consolePendingLines.length > 0) {
            this.consolePendingLines = [];
            return;
        }
        this.consoleCommand = '';
        this.consoleHistoryIndex = -1;
    }

    /** Ctrl+L clears the visible output only; nothing is sent to the process. */
    clearConsoleOutput() {
        this.term?.clear();
    }

    /** Clicking the read-only output moves focus to the command box, unless the user is selecting text. */
    focusConsoleFromOutput() {
        if (this.isConsoleMode() && !this.term?.hasSelection()) {
            this.element('consoleInput')?.focus();
        }
    }

    recallConsoleCommand(direction) {
        const recalled = recallConsoleHistory(this.consoleHistory, this.consoleHistoryIndex, direction);
        if (!recalled) {
            return;
        }
        this.consoleHistoryIndex = recalled.index;
        this.consoleCommand = recalled.command;
    }

    handleSocketMessage(event) {
        if (isTerminalOutputFrame(event.data)) {
            this.writeTerminalOutput(new Uint8Array(event.data));
            return;
        }

        const kind = terminalControlMessageKind(event.data);

        if (kind === 'pong') {
            this.heartbeatMissed = 0;
            this.lastPingTime = Date.now();
            this.resetPingTimeout();
            return;
        }

        if (!this.term?._initialized && kind !== 'pty-ready') {
            logTerminal('warn', '[Terminal] Received message before PTY initialization:', event.data);
        }

        if (kind === 'pty-ready') {
            this.handlePtyReady();
        } else if (kind === 'unprocessable') {
            this.starting = false;
            this.clearSessionStartTimeout();
            if (this.term) {
                this.term.reset();
            }
            this.terminalActive = false;
            this.resetTerminalSessionCountdown();
            this.message = '(sorry, something went wrong, please try again)';

            this.options.onDisconnected?.();
        } else if (kind === 'pty-exited') {
            this.starting = false;
            this.exitFullscreen();
            this.mobileToolbarCollapsed = false;
            this.terminalActive = false;
            this.resetTerminalSessionCountdown();
            this.term.reset();
            this.commandBuffer = '';

            this.options.onDisconnected?.();
        } else if (kind === 'session-ended') {
            // The server ends the PTY next; 'pty-exited' then resets the terminal.
            this.notifyError(event.data);
        } else if (kind === 'startup-rejected') {
            logTerminal('error', '[Terminal] Backend rejected terminal startup:', event.data);
            this.pendingCommand = null;
            this.terminalActive = false;
            this.resetTerminalSessionCountdown();
            this.failTerminalConnection(event.data, { override: true });
        } else {
            logTerminal('warn', '[Terminal] Ignoring unknown control message:', event.data);
        }
    }

    handlePtyReady() {
        this.completeTerminalSessionStart();
        if (!this.term._initialized) {
            this.term.open(this.element('terminal'));
            this.term._initialized = true;
        } else {
            // Already initialized — this is a reconnect or a follow-up command.
            // Preserve scrollback so the user keeps context. Write a visible
            // separator so the new shell prompt is easy to spot.
            try {
                const stamp = new Date().toLocaleTimeString();
                this.term.write(`\r\n\x1b[32m── Reconnected at ${stamp} ──\x1b[0m\r\n`);
            } catch (_) {
                // ignore — fall through; xterm will render the new prompt anyway
            }
        }
        this.terminalActive = true;
        this.ptySize = null;
        this.startTerminalSessionCountdown();
        // In console (attach) mode the user types into the command box, not the
        // read-only xterm, so keep focus on that input instead of the terminal.
        this.focusActiveInput();
        this.element('terminal')?.querySelector('.xterm-viewport')?.classList.add('scrollbar', 'rounded-sm');

        // Initial resize after terminal is ready
        this.resizeTerminal();

        // Additional resize after a short delay to ensure proper sizing
        setTimeout(() => {
            this.resizeTerminal();
        }, 200);

        // Ensure focus after connection with multiple attempts
        setTimeout(() => {
            this.focusActiveInput();
        }, 100);

        setTimeout(() => {
            this.focusActiveInput();
        }, 500);

        this.options.onConnected?.();
    }

    writeTerminalOutput(data) {
        try {
            this.pendingWrites++;
            this.term.write(data, (err) => {
                if (err) {
                    logTerminal('error', '[Terminal] Write error:', err);
                }
                this.flowControlCallback();
            });
        } catch (error) {
            logTerminal('error', '[Terminal] Write operation failed:', error);
            this.pendingWrites = Math.max(0, this.pendingWrites - 1);
        }
    }

    flowControlCallback() {
        this.pendingWrites = Math.max(0, this.pendingWrites - 1);

        const action = terminalFlowControl(this.pendingWrites, this.paused);
        if (action === 'pause') {
            this.paused = true;
            this.sendMessage({ pause: true });
        } else if (action === 'resume') {
            this.paused = false;
            this.sendMessage({ resume: true });
        }
    }

    setupTerminalEventListeners() {
        if (!this.term) {
            return;
        }

        this.term.onData((data) => {
            // Console (attach) mode is read-only: commands go through the input box,
            // so raw keystrokes (including Ctrl-C) are never sent to the process.
            if (this.isConsoleMode()) {
                return;
            }
            this.sendMessage({ message: data });
            if (data === '\r') {
                this.commandBuffer = '';
            } else {
                this.commandBuffer += data;
            }
        });

        // Copy and paste functionality
        this.term.attachCustomKeyEventHandler((arg) => {
            // The console output is read-only: move typed characters to the command box.
            if (this.isConsoleMode() && arg.type === 'keydown' && arg.key.length === 1
                && !arg.ctrlKey && !arg.metaKey && !arg.altKey) {
                // Moving focus during keydown makes the browser type this key into the input.
                this.element('consoleInput')?.focus();
                return false;
            }

            if (arg.ctrlKey && arg.code === 'KeyV' && arg.type === 'keydown') {
                return false;
            }

            if (arg.ctrlKey && arg.code === 'KeyC' && arg.type === 'keydown') {
                const selection = this.term.getSelection();
                if (selection) {
                    navigator.clipboard.writeText(selection);
                    return false;
                }
            }
            return true;
        });
    }

    sendTerminalInput(data) {
        if (!this.term || !this.terminalActive) {
            return;
        }

        // Console (attach) mode only accepts commands from the input box.
        if (this.isConsoleMode()) {
            return;
        }

        this.sendMessage({ message: data });
    }

    sendTerminalControl(sequence) {
        const input = terminalControlSequence(sequence);
        if (input) {
            this.terminalModifier = null;
            this.sendTerminalInput(input);
        }
    }

    toggleTerminalModifier(modifier) {
        this.terminalModifier = this.terminalModifier === modifier ? null : modifier;
    }

    sendTerminalKey(key) {
        const input = terminalKeyInput(key, this.terminalModifier);
        this.terminalModifier = null;
        this.sendTerminalInput(input);
    }

    async pasteFromClipboard() {
        if (!navigator.clipboard?.readText) {
            this.notifyError('Clipboard paste is not available in this browser.');
            return;
        }

        try {
            const text = await navigator.clipboard.readText();
            if (text) {
                this.sendTerminalInput(text);
            }
        } catch (error) {
            logTerminal('warn', '[Terminal] Clipboard paste failed:', error);
            this.notifyError('Clipboard paste permission was denied.');
        }
    }

    async copyTerminalSelection() {
        const selection = this.term?.getSelection();
        if (!selection) {
            this.notifyError('Select terminal text before copying.');
            return;
        }

        try {
            await navigator.clipboard.writeText(selection);
        } catch (error) {
            logTerminal('warn', '[Terminal] Clipboard copy failed:', error);
            this.notifyError('Clipboard copy permission was denied.');
        }
    }

    keepAlive() {
        if (this.socket && this.socket.readyState === WebSocket.OPEN) {
            this.sendMessage({ ping: true });
        } else if (this.connectionState === 'disconnected' && !this.authRejected) {
            // Attempt to reconnect if we're disconnected
            this.initializeWebSocket();
        }
    }

    handleVisibilityChange() {
        const wasVisible = this.isDocumentVisible;
        this.isDocumentVisible = !document.hidden;

        if (!this.isDocumentVisible) {
            // Tab is now hidden - pause heartbeat monitoring to prevent false disconnects
            this.wasConnectedBeforeHidden = this.connectionState === 'connected';
            if (this.pingTimeoutId) {
                clearTimeout(this.pingTimeoutId);
                this.pingTimeoutId = null;
            }
            logTerminal('log', '[Terminal] Tab hidden, pausing heartbeat monitoring');
        } else if (wasVisible === false) {
            logTerminal('log', '[Terminal] Tab visible, resuming connection management');

            if (this.wasConnectedBeforeHidden && this.socket && this.socket.readyState === WebSocket.OPEN) {
                // Connection may be half-open after Cloudflare/proxy idle drop while hidden.
                // Probe with a short timeout (5s) instead of the default 35s — force a
                // reconnect quickly if no pong arrives so the user is not stuck typing
                // into a dead socket.
                this.heartbeatMissed = 0;
                this.sendMessage({ ping: true });
                if (this.pingTimeoutId) {
                    clearTimeout(this.pingTimeoutId);
                }
                this.pingTimeoutId = setTimeout(() => {
                    logTerminal('warn', '[Terminal] Visibility-resume ping timed out, forcing reconnect.');
                    try {
                        this.socket.close(4000, 'Visibility-resume timeout');
                    } catch (_) {
                        // ignore — close handler will run on its own
                    }
                }, TERMINAL_KEEPALIVE.visibilityProbeMs);
            } else if (this.wasConnectedBeforeHidden && this.connectionState !== 'connected' && !this.authRejected) {
                // Was connected before but now disconnected - attempt reconnection
                this.reconnectAttempts = 0;
                this.initializeWebSocket();
            }
        }
    }

    resetPingTimeout() {
        if (this.pingTimeoutId) {
            clearTimeout(this.pingTimeoutId);
        }

        this.pingTimeoutId = setTimeout(() => {
            this.heartbeatMissed++;
            logTerminal('warn', `[Terminal] Ping timeout - missed ${this.heartbeatMissed}/${TERMINAL_KEEPALIVE.maxMissedHeartbeats}`);

            if (this.heartbeatMissed >= TERMINAL_KEEPALIVE.maxMissedHeartbeats) {
                logTerminal('error', '[Terminal] Too many missed heartbeats, closing connection');
                this.socket.close(1001, 'Heartbeat timeout');
            }
        }, TERMINAL_KEEPALIVE.pingTimeoutMs);
    }

    checkIfProcessIsRunningAndKillIt() {
        this.sendMessage({ checkActive: 'force' });
    }

    updateKeyboardInset() {
        const viewport = window.visualViewport;
        const viewportWidth = viewport?.width ?? window.innerWidth;
        const layoutHeight = Math.max(
            window.innerHeight,
            document.documentElement.clientHeight,
            viewport ? viewport.height + viewport.offsetTop : 0,
        );

        // Track the tallest viewport seen at this width — an open software
        // keyboard shrinks the visual viewport well below it. A large width
        // change (rotation) resets the baseline.
        if (Math.abs(this.keyboardViewportWidth - viewportWidth) > 80) {
            this.keyboardViewportHeight = layoutHeight;
        } else {
            this.keyboardViewportHeight = Math.max(this.keyboardViewportHeight, layoutHeight);
        }
        this.keyboardViewportWidth = viewportWidth;

        const visualBottom = viewport ? viewport.height + viewport.offsetTop : layoutHeight;
        this.keyboardInset = window.innerWidth < 640 && viewport
            ? Math.max(0, Math.round(this.keyboardViewportHeight - visualBottom))
            : 0;
        // position:fixed resolves `top` against the layout viewport and
        // visualViewport.offsetTop is relative to it, so offsetTop + height
        // is the exact bottom edge of the visible area — a toolbar pinned at
        // this anchor rides on top of the keyboard no matter how the browser
        // reports keyboard geometry (iOS overlay or Android layout resize).
        this.keyboardAnchorTop = Math.round(visualBottom);

        this.syncFullscreenShellWithKeyboard(viewport);

        if (this.fullscreen) {
            this.nextTick(() => this.resizeTerminal());
        }
    }

    syncKeyboardInset() {
        // iOS fires viewport events mid keyboard animation — re-measure once
        // the keyboard settles.
        this.updateKeyboardInset();
        clearTimeout(this.keyboardInsetSettleTimeout);
        this.keyboardInsetSettleTimeout = setTimeout(this.updateKeyboardInset, 250);
    }

    /**
     * While the software keyboard is open, shrink the fullscreen shell to the
     * visual viewport so xterm rows and the mobile key row stay visible above
     * the keyboard. Inline !important is required to outrank the stylesheet's
     * `inset: 0 !important` / `height: auto !important` fullscreen rules.
     */
    syncFullscreenShellWithKeyboard(viewport) {
        const wrapper = this.element('wrapper');
        if (!wrapper) {
            return;
        }

        if (this.fullscreen && viewport && this.keyboardInset > 0) {
            wrapper.style.setProperty('top', `${Math.round(viewport.offsetTop)}px`, 'important');
            wrapper.style.setProperty('height', `${Math.round(viewport.height)}px`, 'important');
            wrapper.style.setProperty('bottom', 'auto', 'important');
        } else {
            wrapper.style.removeProperty('top');
            wrapper.style.removeProperty('height');
            wrapper.style.removeProperty('bottom');
        }
    }

    makeFullscreen() {
        if (this.fullscreen) {
            this.exitFullscreen();
        } else {
            this.enterFullscreen();
        }
    }

    /**
     * Keep the terminal in-place (no document.body reparent). Livewire morphs
     * recreate missing children when nodes leave the component tree, which left
     * an empty console shell and dumped the real xterm below the page.
     *
     * Instead, neutralize ancestor isolation/transform/filter/overflow so
     * position:fixed + z-index can cover the viewport above sidebar/top bar.
     */
    enterFullscreen() {
        const wrapper = this.element('wrapper');
        if (!wrapper || this.fullscreen) {
            return;
        }

        this.salvageStrayFullscreenNodes();
        this.patchAncestorsForFullscreen(wrapper);
        this.lockPageScroll();

        wrapper.style.removeProperty('display');
        wrapper.style.removeProperty('height');
        wrapper.style.removeProperty('min-height');

        this.fullscreen = true;
        document.documentElement.classList.add('terminal-is-fullscreen');
        document.body.classList.add('terminal-is-fullscreen');
        this.updateKeyboardInset();
        this.scheduleTerminalResize();
    }

    exitFullscreen() {
        const wrapper = this.element('wrapper');

        this.restoreAncestorsAfterFullscreen();
        this.unlockPageScroll();
        this.fullscreen = false;
        document.documentElement.classList.remove('terminal-is-fullscreen');
        document.body.classList.remove('terminal-is-fullscreen');

        if (wrapper) {
            wrapper.style.removeProperty('display');
            wrapper.style.removeProperty('height');
            wrapper.style.removeProperty('min-height');
        }

        // Recover from older portal builds that left the terminal on <body>.
        this.salvageStrayFullscreenNodes();
        this.updateKeyboardInset();
        this.scheduleTerminalResize();
    }

    /**
     * Freeze document scroll while fullscreen. Only xterm's own viewport may scroll.
     * Uses position:fixed scroll-lock so nested overflow:visible ancestors cannot
     * re-enable page scrolling under the overlay.
     */
    lockPageScroll() {
        if (this.pageScrollLocked) {
            return;
        }

        this.pageScrollLocked = true;
        this.scrollLockY = window.scrollY || document.documentElement.scrollTop || 0;
        this.scrollLockStyles = {
            htmlOverflow: document.documentElement.style.getPropertyValue('overflow'),
            htmlOverscroll: document.documentElement.style.getPropertyValue('overscroll-behavior'),
            bodyOverflow: document.body.style.getPropertyValue('overflow'),
            bodyPosition: document.body.style.getPropertyValue('position'),
            bodyTop: document.body.style.getPropertyValue('top'),
            bodyLeft: document.body.style.getPropertyValue('left'),
            bodyRight: document.body.style.getPropertyValue('right'),
            bodyWidth: document.body.style.getPropertyValue('width'),
            bodyPaddingRight: document.body.style.getPropertyValue('padding-right'),
            bodyOverscroll: document.body.style.getPropertyValue('overscroll-behavior'),
        };

        const scrollbarGap = Math.max(0, window.innerWidth - document.documentElement.clientWidth);

        document.documentElement.style.setProperty('overflow', 'hidden', 'important');
        document.documentElement.style.setProperty('overscroll-behavior', 'none', 'important');
        document.body.style.setProperty('overflow', 'hidden', 'important');
        document.body.style.setProperty('overscroll-behavior', 'none', 'important');
        document.body.style.setProperty('position', 'fixed', 'important');
        document.body.style.setProperty('top', `-${this.scrollLockY}px`, 'important');
        document.body.style.setProperty('left', '0', 'important');
        document.body.style.setProperty('right', '0', 'important');
        document.body.style.setProperty('width', '100%', 'important');
        if (scrollbarGap > 0) {
            document.body.style.setProperty('padding-right', `${scrollbarGap}px`, 'important');
        }

        this.preventPageScrollHandler = (event) => {
            const target = event.target;
            if (!(target instanceof Element)) {
                event.preventDefault();
                return;
            }

            // Allow terminal scrollback and mobile toolbar touches only.
            if (
                target.closest('.xterm-viewport') ||
                target.closest('[data-terminal-mobile-toolbar]') ||
                target.closest('.terminal-fullscreen-btn')
            ) {
                return;
            }

            event.preventDefault();
        };

        window.addEventListener('wheel', this.preventPageScrollHandler, { passive: false });
        window.addEventListener('touchmove', this.preventPageScrollHandler, { passive: false });
    }

    unlockPageScroll() {
        if (!this.pageScrollLocked) {
            return;
        }

        this.pageScrollLocked = false;

        if (this.preventPageScrollHandler) {
            window.removeEventListener('wheel', this.preventPageScrollHandler);
            window.removeEventListener('touchmove', this.preventPageScrollHandler);
            this.preventPageScrollHandler = null;
        }

        const restore = (el, prop, value) => {
            if (value) {
                el.style.setProperty(prop, value);
            } else {
                el.style.removeProperty(prop);
            }
        };

        const styles = this.scrollLockStyles ?? {};
        restore(document.documentElement, 'overflow', styles.htmlOverflow);
        restore(document.documentElement, 'overscroll-behavior', styles.htmlOverscroll);
        restore(document.body, 'overflow', styles.bodyOverflow);
        restore(document.body, 'position', styles.bodyPosition);
        restore(document.body, 'top', styles.bodyTop);
        restore(document.body, 'left', styles.bodyLeft);
        restore(document.body, 'right', styles.bodyRight);
        restore(document.body, 'width', styles.bodyWidth);
        restore(document.body, 'padding-right', styles.bodyPaddingRight);
        restore(document.body, 'overscroll-behavior', styles.bodyOverscroll);

        this.scrollLockStyles = null;
        window.scrollTo(0, this.scrollLockY || 0);
        this.scrollLockY = 0;
    }

    patchAncestorsForFullscreen(fromEl) {
        this.restoreAncestorsAfterFullscreen();
        this.fullscreenAncestorPatches = [];

        const snapshot = (el) => ({
            el,
            isolation: el.style.getPropertyValue('isolation'),
            transform: el.style.getPropertyValue('transform'),
            filter: el.style.getPropertyValue('filter'),
            backdropFilter: el.style.getPropertyValue('backdrop-filter'),
            contain: el.style.getPropertyValue('contain'),
            overflow: el.style.getPropertyValue('overflow'),
            overflowX: el.style.getPropertyValue('overflow-x'),
            overflowY: el.style.getPropertyValue('overflow-y'),
            willChange: el.style.getPropertyValue('will-change'),
            perspective: el.style.getPropertyValue('perspective'),
            zIndex: el.style.getPropertyValue('z-index'),
            position: el.style.getPropertyValue('position'),
        });

        let node = fromEl.parentElement;
        while (node && node !== document.documentElement) {
            this.fullscreenAncestorPatches.push(snapshot(node));

            // Drop fixed-position containing blocks + nested stacking contexts.
            // Critical: CSS classes like .application-console-block { z-index: 1 }
            // trap position:fixed descendants under the sidebar (z-40) / top bar (z-50)
            // unless z-index is forced back to auto on the whole ancestor chain.
            node.style.setProperty('isolation', 'auto', 'important');
            node.style.setProperty('transform', 'none', 'important');
            node.style.setProperty('filter', 'none', 'important');
            node.style.setProperty('backdrop-filter', 'none', 'important');
            node.style.setProperty('contain', 'none', 'important');
            node.style.setProperty('perspective', 'none', 'important');
            node.style.setProperty('will-change', 'auto', 'important');
            node.style.setProperty('overflow', 'visible', 'important');
            node.style.setProperty('overflow-x', 'visible', 'important');
            node.style.setProperty('overflow-y', 'visible', 'important');
            node.style.setProperty('z-index', 'auto', 'important');

            node = node.parentElement;
        }

        // Sidebar/top bar are layout siblings of <main>, not ancestors. Elevate
        // main so the fullscreen stacking context paints above z-50 chrome.
        const main = fromEl.closest('main');
        if (main) {
            if (!this.fullscreenAncestorPatches.some((patch) => patch.el === main)) {
                this.fullscreenAncestorPatches.push(snapshot(main));
            }

            if (getComputedStyle(main).position === 'static') {
                main.style.setProperty('position', 'relative', 'important');
            }
            main.style.setProperty('z-index', '100001', 'important');
        }
    }

    restoreAncestorsAfterFullscreen() {
        if (!this.fullscreenAncestorPatches?.length) {
            this.fullscreenAncestorPatches = null;
            return;
        }

        for (const patch of this.fullscreenAncestorPatches) {
            const el = patch.el;
            if (!el?.style) {
                continue;
            }

            const entries = [
                ['isolation', patch.isolation],
                ['transform', patch.transform],
                ['filter', patch.filter],
                ['backdrop-filter', patch.backdropFilter],
                ['contain', patch.contain],
                ['overflow', patch.overflow],
                ['overflow-x', patch.overflowX],
                ['overflow-y', patch.overflowY],
                ['will-change', patch.willChange],
                ['perspective', patch.perspective],
                ['z-index', patch.zIndex],
                ['position', patch.position],
            ];

            for (const [prop, value] of entries) {
                if (value) {
                    el.style.setProperty(prop, value);
                } else {
                    el.style.removeProperty(prop);
                }
            }
        }

        this.fullscreenAncestorPatches = null;
    }

    /**
     * Older fullscreen code reparented the wrapper to document.body. Livewire then
     * recreated an empty shell in-place. Pull any stray terminal hosts back home.
     */
    salvageStrayFullscreenNodes() {
        const host = this.element('root');
        if (!host) {
            return;
        }

        const wrapper = this.element('wrapper');
        if (wrapper && wrapper.parentElement === document.body) {
            host.appendChild(wrapper);
        }

        document.querySelectorAll('body > .terminal-fullscreen-shell').forEach((node) => {
            if (node === wrapper) {
                host.appendChild(node);
                return;
            }
            if (node.querySelector('#terminal') || node.id === 'terminal') {
                host.appendChild(node);
            } else {
                node.remove();
            }
        });
    }

    scheduleTerminalResize() {
        this.nextTick(() => {
            // Multi-pass fit: class swaps need a couple frames before the
            // host has a stable clientHeight for FitAddon.
            this.resizeTerminal();
            requestAnimationFrame(() => {
                this.resizeTerminal();
                setTimeout(() => this.resizeTerminal(), 50);
                setTimeout(() => this.resizeTerminal(), 150);
            });
        });
    }

    resizeTerminal() {
        if (!this.terminalActive || !this.term || !this.fitAddon) {
            return;
        }

        try {
            const terminalElement = this.element('terminal');
            if (!terminalElement || !this.term.element) {
                return;
            }

            // Host must already be laid out; otherwise FitAddon under-reads and
            // later the canvas keeps a wrong pixel height (page stretches on exit).
            if (terminalElement.clientHeight < 24 || terminalElement.clientWidth < 24) {
                setTimeout(() => this.resizeTerminal(), 50);
                return;
            }

            this.fitAddon.fit();

            // Keep the xterm chrome inside the host so overflow becomes scrollback,
            // not document growth after leaving fullscreen.
            if (this.term.element) {
                this.term.element.style.width = '100%';
                this.term.element.style.height = '100%';
                this.term.element.style.maxHeight = '100%';
            }

            const { cols, rows } = this.term;
            if (cols > 0 && rows > 0 && (cols !== this.ptySize?.cols || rows !== this.ptySize?.rows)) {
                this.sendMessage({ resize: { cols, rows } });
                this.ptySize = { cols, rows };
            }
        } catch (error) {
            logTerminal('error', '[Terminal] Resize error:', error);
        }
    }

    /** Connection status for debugging from the browser console. */
    getConnectionStatus() {
        return {
            state: this.connectionState,
            readyState: this.socket ? this.socket.readyState : 'No socket',
            reconnectAttempts: this.reconnectAttempts,
            pendingWrites: this.pendingWrites,
            paused: this.paused,
            lastPingTime: this.lastPingTime,
            heartbeatMissed: this.heartbeatMissed,
        };
    }

    isWebSocketReady() {
        return this.connectionState === 'connected'
            && this.socket
            && this.socket.readyState === WebSocket.OPEN;
    }
}

// The fields of the host state read and write through the controller (`this.fullscreen`, …).
for (const key of STATE_KEYS) {
    if (Object.getOwnPropertyDescriptor(TerminalController.prototype, key)) {
        continue;
    }
    Object.defineProperty(TerminalController.prototype, key, {
        get() {
            return this.state[key];
        },
        set(value) {
            this.state[key] = value;
        },
    });
}

Object.assign(TerminalController.prototype, terminalSessionStartMethods);

/** @param {TerminalControllerOptions} options */
export function createTerminalController(options) {
    return new TerminalController(options);
}
