export type TerminalConnectionState = 'connecting' | 'connected' | 'disconnected' | 'reconnecting';

/** The state that the terminal markup shows; the host makes it reactive. */
export type TerminalState = {
    fullscreen: boolean;
    terminalActive: boolean;
    starting: boolean;
    message: string;
    connectionState: TerminalConnectionState;
    reconnectAttempts: number;
    connectionError: string | null;
    mobileToolbarCollapsed: boolean;
    terminalModifier: 'ctrl' | 'alt' | null;
    consoleCommand: string;
    consolePendingLines: string[];
    consoleSentFlash: boolean;
    consoleForegroundColor: string;
    keyboardInset: number;
    keyboardAnchorTop: number;
    terminalSessionRemainingSeconds: number | null;
    selectedTheme: string;
};

export type TerminalXterm = { term: { dispose(): void } & Record<string, any>; fitAddon: { fit(): void } };

export type TerminalControllerOptions = {
    state: TerminalState;
    /** `root` is #terminal-container, `wrapper` the element that goes fullscreen, `terminal` the xterm host (#terminal). */
    elements: {
        root: () => HTMLElement | null | undefined;
        wrapper: () => HTMLElement | null | undefined;
        terminal: () => HTMLElement | null | undefined;
        consoleInput: () => HTMLInputElement | null | undefined;
    };
    createXterm: (options: Record<string, unknown>) => TerminalXterm;
    /** Runs after the host rendered the latest state. */
    nextTick: (callback: () => void) => void;
    /** Whether the session is in console (attach) mode. */
    isConsoleMode: () => boolean;
    /** The `constants.terminal.*` config: the WebSocket address of the terminal server. */
    getConfig?: () => { protocol?: string; host?: string; port?: string | number };
    /** A session is requested without a user action: wait for it from the start. */
    autoStart?: boolean;
    /** Show an error toast. */
    onError?: (message: string) => void;
    /** A PTY is ready. */
    onConnected?: () => void;
    /** The PTY ended or the connection was lost. */
    onDisconnected?: () => void;
    /** The WebSocket (re)opened. */
    onWebSocketReady?: () => void;
    /** A token arrived and the console mode was applied. */
    onConsoleModeApplied?: () => void;
};

export class TerminalController {
    constructor(options: TerminalControllerOptions);
    readonly state: TerminalState;
    mount(): void;
    /** Leave the page: end the process and close the socket. */
    cleanup(): void;
    /** The host unmounts without a page load: tear everything down without reconnects or toasts. */
    dispose(): void;
    receiveToken(token: string): void;
    beginTerminalSessionStart(): void;
    failTerminalSessionStart(message?: string | null): void;
    cancelTerminalAutoStart(): void;
    focusWhenReady(): void;
    setTerminalTheme(themeName: string): void;
    reloadTerminalPage(): void;
    terminalSessionRemainingLabel(): string;
    terminalSessionTimerClass(): string;
    canSubmitConsoleCommand(): boolean;
    submitConsoleCommand(): void;
    pasteConsoleText(event: ClipboardEvent): void;
    cancelConsoleInput(): void;
    clearConsoleOutput(): void;
    recallConsoleCommand(direction: -1 | 1): void;
    focusConsoleFromOutput(): void;
    pasteFromClipboard(): Promise<void>;
    copyTerminalSelection(): Promise<void>;
    sendTerminalControl(sequence: string): void;
    toggleTerminalModifier(modifier: 'ctrl' | 'alt'): void;
    sendTerminalKey(key: string): void;
    makeFullscreen(): void;
    exitFullscreen(): void;
}

export function createTerminalController(options: TerminalControllerOptions): TerminalController;
export function createTerminalState(): TerminalState;
export function terminalLoadingLabel(state: Pick<TerminalState, 'connectionState' | 'reconnectAttempts' | 'starting'>): string;
export function terminalWebSocketUrl(location: { protocol: string; hostname: string; port: string }, config?: { protocol?: string; host?: string; port?: string | number }): string;
export function terminalReconnectDelay(reconnectAttempts: number, random?: number): number;
