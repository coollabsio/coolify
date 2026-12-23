// The browser-only part of the terminal: xterm, its fit addon and stylesheet, and the debug switch.
// terminal-core.js gets `createXterm` from here, so the core runs under `node --test` without xterm.
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { FitAddon } from '@xterm/addon-fit';

// ?terminal-debug=1 turns the terminal debug log on for this browser, ?terminal-debug=0 turns it off.
const terminalDebugParameter = new URLSearchParams(window.location.search).get('terminal-debug');

if (terminalDebugParameter === '1' || terminalDebugParameter === '0') {
    localStorage.setItem('coolify-terminal-debug', terminalDebugParameter);
}

/** @returns {{ term: Terminal, fitAddon: FitAddon }} */
export function createXterm(options) {
    const term = new Terminal(options);
    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);

    return { term, fitAddon };
}
