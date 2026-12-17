import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import {
    MAX_TERMINAL_SESSION_SECONDS,
    TERMINAL_SESSION_DANGER_SECONDS,
    TERMINAL_SESSION_WARNING_SECONDS,
    formatTerminalSessionRemainingTime,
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
import { FitAddon } from '@xterm/addon-fit';

const terminalDebugParameter = new URLSearchParams(window.location.search).get('terminal-debug');

if (terminalDebugParameter === '1' || terminalDebugParameter === '0') {
    localStorage.setItem('coolify-terminal-debug', terminalDebugParameter);
}

const terminalDebugEnabled = import.meta.env.DEV
    || localStorage.getItem('coolify-terminal-debug') === '1';

const baseApplicationTerminalTheme = {
    black: '#675f70',
    red: '#ef7272',
    green: '#7bd88f',
    yellow: '#e7bd68',
    blue: '#85aacb',
    magenta: '#c792ea',
    cyan: '#72d5d0',
    white: '#d8d2df',
    brightBlack: '#8a8292',
    brightRed: '#ff9b9b',
    brightGreen: '#a5e7b2',
    brightYellow: '#f2d596',
    brightBlue: '#b0c8df',
    brightMagenta: '#ddb3f4',
    brightCyan: '#a7e8e4',
    brightWhite: '#ffffff',
    foreground: '#eee9f2',
    background: '#00000000',
    overviewRulerBorder: '#00000000',
};

function createApplicationTerminalTheme(accent, colors = {}) {
    return {
        ...baseApplicationTerminalTheme,
        cursor: accent,
        cursorAccent: '#101012',
        selectionBackground: `${accent}66`,
        ...colors,
    };
}

function customThemeAccent() {
    const color = localStorage.getItem('themeColor') || '#6b16ed';

    if (!/^#[0-9a-f]{6}$/i.test(color)) {
        return '#7c3aed';
    }

    const channels = color.match(/[a-f\d]{2}/gi).map((channel) => (
        Math.round(parseInt(channel, 16) * 0.85 + 255 * 0.15)
    ));

    return `#${channels.map((channel) => channel.toString(16).padStart(2, '0')).join('')}`;
}

// A custom theme can be light or dark: it sets only the cursor accent, and the page brightness picks the text colors.
function createSystemTerminalTheme() {
    const isCustomTheme = document.documentElement.dataset.theme === 'custom';

    if (document.documentElement.classList.contains('dark')) {
        return createApplicationTerminalTheme(isCustomTheme ? customThemeAccent() : '#8C8E9C');
    }

    return createApplicationTerminalTheme(isCustomTheme ? customThemeAccent() : '#52525b', {
        black: '#18181b',
        red: '#dc2626',
        green: '#15803d',
        yellow: '#a16207',
        blue: '#2563eb',
        magenta: '#9333ea',
        cyan: '#0e7490',
        white: '#52525b',
        brightBlack: '#71717a',
        brightRed: '#b91c1c',
        brightGreen: '#166534',
        brightYellow: '#854d0e',
        brightBlue: '#1d4ed8',
        brightMagenta: '#7e22ce',
        brightCyan: '#155e75',
        brightWhite: '#18181b',
        foreground: '#18181b',
    });
}

const applicationTerminalThemes = {
    'system': createSystemTerminalTheme(),
    'shadows-midnight': createApplicationTerminalTheme('#6d7a7c', {
        blue: '#7392ad',
        cyan: '#7fa3a6',
        brightBlue: '#9bb4c9',
        brightCyan: '#a8c4c6',
    }),
    'shadows-golden-hour': createApplicationTerminalTheme('#bf8c3c', {
        yellow: '#d9a759',
        red: '#df7756',
        brightYellow: '#edc987',
        brightRed: '#efa086',
    }),
    'shadows-cosmic-purple': createApplicationTerminalTheme('#A76DBE', {
        blue: '#8f86d9',
        magenta: '#c58ad8',
        brightBlue: '#b1a9ed',
        brightMagenta: '#ddb0e9',
    }),
    'shadows-neon-glow': createApplicationTerminalTheme('#DB425A', {
        red: '#ed5d72',
        magenta: '#f35fc2',
        brightRed: '#ff8c9d',
        brightMagenta: '#ff93d7',
    }),
    'shadows-icy-mist': createApplicationTerminalTheme('#93b7c4', {
        blue: '#8fb7d0',
        cyan: '#9acbd0',
        brightBlue: '#b9d5e5',
        brightCyan: '#c0e3e5',
    }),
    'shadows-tropical-storm': createApplicationTerminalTheme('#1fa771', {
        green: '#45c98b',
        cyan: '#4ec7ad',
        brightGreen: '#7de0ad',
        brightCyan: '#80dfcc',
    }),
    'shadows-golden-nebula': createApplicationTerminalTheme('#d4a20e', {
        yellow: '#e5bb35',
        red: '#ee755f',
        blue: '#718fc1',
        brightYellow: '#f4d375',
    }),
    'shadows-cosmic-lagoon': createApplicationTerminalTheme('#00b5b8', {
        blue: '#668de0',
        magenta: '#ba6ad0',
        cyan: '#38c6c8',
        brightCyan: '#76e0e2',
    }),
    'shadows-neon-nebula': createApplicationTerminalTheme('#ff55aa', {
        blue: '#6f91dd',
        magenta: '#ff72c1',
        cyan: '#51d5d5',
        brightMagenta: '#ffa1d4',
    }),
    'shadows-transparent': createApplicationTerminalTheme('#8C8E9C'),
};

function logTerminal(level, message, ...context) {
    if (!terminalDebugEnabled) {
        return;
    }

    console[level](message, ...context);
}

export function initializeTerminalComponent() {
    function terminalData() {
        return {
            fullscreen: false,
            terminalActive: false,
            starting: false,
            message: '(connection closed)',
            term: null,
            fitAddon: null,
            socket: null,
            commandBuffer: '',
            pendingWrites: 0,
            paused: false,
            MAX_PENDING_WRITES: 5,
            keepAliveInterval: null,
            reconnectInterval: null,
            // Enhanced connection management
            connectionState: 'disconnected', // 'connecting', 'connected', 'disconnected', 'reconnecting'
            reconnectAttempts: 0,
            maxReconnectAttempts: 10,
            baseReconnectDelay: 1000,
            maxReconnectDelay: 30000,
            connectionTimeout: 10000,
            connectionTimeoutId: null,
            // Shown instead of "connecting…" once a connection or session start failed.
            connectionError: null,
            // Set when the server rejected authentication; disables automatic reconnects.
            authRejected: false,
            sessionStartTimeoutId: null,
            lastPingTime: null,
            pingTimeout: 35000, // 5 seconds longer than ping interval
            pingTimeoutId: null,
            heartbeatMissed: 0,
            maxHeartbeatMisses: 3,
            // Command buffering for race condition prevention
            pendingCommand: null,
            // Resize handling
            resizeObserver: null,
            resizeTimeout: null,
            // Size last sent to the current PTY. The server starts each PTY at 80x30.
            ptySize: null,
            // Visibility handling - prevent disconnects when tab loses focus
            isDocumentVisible: true,
            wasConnectedBeforeHidden: false,
            mobileToolbarCollapsed: false,
            terminalModifier: null,
            // Console (attach) mode — line-oriented command input, like a game-server panel.
            consoleCommand: '',
            consoleHistory: [],
            consoleHistoryIndex: -1,
            // Lines from a multi-line paste, waiting for the user to confirm with Enter.
            consolePendingLines: [],
            consoleSentFlash: false,
            consoleSentFlashTimeout: null,
            consoleForegroundColor: '#ffffff',
            keyboardInset: 0,
            keyboardAnchorTop: 0,
            keyboardViewportHeight: 0,
            keyboardViewportWidth: 0,
            keyboardInsetSettleTimeout: null,
            updateKeyboardInset: null,
            syncKeyboardInset: null,
            // Inline style snapshots for ancestors unlocked while fullscreen (no DOM reparenting).
            fullscreenAncestorPatches: null,
            pageScrollLocked: false,
            scrollLockY: 0,
            scrollLockStyles: null,
            preventPageScrollHandler: null,
            themeObserver: null,
            initialConnectTimeout: null,
            handleBeforeUnload: null,
            handleDocumentVisibilityChange: null,
            handleWindowResize: null,
            // Set once Alpine tears the component down; nothing may open a socket after it.
            destroyed: false,
            terminalSessionStartedAt: null,
            terminalSessionRemainingSeconds: null,
            terminalSessionCountdownInterval: null,
            selectedTheme: applicationTerminalThemes[localStorage.getItem('coolify-console-theme')]
                ? localStorage.getItem('coolify-console-theme')
                : 'system',

            ...terminalSessionStartMethods,

            init() {
                this.starting = this.$el.dataset.autoStart === 'true';
                // Auto-start requests a token without a user action. If no token or error
                // arrives, the session-start timeout ends "connecting…" with an error.
                if (this.starting) {
                    this.armTerminalSessionStartTimeout();
                }
                this.updateKeyboardInset = () => {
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
                        this.$nextTick(() => this.resizeTerminal());
                    }
                };
                this.syncKeyboardInset = () => {
                    // iOS fires viewport events mid keyboard animation — re-measure once
                    // the keyboard settles.
                    this.updateKeyboardInset();
                    clearTimeout(this.keyboardInsetSettleTimeout);
                    this.keyboardInsetSettleTimeout = setTimeout(this.updateKeyboardInset, 250);
                };
                this.updateKeyboardInset();
                window.visualViewport?.addEventListener('resize', this.syncKeyboardInset);
                window.visualViewport?.addEventListener('scroll', this.syncKeyboardInset);
                window.addEventListener('resize', this.syncKeyboardInset);
                this.themeObserver = new MutationObserver(() => {
                    if (this.selectedTheme === 'system') {
                        applicationTerminalThemes.system = createSystemTerminalTheme();
                        this.setTerminalTheme('system');
                    }
                });
                this.themeObserver.observe(document.documentElement, {
                    attributes: true,
                    attributeFilter: ['class', 'data-theme', 'style'],
                });

                // Recover if a previous portal build left the terminal on <body>.
                this.$nextTick(() => this.salvageStrayFullscreenNodes());

                this.setupTerminal();

                // Add a small delay for initial connection to ensure everything is ready
                this.initialConnectTimeout = setTimeout(() => {
                    this.initialConnectTimeout = null;
                    this.initializeWebSocket();
                }, 100);

                this.setupTerminalEventListeners();

                this.$wire.on('send-terminal-token', ([token]) => {
                    // A token requested before the rejection arrived must not reconnect;
                    // only a user-initiated start (terminal-starting) retries.
                    if (this.authRejected) {
                        logTerminal('warn', '[Terminal] Ignoring terminal token after authentication was rejected.');
                        return;
                    }
                    this.applyConsoleMode();
                    this.beginTerminalSessionStart();
                    this.sendCommandWhenReady({ terminalToken: token });
                });

                // Coolify did not issue a token (container stopped, no shell, access denied).
                this.$wire.on('terminal-session-failed', ({ message }) => {
                    this.failTerminalSessionStart(message);
                });

                // The page shows a container picker; nothing starts until the user chooses.
                this.$wire.on('terminal-auto-start-cancelled', () => {
                    this.cancelTerminalAutoStart();
                });

                this.$wire.on('terminal-should-focus', () => {
                    // Wait for terminal to be ready, then focus
                    const focusWhenReady = () => {
                        if (this.terminalActive && this.term) {
                            this.focusActiveInput();
                        } else {
                            setTimeout(focusWhenReady, 100);
                        }
                    };
                    focusWhenReady();
                });

                this.$watch('terminalActive', (active) => {
                    if (!active && this.keepAliveInterval) {
                        clearInterval(this.keepAliveInterval);
                    }
                    this.$nextTick(() => {
                        if (active) {
                            this.$refs.terminalWrapper.style.removeProperty('display');
                            this.resizeTerminal();

                            // Start observing terminal wrapper for resize changes
                            if (this.resizeObserver && this.$refs.terminalWrapper) {
                                this.resizeObserver.observe(this.$refs.terminalWrapper);
                            }
                        } else {
                            const terminalElement = document.getElementById('terminal');
                            if (terminalElement?.dataset.terminalStyle === 'application') {
                                this.$refs.terminalWrapper.style.removeProperty('display');
                            } else {
                                this.$refs.terminalWrapper.style.display = 'none';
                            }

                            // Stop observing when terminal is inactive
                            if (this.resizeObserver) {
                                this.resizeObserver.disconnect();
                            }
                        }
                    });
                });

                // Leaving with wire:navigate runs destroy(). A full page unload does not.
                this.handleBeforeUnload = () => this.cleanup();
                window.addEventListener('beforeunload', this.handleBeforeUnload);

                // Handle visibility changes to prevent disconnects when tab loses focus
                this.handleDocumentVisibilityChange = () => this.handleVisibilityChange();
                document.addEventListener('visibilitychange', this.handleDocumentVisibilityChange);

                this.handleWindowResize = () => this.resizeTerminal();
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
            },

            /** Closes the session and its socket. Safe to call more than once. */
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

                // Clean up resize observer
                if (this.resizeObserver) {
                    this.resizeObserver.disconnect();
                    this.resizeObserver = null;
                }

                // Clear resize timeout
                if (this.resizeTimeout) {
                    clearTimeout(this.resizeTimeout);
                }
            },

            clearAllTimers() {
                if (this.keepAliveInterval) {
                    clearInterval(this.keepAliveInterval);
                }
                [this.reconnectInterval, this.connectionTimeoutId, this.pingTimeoutId, this.resizeTimeout]
                    .forEach(timer => timer && clearTimeout(timer));
                if (this.terminalSessionCountdownInterval) {
                    clearInterval(this.terminalSessionCountdownInterval);
                }
                this.keepAliveInterval = null;
                this.reconnectInterval = null;
                this.connectionTimeoutId = null;
                this.pingTimeoutId = null;
                this.resizeTimeout = null;
                this.terminalSessionCountdownInterval = null;
            },

            resetTerminalSessionCountdown() {
                if (this.terminalSessionCountdownInterval) {
                    clearInterval(this.terminalSessionCountdownInterval);
                }

                this.terminalSessionStartedAt = null;
                this.terminalSessionRemainingSeconds = null;
                this.terminalSessionCountdownInterval = null;
            },

            startTerminalSessionCountdown() {
                this.resetTerminalSessionCountdown();
                this.terminalSessionStartedAt = Date.now();
                this.updateTerminalSessionCountdown();
                this.terminalSessionCountdownInterval = setInterval(() => {
                    this.updateTerminalSessionCountdown();
                }, 1000);
            },

            updateTerminalSessionCountdown() {
                if (!this.terminalSessionStartedAt) {
                    this.terminalSessionRemainingSeconds = null;
                    return;
                }

                const elapsedSeconds = (Date.now() - this.terminalSessionStartedAt) / 1000;
                this.terminalSessionRemainingSeconds = Math.max(0, MAX_TERMINAL_SESSION_SECONDS - elapsedSeconds);
            },

            terminalSessionRemainingLabel() {
                if (this.terminalSessionRemainingSeconds === null) {
                    return '';
                }

                return `Session expires in ${formatTerminalSessionRemainingTime(this.terminalSessionRemainingSeconds)}`;
            },

            terminalSessionTimerClass() {
                if (this.terminalSessionRemainingSeconds === null) {
                    return 'text-neutral-300 bg-black/70 border-white/10';
                }

                if (this.terminalSessionRemainingSeconds <= TERMINAL_SESSION_DANGER_SECONDS) {
                    return 'text-red-200 bg-red-950/80 border-red-500/40';
                }

                if (this.terminalSessionRemainingSeconds <= TERMINAL_SESSION_WARNING_SECONDS) {
                    return 'text-yellow-200 bg-yellow-950/80 border-yellow-500/40';
                }

                return 'text-neutral-300 bg-black/70 border-white/10';
            },

            setTerminalTheme(themeName) {
                if (!applicationTerminalThemes[themeName]) {
                    logTerminal('warn', '[Terminal Theme] Unknown theme', {
                        requestedTheme: themeName,
                        availableThemes: Object.keys(applicationTerminalThemes),
                    });
                    return;
                }

                logTerminal('log', '[Terminal Theme] Applying theme', this.terminalThemeDebugSnapshot(themeName));

                if (themeName === 'system') {
                    applicationTerminalThemes.system = createSystemTerminalTheme();
                }

                this.selectedTheme = themeName;
                localStorage.setItem('coolify-console-theme', themeName);

                if (this.term) {
                    const cursorBlink = this.term.options.cursorBlink;
                    this.term.options.cursorBlink = false;
                    this.term.options.theme = { ...applicationTerminalThemes[themeName] };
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
            },

            terminalThemeDebugSnapshot(themeName) {
                const shell = this.$el.closest('.application-console-shell');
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
            },

            resetTerminal() {
                if (this.term) {
                    this.$wire.dispatch('error', 'Terminal websocket connection lost. Reconnecting...');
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

                    // Notify parent component that terminal disconnected
                    this.$wire.dispatch('terminalDisconnected');

                    // Force a refresh
                    this.$nextTick(() => {
                        this.resizeTerminal();
                        this.focusActiveInput();
                    });
                }
            },

            setupTerminal() {
                const terminalElement = document.getElementById('terminal');
                if (terminalElement) {
                    // The Back button restores the page from the Livewire history snapshot, with the old xterm in it.
                    terminalElement.replaceChildren();
                    const isApplicationConsole = terminalElement.dataset.terminalStyle === 'application';
                    this.term = new Terminal({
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
                            ? applicationTerminalThemes[this.selectedTheme] ?? applicationTerminalThemes.system
                            : undefined
                    });
                    this.syncConsoleForeground();
                    this.fitAddon = new FitAddon();
                    this.term.loadAddon(this.fitAddon);
                    this.$nextTick(() => {
                        this.resizeTerminal();
                    });
                }
            },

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

                // Ensure terminal config is available
                if (!window.terminalConfig) {
                    logTerminal('warn', '[Terminal] Terminal config not available, using defaults');
                    window.terminalConfig = {};
                }

                const predefined = window.terminalConfig
                const connectionString = {
                    protocol: window.location.protocol === 'https:' ? 'wss' : 'ws',
                    host: window.location.hostname,
                    port: ":6002",
                    path: '/terminal/ws'
                }

                if (!window.location.port) {
                    connectionString.port = ''
                }
                if (predefined.host) {
                    connectionString.host = predefined.host
                }
                if (predefined.port) {
                    connectionString.port = `:${predefined.port}`
                }
                if (predefined.protocol) {
                    connectionString.protocol = predefined.protocol
                }

                const url = `${connectionString.protocol}://${connectionString.host}${connectionString.port}${connectionString.path}`
                logTerminal('log', `[Terminal] Attempting connection to: ${url}`);

                try {
                    this.socket = new WebSocket(url);
                    // PTY output arrives in binary frames; text frames are control messages.
                    this.socket.binaryType = 'arraybuffer';

                    // Set connection timeout - increased for initial connection
                    const timeoutMs = this.reconnectAttempts === 0 ? TERMINAL_CONNECT_TIMEOUT_MS : this.connectionTimeout;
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
            },

            handleSocketOpen() {
                logTerminal('log', '[Terminal] WebSocket connection established.');
                this.connectionState = 'connected';
                this.reconnectAttempts = 0;
                this.heartbeatMissed = 0;
                this.lastPingTime = Date.now();

                // Clear connection timeout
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
                    this.keepAliveInterval = setInterval(this.keepAlive.bind(this), 30000);
                }

                // Start ping timeout monitoring
                this.resetPingTimeout();

                // Notify that WebSocket is ready for auto-connection
                this.dispatchEvent('terminal-websocket-ready');
            },

            handleSocketError(error) {
                logTerminal('error', '[Terminal] WebSocket error:', error);
                logTerminal('error', '[Terminal] WebSocket state:', this.socket ? this.socket.readyState : 'No socket');
                logTerminal('error', '[Terminal] Connection attempt:', this.reconnectAttempts + 1);
                // Browsers always follow an error event with a close event, which
                // schedules the reconnect. Only surface the failure here.
                if (this.isTerminalSessionPending()) {
                    this.failTerminalConnection(TERMINAL_CONNECTION_ERRORS.connectionFailed);
                }
            },

            handleSocketClose(event) {
                logTerminal('warn', `[Terminal] WebSocket connection closed. Code: ${event.code}, Reason: ${event.reason || 'No reason provided'}`);
                logTerminal('log', '[Terminal] Was clean close:', event.code === 1000);
                logTerminal('log', '[Terminal] Connection attempt:', this.reconnectAttempts + 1);

                const outcome = resolveTerminalCloseOutcome({
                    code: event.code,
                    sessionPending: this.isTerminalSessionPending(),
                    reconnectAttempts: this.reconnectAttempts,
                    maxReconnectAttempts: this.maxReconnectAttempts,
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
                        this.$wire.dispatch('terminalDisconnected');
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
            },

            handleConnectionError(reason) {
                logTerminal('error', `[Terminal] Connection error: ${reason} (attempt ${this.reconnectAttempts + 1})`);
                this.connectionState = 'disconnected';

                if (this.isTerminalSessionPending() || this.reconnectAttempts >= 2) {
                    this.failTerminalConnection(TERMINAL_CONNECTION_ERRORS.connectionFailed);
                }

                this.scheduleReconnect();
            },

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
            },

            reloadTerminalPage() {
                window.location.reload();
            },

            scheduleReconnect() {
                if (this.authRejected) {
                    return;
                }

                if (this.reconnectAttempts >= this.maxReconnectAttempts) {
                    logTerminal('error', '[Terminal] Max reconnection attempts reached');
                    this.message = '(connection failed - max retries exceeded)';
                    this.failTerminalConnection(TERMINAL_CONNECTION_ERRORS.connectionFailed);
                    return;
                }

                if (this.reconnectInterval) {
                    return; // A reconnect is already scheduled.
                }

                this.connectionState = 'reconnecting';

                // Exponential backoff with jitter
                const delay = Math.min(
                    this.baseReconnectDelay * Math.pow(2, this.reconnectAttempts) + Math.random() * 1000,
                    this.maxReconnectDelay
                );

                logTerminal('warn', `[Terminal] Scheduling reconnect attempt ${this.reconnectAttempts + 1} in ${delay}ms`);

                this.reconnectInterval = setTimeout(() => {
                    this.reconnectInterval = null;
                    this.reconnectAttempts++;
                    this.initializeWebSocket();
                }, delay);
            },

            sendMessage(message) {
                if (this.socket && this.socket.readyState === WebSocket.OPEN) {
                    this.socket.send(JSON.stringify(message));
                } else {
                    logTerminal('warn', '[Terminal] WebSocket not ready, message not sent:', message);
                }
            },

            sendCommandWhenReady(message) {
                if (this.isWebSocketReady()) {
                    this.sendMessage(message);
                } else {
                    this.pendingCommand = message;
                }
            },

            isConsoleMode() {
                return this.$wire?.terminalMode === 'attach';
            },

            // Focus the console command box in attach mode, otherwise the xterm.
            focusActiveInput() {
                if (this.isConsoleMode()) {
                    this.$refs.consoleInput?.focus();
                } else {
                    this.term?.focus();
                }
            },

            // Keep the xterm read-only while in console mode and load its command history.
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
                    this.$nextTick(() => this.$refs.consoleInput?.focus());
                }
                // Let the header mode selector reflect the container's current state.
                window.dispatchEvent(new CustomEvent('terminal-mode-updated', {
                    detail: {
                        attachAvailable: Boolean(this.$wire?.attachAvailable),
                        hasShell: this.$wire?.hasShell ?? true,
                        mode: this.$wire?.terminalMode ?? 'shell',
                    },
                }));
            },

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
            },

            // Text colour for the command box: the active terminal theme's foreground.
            syncConsoleForeground() {
                this.consoleForegroundColor = this.term?.options.theme?.foreground || '#ffffff';
            },

            canSubmitConsoleCommand() {
                return this.consolePendingLines.length > 0 || this.consoleCommand.trim() !== '';
            },

            // Send one printable command line to the process stdin, never terminal control bytes.
            sendConsoleLine(command) {
                if (command.trim() === '' || /[\x00-\x1f\x7f]/.test(command)) {
                    return false;
                }
                // Send the whole line plus a newline to the process stdin.
                this.sendMessage({ message: `${command}\n` });

                if (this.consoleHistory[this.consoleHistory.length - 1] !== command) {
                    this.consoleHistory.push(command);
                    this.consoleHistory = this.consoleHistory.slice(-50);
                }

                return true;
            },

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
                this.$refs.consoleInput?.focus();
            },

            flashConsoleSent() {
                clearTimeout(this.consoleSentFlashTimeout);
                this.consoleSentFlash = true;
                this.consoleSentFlashTimeout = setTimeout(() => {
                    this.consoleSentFlash = false;
                }, 300);
            },

            // A multi-line paste waits for confirmation, so pasted logs are not sent to the process by mistake.
            pasteConsoleText(event) {
                const text = event.clipboardData?.getData('text') ?? '';
                if (!/[\r\n]/.test(text)) {
                    return;
                }
                event.preventDefault();

                const lines = text.split(/\r?\n|\r/).filter((line) => line.trim() !== '');
                if (lines.length === 1) {
                    this.consoleCommand += lines[0];
                    return;
                }
                if (this.consoleCommand.trim() !== '') {
                    lines[0] = this.consoleCommand + lines[0];
                }
                this.consolePendingLines = lines;
                this.consoleCommand = '';
            },

            // Esc cancels a pending paste first, then clears the input.
            cancelConsoleInput() {
                if (this.consolePendingLines.length > 0) {
                    this.consolePendingLines = [];
                    return;
                }
                this.consoleCommand = '';
                this.consoleHistoryIndex = -1;
            },

            // Ctrl+L clears the visible output only; nothing is sent to the process.
            clearConsoleOutput() {
                this.term?.clear();
            },

            // Clicking the read-only output moves focus to the command box, unless the user is selecting text.
            focusConsoleFromOutput() {
                if (this.isConsoleMode() && !this.term?.hasSelection()) {
                    this.$refs.consoleInput?.focus();
                }
            },

            recallConsoleCommand(direction) {
                if (this.consoleHistory.length === 0) {
                    return;
                }
                if (this.consoleHistoryIndex === -1) {
                    this.consoleHistoryIndex = this.consoleHistory.length;
                }
                let index = this.consoleHistoryIndex + direction;
                index = Math.max(0, Math.min(this.consoleHistory.length, index));
                this.consoleHistoryIndex = index;
                this.consoleCommand = index >= this.consoleHistory.length ? '' : this.consoleHistory[index];
            },

            handleSocketMessage(event) {
                if (isTerminalOutputFrame(event.data)) {
                    this.writeTerminalOutput(new Uint8Array(event.data));
                    return;
                }

                // Handle pong responses
                if (event.data === 'pong') {
                    this.heartbeatMissed = 0;
                    this.lastPingTime = Date.now();
                    this.resetPingTimeout();
                    return;
                }

                if (!this.term?._initialized && event.data !== 'pty-ready') {
                    logTerminal('warn', '[Terminal] Received message before PTY initialization:', event.data);
                }

                if (event.data === 'pty-ready') {
                    this.completeTerminalSessionStart();
                    if (!this.term._initialized) {
                        this.term.open(document.getElementById('terminal'));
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
                    document.querySelector('.xterm-viewport').classList.add('scrollbar', 'rounded-sm');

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

                    // Notify parent component that terminal is connected
                    this.$wire.dispatch('terminalConnected');
                } else if (event.data === 'unprocessable') {
                    this.starting = false;
                    this.clearSessionStartTimeout();
                    if (this.term) this.term.reset();
                    this.terminalActive = false;
                    this.resetTerminalSessionCountdown();
                    this.message = '(sorry, something went wrong, please try again)';

                    // Notify parent component that terminal connection failed
                    this.$wire.dispatch('terminalDisconnected');
                } else if (event.data === 'pty-exited') {
                    this.starting = false;
                    this.exitFullscreen();
                    this.mobileToolbarCollapsed = false;
                    this.terminalActive = false;
                    this.resetTerminalSessionCountdown();
                    this.term.reset();
                    this.commandBuffer = '';

                    // Notify parent component that terminal disconnected
                    this.$wire.dispatch('terminalDisconnected');
                } else if (isTerminalSessionEndedNotice(event.data)) {
                    // The server ends the PTY next; 'pty-exited' then resets the terminal.
                    this.$wire.dispatch('error', event.data);
                } else if (isTerminalStartupRejection(event.data)) {
                    logTerminal('error', '[Terminal] Backend rejected terminal startup:', event.data);
                    this.pendingCommand = null;
                    this.terminalActive = false;
                    this.resetTerminalSessionCountdown();
                    this.failTerminalConnection(event.data, { override: true });
                } else {
                    logTerminal('warn', '[Terminal] Ignoring unknown control message:', event.data);
                }
            },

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
            },

            flowControlCallback() {
                this.pendingWrites = Math.max(0, this.pendingWrites - 1);

                if (this.pendingWrites > this.MAX_PENDING_WRITES && !this.paused) {
                    this.paused = true;
                    this.sendMessage({ pause: true });
                    return;
                }
                if (this.pendingWrites <= Math.floor(this.MAX_PENDING_WRITES / 2) && this.paused) {
                    this.paused = false;
                    this.sendMessage({ resume: true });
                    return;
                }
            },

            setupTerminalEventListeners() {
                if (!this.term) return;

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
                        this.$refs.consoleInput?.focus();
                        return false;
                    }

                    if (arg.ctrlKey && arg.code === "KeyV" && arg.type === "keydown") {
                        return false;
                    }

                    if (arg.ctrlKey && arg.code === "KeyC" && arg.type === "keydown") {
                        const selection = this.term.getSelection();
                        if (selection) {
                            navigator.clipboard.writeText(selection);
                            return false;
                        }
                    }
                    return true;
                });
            },

            /** Alpine calls this when the component leaves the page, also on wire:navigate. */
            destroy() {
                this.destroyed = true;
                this.cleanup();
                this.themeObserver?.disconnect();
                window.removeEventListener('beforeunload', this.handleBeforeUnload);
                document.removeEventListener('visibilitychange', this.handleDocumentVisibilityChange);
                if (window.onresize === this.handleWindowResize) {
                    window.onresize = null;
                }
            },


            sendTerminalInput(data) {
                if (!this.term || !this.terminalActive) {
                    return;
                }

                // Console (attach) mode only accepts commands from the input box.
                if (this.isConsoleMode()) {
                    return;
                }

                this.sendMessage({ message: data });
            },

            sendTerminalControl(sequence) {
                const terminalSequences = {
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
                    ctrlZ: '\x1a'
                };

                if (terminalSequences[sequence]) {
                    this.terminalModifier = null;
                    this.sendTerminalInput(terminalSequences[sequence]);
                }
            },

            toggleTerminalModifier(modifier) {
                this.terminalModifier = this.terminalModifier === modifier ? null : modifier;
            },

            sendTerminalKey(key) {
                let input = key;

                if (this.terminalModifier === 'ctrl') {
                    input = String.fromCharCode(key.toUpperCase().charCodeAt(0) & 31);
                } else if (this.terminalModifier === 'alt') {
                    input = `\x1b${key}`;
                }

                this.terminalModifier = null;
                this.sendTerminalInput(input);
            },

            async pasteFromClipboard() {
                if (!navigator.clipboard?.readText) {
                    this.$wire.dispatch('error', 'Clipboard paste is not available in this browser.');
                    return;
                }

                try {
                    const text = await navigator.clipboard.readText();
                    if (text) {
                        this.sendTerminalInput(text);
                    }
                } catch (error) {
                    logTerminal('warn', '[Terminal] Clipboard paste failed:', error);
                    this.$wire.dispatch('error', 'Clipboard paste permission was denied.');
                }
            },

            async copyTerminalSelection() {
                const selection = this.term?.getSelection();
                if (!selection) {
                    this.$wire.dispatch('error', 'Select terminal text before copying.');
                    return;
                }

                try {
                    await navigator.clipboard.writeText(selection);
                } catch (error) {
                    logTerminal('warn', '[Terminal] Clipboard copy failed:', error);
                    this.$wire.dispatch('error', 'Clipboard copy permission was denied.');
                }
            },

            keepAlive() {
                if (this.socket && this.socket.readyState === WebSocket.OPEN) {
                    this.sendMessage({ ping: true });
                } else if (this.connectionState === 'disconnected' && !this.authRejected) {
                    // Attempt to reconnect if we're disconnected
                    this.initializeWebSocket();
                }
            },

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
                    // Tab is now visible again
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
                        }, 5000);
                    } else if (this.wasConnectedBeforeHidden && this.connectionState !== 'connected' && !this.authRejected) {
                        // Was connected before but now disconnected - attempt reconnection
                        this.reconnectAttempts = 0;
                        this.initializeWebSocket();
                    }
                }
            },

            resetPingTimeout() {
                if (this.pingTimeoutId) {
                    clearTimeout(this.pingTimeoutId);
                }

                this.pingTimeoutId = setTimeout(() => {
                    this.heartbeatMissed++;
                    logTerminal('warn', `[Terminal] Ping timeout - missed ${this.heartbeatMissed}/${this.maxHeartbeatMisses}`);

                    if (this.heartbeatMissed >= this.maxHeartbeatMisses) {
                        logTerminal('error', '[Terminal] Too many missed heartbeats, closing connection');
                        this.socket.close(1001, 'Heartbeat timeout');
                    }
                }, this.pingTimeout);
            },

            checkIfProcessIsRunningAndKillIt() {
                this.sendMessage({ checkActive: 'force' });
            },

            /**
             * While the software keyboard is open, shrink the fullscreen shell to the
             * visual viewport so xterm rows and the mobile key row stay visible above
             * the keyboard. Inline !important is required to outrank the stylesheet's
             * `inset: 0 !important` / `height: auto !important` fullscreen rules.
             */
            syncFullscreenShellWithKeyboard(viewport) {
                const wrapper = this.$refs.terminalWrapper;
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
            },

            makeFullscreen() {
                if (this.fullscreen) {
                    this.exitFullscreen();
                } else {
                    this.enterFullscreen();
                }
            },

            /**
             * Keep the terminal in-place (no document.body reparent). Livewire morphs
             * recreate missing children when nodes leave the component tree, which left
             * an empty console shell and dumped the real xterm below the page.
             *
             * Instead, neutralize ancestor isolation/transform/filter/overflow so
             * position:fixed + z-index can cover the viewport above sidebar/top bar.
             */
            enterFullscreen() {
                const wrapper = this.$refs.terminalWrapper;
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
                this.updateKeyboardInset?.();
                this.scheduleTerminalResize();
            },

            exitFullscreen() {
                const wrapper = this.$refs.terminalWrapper;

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
                this.updateKeyboardInset?.();
                this.scheduleTerminalResize();
            },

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
            },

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
            },

            patchAncestorsForFullscreen(fromEl) {
                this.restoreAncestorsAfterFullscreen();
                this.fullscreenAncestorPatches = [];

                let node = fromEl.parentElement;
                while (node && node !== document.documentElement) {
                    this.fullscreenAncestorPatches.push({
                        el: node,
                        isolation: node.style.getPropertyValue('isolation'),
                        transform: node.style.getPropertyValue('transform'),
                        filter: node.style.getPropertyValue('filter'),
                        backdropFilter: node.style.getPropertyValue('backdrop-filter'),
                        contain: node.style.getPropertyValue('contain'),
                        overflow: node.style.getPropertyValue('overflow'),
                        overflowX: node.style.getPropertyValue('overflow-x'),
                        overflowY: node.style.getPropertyValue('overflow-y'),
                        willChange: node.style.getPropertyValue('will-change'),
                        perspective: node.style.getPropertyValue('perspective'),
                        zIndex: node.style.getPropertyValue('z-index'),
                        position: node.style.getPropertyValue('position'),
                    });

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
                    const existing = this.fullscreenAncestorPatches.find((patch) => patch.el === main);
                    if (!existing) {
                        this.fullscreenAncestorPatches.push({
                            el: main,
                            isolation: main.style.getPropertyValue('isolation'),
                            transform: main.style.getPropertyValue('transform'),
                            filter: main.style.getPropertyValue('filter'),
                            backdropFilter: main.style.getPropertyValue('backdrop-filter'),
                            contain: main.style.getPropertyValue('contain'),
                            overflow: main.style.getPropertyValue('overflow'),
                            overflowX: main.style.getPropertyValue('overflow-x'),
                            overflowY: main.style.getPropertyValue('overflow-y'),
                            willChange: main.style.getPropertyValue('will-change'),
                            perspective: main.style.getPropertyValue('perspective'),
                            zIndex: main.style.getPropertyValue('z-index'),
                            position: main.style.getPropertyValue('position'),
                        });
                    }

                    if (getComputedStyle(main).position === 'static') {
                        main.style.setProperty('position', 'relative', 'important');
                    }
                    main.style.setProperty('z-index', '100001', 'important');
                }
            },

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
            },

            /**
             * Older fullscreen code reparented the wrapper to document.body. Livewire then
             * recreated an empty shell in-place. Pull any stray terminal hosts back home.
             */
            salvageStrayFullscreenNodes() {
                const host = document.getElementById('terminal-container');
                if (!host) {
                    return;
                }

                const wrapper = this.$refs.terminalWrapper;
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
            },

            scheduleTerminalResize() {
                this.$nextTick(() => {
                    // Multi-pass fit: Alpine class swaps need a couple frames before the
                    // host has a stable clientHeight for FitAddon.
                    this.resizeTerminal();
                    requestAnimationFrame(() => {
                        this.resizeTerminal();
                        setTimeout(() => this.resizeTerminal(), 50);
                        setTimeout(() => this.resizeTerminal(), 150);
                    });
                });
            },

            resizeTerminal() {
                if (!this.terminalActive || !this.term || !this.fitAddon) {
                    return;
                }

                try {
                    const terminalElement = document.getElementById('terminal');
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
            },

            // Utility method to get connection status for debugging
            getConnectionStatus() {
                return {
                    state: this.connectionState,
                    readyState: this.socket ? this.socket.readyState : 'No socket',
                    reconnectAttempts: this.reconnectAttempts,
                    pendingWrites: this.pendingWrites,
                    paused: this.paused,
                    lastPingTime: this.lastPingTime,
                    heartbeatMissed: this.heartbeatMissed
                };
            },

            // Helper method to dispatch custom events
            dispatchEvent(eventName, detail = null) {
                const event = new CustomEvent(eventName, {
                    detail: detail,
                    bubbles: true
                });
                this.$el.dispatchEvent(event);
            },

            // Check if WebSocket is ready for commands
            isWebSocketReady() {
                return this.connectionState === 'connected' &&
                    this.socket &&
                    this.socket.readyState === WebSocket.OPEN;
            }
        };
    }

    window.Alpine.data('terminalData', terminalData);
}
