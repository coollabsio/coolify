// The Alpine x-data of the terminal section in livewire/project/shared/execute-container-command.blade.php and
// livewire/terminal/index.blade.php: the console theme and the mode selector of the toolbar.
import type { TerminalMode } from './bridge.svelte';
import { savedConsoleTheme } from './themes';

export class ConsoleToolbar {
    consoleTheme = $state('system');
    themeOpen = $state(false);
    modeOpen = $state(false);
    attachAvailable = $state(false);
    hasShell = $state(true);
    terminalMode = $state<TerminalMode>('shell');

    #reconnect: (mode: TerminalMode) => void;

    /** @param reconnect Livewire.dispatch('set-terminal-mode'): Terminal::setMode() starts the session again. */
    constructor(reconnect: (mode: TerminalMode) => void) {
        this.#reconnect = reconnect;
    }

    /** x-init and the window listeners. Returns the cleanup; call it in an $effect. */
    listen(): () => void {
        this.consoleTheme = savedConsoleTheme();
        localStorage.setItem('coolify-console-theme', this.consoleTheme);
        const onModeUpdated = (event: Event) => {
            const detail = (event as CustomEvent<{ attachAvailable: boolean; mode: TerminalMode; hasShell: boolean }>).detail;
            this.attachAvailable = detail.attachAvailable;
            this.terminalMode = detail.mode;
            this.hasShell = detail.hasShell;
        };
        const onStarting = () => (this.consoleTheme = savedConsoleTheme());
        window.addEventListener('terminal-mode-updated', onModeUpdated);
        window.addEventListener('terminal-starting', onStarting);

        return () => {
            window.removeEventListener('terminal-mode-updated', onModeUpdated);
            window.removeEventListener('terminal-starting', onStarting);
        };
    }

    setTheme(theme: string): void {
        this.consoleTheme = theme;
        this.themeOpen = false;
        localStorage.setItem('coolify-console-theme', theme);
        window.dispatchEvent(new CustomEvent('terminal-theme-change', { detail: { theme } }));
    }

    setTerminalMode(mode: TerminalMode): void {
        this.modeOpen = false;
        if (this.terminalMode === mode || (mode === 'shell' && !this.hasShell)) {
            return;
        }
        this.terminalMode = mode;
        window.dispatchEvent(new CustomEvent('terminal-starting'));
        this.#reconnect(mode);
    }
}
