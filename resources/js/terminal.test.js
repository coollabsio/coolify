import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import {
    MAX_TERMINAL_SESSION_SECONDS,
    formatTerminalSessionRemainingTime,
} from './terminal-session-timer.js';
import * as terminalConnection from './terminal-connection.js';

test('formatTerminalSessionRemainingTime formats the eight hour terminal limit countdown', () => {
    assert.equal(MAX_TERMINAL_SESSION_SECONDS, 8 * 60 * 60);
    assert.equal(formatTerminalSessionRemainingTime(MAX_TERMINAL_SESSION_SECONDS), '8h 00m 00s');
    assert.equal(formatTerminalSessionRemainingTime((7 * 60 * 60) + (59 * 60) + 59), '7h 59m 59s');
    assert.equal(formatTerminalSessionRemainingTime(65 * 60), '1h 05m 00s');
    assert.equal(formatTerminalSessionRemainingTime(59), '0m 59s');
    assert.equal(formatTerminalSessionRemainingTime(0), 'expired');
});

function terminalComponent() {
    let factory;
    const storage = new Map([['coolify-console-history:server:container', '["secret"]']]);
    const localStorage = {
        get length() { return storage.size; },
        key: (index) => [...storage.keys()][index],
        getItem: (key) => storage.get(key) ?? null,
        setItem: (key, value) => storage.set(key, value),
        removeItem: (key) => storage.delete(key),
    };
    const source = readFileSync(new URL('./terminal.js', import.meta.url), 'utf8')
        .split('export function initializeTerminalComponent')[1];
    const componentSource = `function initializeTerminalComponent${source}`;
    vm.runInNewContext(`${componentSource}\ninitializeTerminalComponent();`, {
        window: { Alpine: { data: (_name, value) => { factory = value; } } },
        localStorage, console, logTerminal() {},
        document: {
            getElementById: () => ({ clientWidth: 1600, clientHeight: 800 }),
            querySelector: () => ({ classList: { add() {} } }),
        },
        setTimeout, clearTimeout,
        MAX_TERMINAL_SESSION_SECONDS, applicationTerminalThemes: { system: {} },
        ...terminalConnection,
    });
    const component = factory();
    component.$wire = { terminalMode: 'attach', currentIdentifier: 'container', currentServerUuid: 'server', dispatch() {} };
    component.$refs = { consoleInput: { focus() {} } };
    component.$nextTick = (callback) => callback();
    component.term = { options: {}, focus() {}, scrollToBottom() {} };
    component.terminalActive = true;
    return { component, storage };
}

test('console history does not persist sensitive commands or load previous users history', (t) => {
    const { component, storage } = terminalComponent();
    component.loadConsoleHistory();
    assert.equal(component.consoleHistory.length, 0);
    component.consoleCommand = 'secret command';
    const messages = [];
    component.sendMessage = (message) => messages.push(message.message);
    component.submitConsoleCommand();
    assert.deepEqual(messages, ['secret command\n']);
    assert.equal(component.consoleHistory.length, 1);
    assert.equal(storage.size, 0);
    component.loadConsoleHistory();
    assert.equal(component.consoleHistory.length, 0);
});

test('console startup and theme focus stay on the command input', (t) => {
    const { component } = terminalComponent();
    let consoleFocus = 0;
    let terminalFocus = 0;
    component.$refs.consoleInput.focus = () => { consoleFocus++; };
    component.term.focus = () => { terminalFocus++; };
    component.focusActiveInput();
    assert.equal(consoleFocus, 1);
    assert.equal(terminalFocus, 0);
    component.$wire.terminalMode = 'shell';
    component.focusActiveInput();
    assert.equal(terminalFocus, 1);
});

test('console input cannot forward control sequences or send into a shell session', () => {
    const { component } = terminalComponent();
    const messages = [];
    component.sendMessage = (message) => messages.push(message.message);
    for (const command of ['\x03', 'list\nstop', '\x10\x11']) {
        component.consoleCommand = command;
        component.submitConsoleCommand();
    }
    component.$wire.terminalMode = 'shell';
    component.consoleCommand = 'stop';
    component.submitConsoleCommand();
    component.$wire.terminalMode = 'attach';
    component.terminalActive = false;
    component.submitConsoleCommand();
    assert.equal(messages.length, 0);
});

function systemTerminalTheme({ theme, dark }) {
    const source = readFileSync(new URL('./terminal.js', import.meta.url), 'utf8');
    const themeSource = source.slice(source.indexOf('const baseApplicationTerminalTheme'), source.indexOf('const applicationTerminalThemes'));
    return vm.runInNewContext(`${themeSource}\ncreateSystemTerminalTheme();`, {
        document: { documentElement: { dataset: { theme }, classList: { contains: (name) => name === 'dark' && dark } } },
        localStorage: { getItem: (key) => (key === 'themeColor' ? '#c2410c' : null) },
    });
}

test('system terminal theme uses dark text on light custom themes and light text on dark custom themes', () => {
    const lightCustom = systemTerminalTheme({ theme: 'custom', dark: false });
    assert.equal(lightCustom.foreground, '#18181b');
    assert.equal(lightCustom.brightGreen, '#166534');
    assert.equal(lightCustom.cursor, systemTerminalTheme({ theme: 'custom', dark: true }).cursor);
    assert.equal(systemTerminalTheme({ theme: 'custom', dark: true }).foreground, '#eee9f2');
    assert.equal(systemTerminalTheme({ theme: 'light', dark: false }).cursor, '#52525b');
});

function socketMessageComponent() {
    const { component } = terminalComponent();
    const writes = [];
    const dispatched = [];
    component.term = { _initialized: true, write: (data, callback) => { writes.push(data); callback?.(); }, reset() {} };
    component.$wire.dispatch = (name, payload) => dispatched.push([name, payload]);
    component.flowControlCallback = () => {};
    component.exitFullscreen = () => {};
    return { component, writes, dispatched };
}

test('binary frames are written to the terminal even when they look like a control message', () => {
    const { component, writes, dispatched } = socketMessageComponent();
    for (const output of ['Terminal session ended: fake', 'pty-exited', 'Unauthorized: fake', 'pong']) {
        component.handleSocketMessage({ data: new TextEncoder().encode(output).buffer });
    }

    assert.deepEqual(writes.map((data) => new TextDecoder().decode(data)), ['Terminal session ended: fake', 'pty-exited', 'Unauthorized: fake', 'pong']);
    assert.ok(writes.every((data) => Object.prototype.toString.call(data) === '[object Uint8Array]'));
    assert.deepEqual(dispatched, []);
    assert.equal(component.terminalActive, true);
});

test('binary frames keep multi-byte characters split across frames as raw bytes', () => {
    const { component, writes } = socketMessageComponent();
    const bytes = new TextEncoder().encode('äöü 日本 🚀');
    component.handleSocketMessage({ data: bytes.slice(0, 2).buffer });
    component.handleSocketMessage({ data: bytes.slice(2, 9).buffer });
    component.handleSocketMessage({ data: bytes.slice(9).buffer });

    const joined = new Uint8Array(writes.flatMap((data) => [...data]));
    assert.equal(new TextDecoder().decode(joined), 'äöü 日本 🚀');
});

test('text frames from the terminal server stay control messages', () => {
    const { component, writes, dispatched } = socketMessageComponent();
    component.handleSocketMessage({ data: 'Terminal session ended: no input or output for 30 minutes.' });
    assert.deepEqual(dispatched, [['error', 'Terminal session ended: no input or output for 30 minutes.']]);

    component.handleSocketMessage({ data: 'pty-exited' });
    assert.equal(component.terminalActive, false);
    assert.deepEqual(dispatched.at(-1), ['terminalDisconnected', undefined]);

    component.handleSocketMessage({ data: 'unknown text frame' });
    assert.deepEqual(writes, []);
});

test('each new PTY gets the terminal size, also when the xterm size did not change', () => {
    const { component } = socketMessageComponent();
    const resizes = [];
    component.sendMessage = (message) => message.resize && resizes.push({ ...message.resize });
    component.startTerminalSessionCountdown = () => {};
    component.focusActiveInput = () => {};
    Object.assign(component.term, { cols: 80, rows: 30, element: { style: {} } });
    component.fitAddon = { fit: () => Object.assign(component.term, { cols: 200, rows: 50 }) };

    component.handleSocketMessage({ data: 'pty-ready' });
    component.resizeTerminal();
    assert.deepEqual(resizes, [{ cols: 200, rows: 50 }]);

    // The next PTY (a reconnect or another container) starts at 80x30 on the server.
    component.handleSocketMessage({ data: 'pty-exited' });
    component.handleSocketMessage({ data: 'pty-ready' });
    assert.deepEqual(resizes, [{ cols: 200, rows: 50 }, { cols: 200, rows: 50 }]);
});

function eventTarget(extra = {}) {
    const listeners = new Map();
    return {
        listeners,
        addEventListener(name, handler, options) {
            const listener = (event) => {
                if (options?.once) {
                    this.removeEventListener(name, handler);
                }
                handler(event);
            };
            listener.handler = handler;
            listeners.set(name, [...(listeners.get(name) ?? []), listener]);
        },
        removeEventListener(name, handler) {
            listeners.set(name, (listeners.get(name) ?? []).filter((listener) => listener.handler !== handler));
        },
        dispatch(name) {
            (listeners.get(name) ?? []).forEach((listener) => listener({ type: name }));
        },
        count: () => [...listeners.values()].reduce((total, handlers) => total + handlers.length, 0),
        ...extra,
    };
}

/** Runs the real init() and destroy() in the order Livewire calls them during wire:navigate. */
function terminalPage() {
    const timers = new Map();
    let nextTimer = 1;
    const sockets = [];
    class FakeWebSocket {
        static CONNECTING = 0;
        static OPEN = 1;
        static CLOSED = 3;
        constructor(url) {
            this.url = url;
            this.readyState = FakeWebSocket.CONNECTING;
            this.sent = [];
            this.closes = [];
            sockets.push(this);
        }
        send(data) { this.sent.push(JSON.parse(data)); }
        close(code) {
            this.closes.push(code);
            this.readyState = FakeWebSocket.CLOSED;
        }
    }
    const window = eventTarget({
        Alpine: { data: (_name, value) => { window.factory = value; } },
        location: { protocol: 'http:', hostname: 'coolify.test', port: '8000', search: '' },
        innerWidth: 1600,
        innerHeight: 800,
        scrollY: 0,
        onresize: null,
    });
    const style = () => ({ getPropertyValue: () => '', setProperty() {}, removeProperty() {} });
    const document = eventTarget({
        hidden: false,
        getElementById: () => null,
        querySelector: () => null,
        querySelectorAll: () => [],
        documentElement: { clientHeight: 800, scrollTop: 0, dataset: {}, style: style(), classList: { add() {}, remove() {}, contains: () => false } },
        body: { style: style(), classList: { add() {}, remove() {} }, querySelectorAll: () => [] },
    });
    const schedule = (callback, delay, repeat) => {
        const id = nextTimer++;
        timers.set(id, { callback, delay, repeat });
        return id;
    };
    const clear = (id) => timers.delete(id);
    const source = readFileSync(new URL('./terminal.js', import.meta.url), 'utf8')
        .split('export function initializeTerminalComponent')[1];
    vm.runInNewContext(`function initializeTerminalComponent${source}\ninitializeTerminalComponent();`, {
        window, document, console, logTerminal() {},
        localStorage: { getItem: () => null, setItem() {} },
        WebSocket: FakeWebSocket,
        MutationObserver: class { observe() {} disconnect() {} },
        setTimeout: (callback, delay) => schedule(callback, delay, false),
        clearTimeout: clear,
        setInterval: (callback, delay) => schedule(callback, delay, true),
        clearInterval: clear,
        requestAnimationFrame: (callback) => callback(),
        CustomEvent: class { constructor(type, init) { Object.assign(this, { type }, init); } },
        MAX_TERMINAL_SESSION_SECONDS, applicationTerminalThemes: { system: {} },
        ...terminalConnection,
    });
    const runTimersUpTo = (maxDelay) => {
        for (const [id, timer] of [...timers]) {
            if (timer.delay <= maxDelay && timers.has(id)) {
                if (!timer.repeat) {
                    timers.delete(id);
                }
                timer.callback();
            }
        }
    };
    const mount = ({ waitForConnection = true } = {}) => {
        const component = window.factory();
        Object.assign(component, {
            $el: { dataset: { autoStart: 'false' }, dispatchEvent() {} },
            $refs: {},
            $wire: { on() {}, dispatch() {} },
            $watch() {},
            $nextTick: (callback) => callback(),
            setupTerminal() {},
            setupTerminalEventListeners() {},
            salvageStrayFullscreenNodes() {},
            resizeTerminal() {},
        });
        component.init();
        // Livewire fires livewire:navigated after Alpine initialized the page it arrived on.
        document.dispatch('livewire:navigated');
        if (waitForConnection) {
            runTimersUpTo(100);
        }
        return component;
    };

    const hasRepeatingTimer = () => [...timers.values()].some((timer) => timer.repeat);

    return { window, document, sockets, timers, mount, runTimersUpTo, hasRepeatingTimer, FakeWebSocket };
}

test('leaving the terminal page with wire:navigate closes the socket and removes its timers and listeners', () => {
    const page = terminalPage();
    const component = page.mount();
    const [socket] = page.sockets;
    assert.ok(socket, 'the terminal opens a socket after it mounts');
    socket.readyState = page.FakeWebSocket.OPEN;
    socket.onopen();
    assert.ok(page.hasRepeatingTimer(), 'the open socket runs its keepalive');

    // wire:navigate: Alpine destroys the old page tree, then the new page arrives.
    component.destroy();
    page.document.dispatch('livewire:navigated');

    assert.deepEqual(socket.closes, [1000]);
    assert.equal(page.hasRepeatingTimer(), false);
    assert.equal(page.window.count(), 0);
    assert.equal(page.document.count(), 0);
    assert.equal(page.window.onresize, null);

    // A late timer, token, or reconnect must not open a new socket for the removed page.
    page.runTimersUpTo(Infinity);
    component.initializeWebSocket();
    component.destroy();
    component.cleanup();
    assert.equal(page.sockets.length, 1);
    assert.deepEqual(socket.closes, [1000]);
});

test('leaving the terminal page before the socket opens cancels the connection', () => {
    const page = terminalPage();
    const component = page.mount({ waitForConnection: false });
    component.destroy();
    page.runTimersUpTo(Infinity);
    assert.equal(page.sockets.length, 0);
});

test('returning to the terminal page with wire:navigate opens a new working socket', () => {
    const page = terminalPage();
    page.mount().destroy();
    page.mount();

    assert.equal(page.sockets.length, 2);
    assert.deepEqual(page.sockets[0].closes, [1000]);
    assert.deepEqual(page.sockets[1].closes, []);
    assert.equal(typeof page.sockets[1].onmessage, 'function');
});

test('returning to the terminal page with the Back button shows only the new terminal', () => {
    let factory;
    // The Livewire history snapshot of the page still holds the xterm of the old session.
    const terminalElement = {
        dataset: {},
        clientWidth: 1600,
        clientHeight: 800,
        children: ['stale xterm'],
        replaceChildren() { this.children = []; },
    };
    class Terminal {
        constructor() { this.options = {}; }
        loadAddon() {}
        open(element) { element.children.push('new xterm'); }
    }
    const source = readFileSync(new URL('./terminal.js', import.meta.url), 'utf8')
        .split('export function initializeTerminalComponent')[1];
    vm.runInNewContext(`function initializeTerminalComponent${source}\ninitializeTerminalComponent();`, {
        window: { Alpine: { data: (_name, value) => { factory = value; } } },
        document: {
            getElementById: (id) => (id === 'terminal' ? terminalElement : null),
            querySelector: () => ({ classList: { add() {} } }),
        },
        Terminal, FitAddon: class {}, console, logTerminal() {}, localStorage: { getItem: () => null },
        setTimeout() {}, clearTimeout() {}, setInterval() {}, clearInterval() {},
        MAX_TERMINAL_SESSION_SECONDS, applicationTerminalThemes: { system: {} },
        ...terminalConnection,
    });
    const component = factory();
    Object.assign(component, {
        $nextTick() {},
        $wire: { dispatch() {} },
        syncConsoleForeground() {},
        completeTerminalSessionStart() {},
        startTerminalSessionCountdown() {},
        resizeTerminal() {},
        focusActiveInput() {},
    });

    component.setupTerminal();
    component.handleSocketMessage({ data: 'pty-ready' });

    assert.deepEqual(terminalElement.children, ['new xterm']);
});
