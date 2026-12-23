// The Alpine x-data of the terminal section in livewire/project/shared/execute-container-command.blade.php and
// livewire/terminal/index.blade.php: the console theme and the mode selector of the toolbar.
import type { TerminalBridge, TerminalMode, TerminalModeDetail } from './bridge.svelte';
import { savedConsoleTheme } from './themes';

export class ConsoleToolbar {
    consoleTheme = $state('system');
    themeOpen = $state(false);
    modeOpen = $state(false);
    attachAvailable = $state(false);
    hasShell = $state(true);
    terminalMode = $state<TerminalMode>('shell');

    #bridge: TerminalBridge;
    #reconnect: (mode: TerminalMode) => void;

    /** @param reconnect Livewire.dispatch('set-terminal-mode'): Terminal::setMode() starts the session again. */
    constructor(bridge: TerminalBridge, reconnect: (mode: TerminalMode) => void) {
        this.#bridge = bridge;
        this.#reconnect = reconnect;
    }

    /** x-init and the terminal-mode-updated / terminal-starting listeners. Returns the cleanup; call it in an $effect. */
    listen(): () => void {
        this.consoleTheme = savedConsoleTheme();
        localStorage.setItem('coolify-console-theme', this.consoleTheme);
        this.#bridge.onModeApplied = (detail: TerminalModeDetail) => {
            this.attachAvailable = detail.attachAvailable;
            this.terminalMode = detail.mode;
            this.hasShell = detail.hasShell;
        };
        this.#bridge.onStarting = () => (this.consoleTheme = savedConsoleTheme());

        return () => {
            this.#bridge.onModeApplied = null;
            this.#bridge.onStarting = null;
        };
    }

    setTheme(theme: string): void {
        this.consoleTheme = theme;
        this.themeOpen = false;
        localStorage.setItem('coolify-console-theme', theme);
        this.#bridge.setTheme(theme);
    }

    setTerminalMode(mode: TerminalMode): void {
        this.modeOpen = false;
        if (this.terminalMode === mode || (mode === 'shell' && !this.hasShell)) {
            return;
        }
        this.terminalMode = mode;
        this.#bridge.beginSessionStart();
        this.#reconnect(mode);
    }
}
