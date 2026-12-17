/**
 * Registers the Alpine data of the terminal, or passes its factory to `register` (the Svelte terminal).
 * The object has the state and the methods of livewire/project/shared/terminal.blade.php.
 */
export function initializeTerminalComponent(register?: (factory: () => Record<string, any> & { terminalActive: boolean }) => void): void;
