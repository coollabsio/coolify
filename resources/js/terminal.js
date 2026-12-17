import { createTerminalState, TerminalController } from './terminal-core.js';
import { createXterm } from './terminal-xterm.js';

/**
 * Registers the Alpine data `terminalData` of the Livewire terminal (livewire/project/shared/terminal.blade.php):
 * a thin wrapper of the TerminalController of terminal-core.js. The Alpine data is the reactive state of the
 * controller; `$wire` carries the token, the session failures, and the connection state.
 */
export function initializeTerminalComponent() {
    function terminalData() {
        /** @type {TerminalController|null} */
        let controller = null;

        return {
            ...createTerminalState(),

            init() {
                controller = new TerminalController({
                    state: this,
                    autoStart: this.$el.dataset.autoStart === 'true',
                    elements: {
                        root: () => this.$el,
                        wrapper: () => this.$refs.terminalWrapper,
                        terminal: () => document.getElementById('terminal'),
                        consoleInput: () => this.$refs.consoleInput,
                    },
                    createXterm,
                    nextTick: (callback) => this.$nextTick(callback),
                    isConsoleMode: () => this.$wire?.terminalMode === 'attach',
                    getConfig: () => window.terminalConfig ?? {},
                    onError: (message) => this.$wire.dispatch('error', message),
                    onConnected: () => this.$wire.dispatch('terminalConnected'),
                    onDisconnected: () => this.$wire.dispatch('terminalDisconnected'),
                    onWebSocketReady: () => {
                        this.$el.dispatchEvent(new CustomEvent('terminal-websocket-ready', { detail: null, bubbles: true }));
                    },
                    // Let the header mode selector reflect the container's current state.
                    onConsoleModeApplied: () => {
                        window.dispatchEvent(new CustomEvent('terminal-mode-updated', {
                            detail: {
                                attachAvailable: Boolean(this.$wire?.attachAvailable),
                                hasShell: this.$wire?.hasShell ?? true,
                                mode: this.$wire?.terminalMode ?? 'shell',
                            },
                        }));
                    },
                });
                controller.mount();

                this.$wire.on('send-terminal-token', ([token]) => controller.receiveToken(token));

                // Coolify did not issue a token (container stopped, no shell, access denied).
                this.$wire.on('terminal-session-failed', ({ message }) => controller.failTerminalSessionStart(message));

                // The page shows a container picker; nothing starts until the user chooses.
                this.$wire.on('terminal-auto-start-cancelled', () => controller.cancelTerminalAutoStart());

                this.$wire.on('terminal-should-focus', () => controller.focusWhenReady());

                document.addEventListener('livewire:navigated', () => controller.cleanup(), { once: true });
            },

            destroy() {
                controller?.destroy();
            },

            beginTerminalSessionStart() {
                controller?.beginTerminalSessionStart();
            },

            setTerminalTheme(themeName) {
                controller?.setTerminalTheme(themeName);
            },

            reloadTerminalPage() {
                controller?.reloadTerminalPage();
            },

            terminalSessionRemainingLabel() {
                return controller?.terminalSessionRemainingLabel() ?? '';
            },

            terminalSessionTimerClass() {
                return controller?.terminalSessionTimerClass() ?? '';
            },

            canSubmitConsoleCommand() {
                return controller?.canSubmitConsoleCommand() ?? false;
            },

            submitConsoleCommand() {
                controller?.submitConsoleCommand();
            },

            pasteConsoleText(event) {
                controller?.pasteConsoleText(event);
            },

            cancelConsoleInput() {
                controller?.cancelConsoleInput();
            },

            clearConsoleOutput() {
                controller?.clearConsoleOutput();
            },

            recallConsoleCommand(direction) {
                controller?.recallConsoleCommand(direction);
            },

            focusConsoleFromOutput() {
                controller?.focusConsoleFromOutput();
            },

            pasteFromClipboard() {
                return controller?.pasteFromClipboard();
            },

            copyTerminalSelection() {
                return controller?.copyTerminalSelection();
            },

            sendTerminalControl(sequence) {
                controller?.sendTerminalControl(sequence);
            },

            toggleTerminalModifier(modifier) {
                controller?.toggleTerminalModifier(modifier);
            },

            sendTerminalKey(key) {
                controller?.sendTerminalKey(key);
            },

            makeFullscreen() {
                controller?.makeFullscreen();
            },

            getConnectionStatus() {
                return controller?.getConnectionStatus();
            },
        };
    }

    window.Alpine.data('terminalData', terminalData);
}
