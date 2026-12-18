import test from 'node:test';
import assert from 'node:assert/strict';
import {
    MAX_TERMINAL_SESSION_SECONDS,
    formatTerminalSessionRemainingTime,
} from './terminal-session-timer.js';
import { TERMINAL_CONNECTION_ERRORS } from './terminal-connection.js';
import { createSystemTerminalTheme } from './terminal-themes.js';
import { createTerminalState, TERMINAL_RECONNECT, TerminalController } from './terminal-core.js';

test('formatTerminalSessionRemainingTime formats the eight hour terminal limit countdown', () => {
    assert.equal(MAX_TERMINAL_SESSION_SECONDS, 8 * 60 * 60);
    assert.equal(formatTerminalSessionRemainingTime(MAX_TERMINAL_SESSION_SECONDS), '8h 00m 00s');
    assert.equal(formatTerminalSessionRemainingTime((7 * 60 * 60) + (59 * 60) + 59), '7h 59m 59s');
    assert.equal(formatTerminalSessionRemainingTime(65 * 60), '1h 05m 00s');
    assert.equal(formatTerminalSessionRemainingTime(59), '0m 59s');
    assert.equal(formatTerminalSessionRemainingTime(0), 'expired');
});

/** A WebSocket that the test opens, answers, and closes. */
class FakeWebSocket {
    static CONNECTING = 0;
    static OPEN = 1;
    static CLOSING = 2;
    static CLOSED = 3;
    static instances = [];

    constructor(url) {
        this.url = url;
        this.readyState = FakeWebSocket.CONNECTING;
        this.sent = [];
        FakeWebSocket.instances.push(this);
    }

    send(data) {
        this.sent.push(JSON.parse(data));
    }

    open() {
        this.readyState = FakeWebSocket.OPEN;
        this.onopen?.();
    }

    close(code = 1006, reason = '') {
        (this.closes ??= []).push(code);
        this.readyState = FakeWebSocket.CLOSED;
        this.onclose?.({ code, reason });
    }
}

function installBrowserGlobals(storageEntries = []) {
    const storage = new Map(storageEntries);
    const listeners = () => ({ addEventListener() {}, removeEventListener() {} });
    Object.assign(globalThis, {
        localStorage: {
            get length() { return storage.size; },
            key: (index) => [...storage.keys()][index] ?? null,
            getItem: (key) => storage.get(key) ?? null,
            setItem: (key, value) => storage.set(key, String(value)),
            removeItem: (key) => storage.delete(key),
        },
        window: { ...listeners(), location: { protocol: 'https:', hostname: 'coolify.test', port: '' }, innerWidth: 1600, innerHeight: 900 },
        document: {
            ...listeners(),
            hidden: false,
            documentElement: { clientHeight: 900, dataset: {}, classList: { add() {}, remove() {}, contains: () => false }, style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => '' } },
            body: { classList: { add() {}, remove() {} }, style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => '' } },
            querySelectorAll: () => [],
        },
        WebSocket: FakeWebSocket,
        MutationObserver: class { observe() {} disconnect() {} },
        requestAnimationFrame: (callback) => setTimeout(callback, 0),
    });
    FakeWebSocket.instances = [];

    return storage;
}

/**
 * A controller with the host callbacks of the Alpine wrapper recorded: `events` holds the
 * `$wire.dispatch()` calls (`error`, `terminalConnected`, `terminalDisconnected`).
 */
function terminalController({ mode = 'attach', storage = [], installGlobals = true } = {}) {
    const stored = installGlobals ? installBrowserGlobals(storage) : null;
    const events = [];
    const host = { mode, focused: [] };
    const consoleInput = { focus: () => host.focused.push('console') };
    const terminalElement = { clientWidth: 1600, clientHeight: 800, dataset: { terminalStyle: 'application' }, querySelector: () => null, replaceChildren() {} };
    const controller = new TerminalController({
        state: createTerminalState(),
        elements: {
            root: () => null,
            wrapper: () => null,
            terminal: () => terminalElement,
            consoleInput: () => consoleInput,
        },
        createXterm: () => ({
            term: { options: {}, open() {}, onData() {}, attachCustomKeyEventHandler() {}, focus: () => host.focused.push('terminal'), scrollToBottom() {}, refresh() {}, reset() {}, write() {}, dispose() {} },
            fitAddon: { fit() {} },
        }),
        nextTick: (callback) => callback(),
        isConsoleMode: () => host.mode === 'attach',
        onError: (message) => events.push(['error', message]),
        onConnected: () => events.push(['terminalConnected']),
        onDisconnected: () => events.push(['terminalDisconnected']),
    });

    return { controller, events, host, storage: stored, terminalElement };
}

function activeConsole(options) {
    const context = terminalController(options);
    context.controller.setupTerminal();
    context.controller.state.terminalActive = true;
    const messages = [];
    context.controller.sendMessage = (message) => messages.push(message);

    return { ...context, messages };
}

test('console history does not persist sensitive commands or load previous users history', () => {
    const { controller, messages, storage } = activeConsole({ storage: [['coolify-console-history:server:container', '["secret"]']] });
    controller.loadConsoleHistory();
    assert.equal(controller.consoleHistory.length, 0);
    controller.state.consoleCommand = 'secret command';
    controller.submitConsoleCommand();
    assert.deepEqual(messages, [{ message: 'secret command\n' }]);
    assert.equal(controller.consoleHistory.length, 1);
    assert.equal(storage.size, 0);
    controller.loadConsoleHistory();
    assert.equal(controller.consoleHistory.length, 0);
});

test('console startup and theme focus stay on the command input', () => {
    const { controller, host } = activeConsole();
    controller.focusActiveInput();
    assert.deepEqual(host.focused, ['console']);
    host.mode = 'shell';
    controller.focusActiveInput();
    assert.deepEqual(host.focused, ['console', 'terminal']);
});

test('console input cannot forward control sequences or send into a shell session', () => {
    const { controller, host, messages } = activeConsole();
    for (const command of ['\x03', 'list\nstop', '\x10\x11']) {
        controller.state.consoleCommand = command;
        controller.submitConsoleCommand();
    }
    host.mode = 'shell';
    controller.state.consoleCommand = 'stop';
    controller.submitConsoleCommand();
    host.mode = 'attach';
    controller.state.terminalActive = false;
    controller.submitConsoleCommand();
    assert.deepEqual(messages, []);
});

test('the mobile key row sends nothing in console mode and applies the sticky modifier once in shell mode', () => {
    const { controller, host, messages } = activeConsole();
    controller.sendTerminalControl('ctrlC');
    assert.deepEqual(messages, []);

    host.mode = 'shell';
    controller.toggleTerminalModifier('ctrl');
    controller.sendTerminalKey('c');
    controller.sendTerminalKey('c');
    assert.deepEqual(messages, [{ message: '\x03' }, { message: 'c' }]);
    assert.equal(controller.state.terminalModifier, null);
});

function systemTerminalTheme({ theme, dark }) {
    globalThis.document = { documentElement: { dataset: { theme }, classList: { contains: (name) => name === 'dark' && dark } } };
    globalThis.localStorage = { getItem: (key) => (key === 'themeColor' ? '#c2410c' : null) };

    return createSystemTerminalTheme();
}

test('system terminal theme uses dark text on light custom themes and light text on dark custom themes', () => {
    const lightCustom = systemTerminalTheme({ theme: 'custom', dark: false });
    assert.equal(lightCustom.foreground, '#18181b');
    assert.equal(lightCustom.brightGreen, '#166534');
    assert.equal(lightCustom.cursor, systemTerminalTheme({ theme: 'custom', dark: true }).cursor);
    assert.equal(systemTerminalTheme({ theme: 'custom', dark: true }).foreground, '#eee9f2');
    assert.equal(systemTerminalTheme({ theme: 'light', dark: false }).cursor, '#52525b');
});

function socketMessageController() {
    const context = terminalController();
    const writes = [];
    context.controller.term = { _initialized: true, write: (data, callback) => { writes.push(data); callback?.(); }, reset() {}, focus() {} };
    context.controller.state.terminalActive = true;
    context.controller.flowControlCallback = () => {};

    return { ...context, writes };
}

test('binary frames are written to the terminal even when they look like a control message', () => {
    const { controller, writes, events } = socketMessageController();
    for (const output of ['Terminal session ended: fake', 'pty-exited', 'Unauthorized: fake', 'pong']) {
        controller.handleSocketMessage({ data: new TextEncoder().encode(output).buffer });
    }

    assert.deepEqual(writes.map((data) => new TextDecoder().decode(data)), ['Terminal session ended: fake', 'pty-exited', 'Unauthorized: fake', 'pong']);
    assert.ok(writes.every((data) => Object.prototype.toString.call(data) === '[object Uint8Array]'));
    assert.deepEqual(events, []);
    assert.equal(controller.state.terminalActive, true);
});

test('binary frames keep multi-byte characters split across frames as raw bytes', () => {
    const { controller, writes } = socketMessageController();
    const bytes = new TextEncoder().encode('äöü 日本 🚀');
    controller.handleSocketMessage({ data: bytes.slice(0, 2).buffer });
    controller.handleSocketMessage({ data: bytes.slice(2, 9).buffer });
    controller.handleSocketMessage({ data: bytes.slice(9).buffer });

    const joined = new Uint8Array(writes.flatMap((data) => [...data]));
    assert.equal(new TextDecoder().decode(joined), 'äöü 日本 🚀');
});

test('text frames from the terminal server stay control messages', () => {
    const { controller, writes, events } = socketMessageController();
    controller.handleSocketMessage({ data: 'Terminal session ended: no input or output for 30 minutes.' });
    assert.deepEqual(events, [['error', 'Terminal session ended: no input or output for 30 minutes.']]);

    controller.handleSocketMessage({ data: 'pty-exited' });
    assert.equal(controller.state.terminalActive, false);
    assert.deepEqual(events.at(-1), ['terminalDisconnected']);

    controller.handleSocketMessage({ data: 'unknown text frame' });
    assert.deepEqual(writes, []);
});

test('each new PTY gets the terminal size, also when the xterm size did not change', () => {
    const { controller } = socketMessageController();
    const resizes = [];
    controller.sendMessage = (message) => message.resize && resizes.push({ ...message.resize });
    Object.assign(controller.term, { cols: 80, rows: 30, element: { style: {} } });
    controller.fitAddon = { fit: () => Object.assign(controller.term, { cols: 200, rows: 50 }) };

    controller.handleSocketMessage({ data: 'pty-ready' });
    controller.resizeTerminal();
    assert.deepEqual(resizes, [{ cols: 200, rows: 50 }]);

    // The next PTY (a reconnect or another container) starts at 80x30 on the server.
    controller.handleSocketMessage({ data: 'pty-exited' });
    controller.handleSocketMessage({ data: 'pty-ready' });
    assert.deepEqual(resizes, [{ cols: 200, rows: 50 }, { cols: 200, rows: 50 }]);
    controller.clearAllTimers();
});

test('a token issued before the socket opened is sent once on open and never replayed after a reconnect', (t) => {
    t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
    const { controller, events } = terminalController({ mode: 'shell' });
    controller.setupTerminal();
    controller.initializeWebSocket();
    const [socket] = FakeWebSocket.instances;
    assert.equal(socket.url, 'wss://coolify.test/terminal/ws');

    controller.receiveToken('token-1');
    assert.deepEqual(socket.sent, []);
    assert.equal(controller.state.starting, true);

    socket.open();
    assert.deepEqual(socket.sent, [{ terminalToken: 'token-1' }]);

    controller.handleSocketMessage({ data: 'pty-ready' });
    assert.equal(controller.state.terminalActive, true);
    assert.deepEqual(events, [['terminalConnected']]);

    // A dropped connection reconnects, but the single-use token stays spent.
    socket.close(1006);
    t.mock.timers.tick(2000);
    const reconnected = FakeWebSocket.instances.at(-1);
    assert.notEqual(reconnected, socket);
    reconnected.open();
    assert.deepEqual(reconnected.sent, []);
    controller.clearAllTimers();
});

test('dropped connections reconnect with backoff until the attempt limit, then show the connection error', (t) => {
    t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
    const { controller, events } = terminalController({ mode: 'shell' });
    controller.initializeWebSocket();

    for (let attempt = 0; attempt < TERMINAL_RECONNECT.maxAttempts; attempt++) {
        FakeWebSocket.instances.at(-1).close(1006);
        assert.equal(controller.state.connectionState, 'reconnecting');
        const sockets = FakeWebSocket.instances.length;
        // Backoff: never before 2^attempt seconds.
        t.mock.timers.tick(Math.min(1000 * 2 ** attempt, TERMINAL_RECONNECT.maxDelayMs) - 1);
        if (1000 * 2 ** attempt < TERMINAL_RECONNECT.maxDelayMs) {
            assert.equal(FakeWebSocket.instances.length, sockets);
        }
        t.mock.timers.tick(1001);
        assert.equal(FakeWebSocket.instances.length, sockets + 1);
    }
    assert.deepEqual(events, []);

    FakeWebSocket.instances.at(-1).close(1006);
    t.mock.timers.tick(TERMINAL_RECONNECT.maxDelayMs * 2);
    assert.equal(FakeWebSocket.instances.length, TERMINAL_RECONNECT.maxAttempts + 1);
    assert.equal(controller.state.connectionError, TERMINAL_CONNECTION_ERRORS.connectionFailed);
    assert.equal(controller.state.message, '(connection failed - max retries exceeded)');
    assert.deepEqual(events.filter(([name]) => name === 'error'), [['error', TERMINAL_CONNECTION_ERRORS.connectionFailed]]);
});

test('a rejected terminal authentication ends the session and never reconnects', (t) => {
    t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
    const { controller, events } = terminalController({ mode: 'shell' });
    controller.setupTerminal();
    controller.initializeWebSocket();
    FakeWebSocket.instances[0].open();
    controller.handleSocketMessage({ data: 'pty-ready' });

    FakeWebSocket.instances[0].close(4401, 'Unauthenticated');
    t.mock.timers.tick(TERMINAL_RECONNECT.maxDelayMs * 2);

    assert.equal(FakeWebSocket.instances.length, 1);
    assert.equal(controller.state.terminalActive, false);
    assert.equal(controller.state.connectionError, TERMINAL_CONNECTION_ERRORS.authRejected);
    assert.deepEqual(events, [['terminalConnected'], ['terminalDisconnected'], ['error', TERMINAL_CONNECTION_ERRORS.authRejected]]);

    // A token that was requested before the rejection arrived does not reconnect either.
    controller.receiveToken('late-token');
    assert.equal(FakeWebSocket.instances.length, 1);
});

function eventTarget(extra = {}) {
    const listeners = new Map();
    return {
        addEventListener(name, handler) {
            listeners.set(name, [...(listeners.get(name) ?? []), handler]);
        },
        removeEventListener(name, handler) {
            listeners.set(name, (listeners.get(name) ?? []).filter((listener) => listener !== handler));
        },
        count: () => [...listeners.values()].reduce((total, handlers) => total + handlers.length, 0),
        ...extra,
    };
}

/**
 * Runs the real mount() and destroy() in the order Alpine calls them during wire:navigate. The page counts the
 * listeners on `window` and `document`.
 */
function terminalPage() {
    installBrowserGlobals();
    globalThis.window = eventTarget({ ...globalThis.window, onresize: null });
    globalThis.document = eventTarget({ ...globalThis.document });
    const mount = (t, { waitForConnection = true } = {}) => {
        const { controller } = terminalController({ mode: 'shell', installGlobals: false });
        controller.mount();
        if (waitForConnection) {
            t.mock.timers.tick(100);
        }
        return controller;
    };

    return { mount };
}

test('leaving the terminal page with wire:navigate closes the socket and removes its timers and listeners', (t) => {
    t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
    const page = terminalPage();
    const controller = page.mount(t);
    const [socket] = FakeWebSocket.instances;
    assert.ok(socket, 'the terminal opens a socket after it mounts');
    socket.open();
    assert.ok(controller.keepAliveInterval, 'the open socket runs its keepalive');

    controller.destroy();

    assert.deepEqual(socket.closes, [1000]);
    assert.equal(controller.keepAliveInterval, null);
    assert.equal(window.count(), 0);
    assert.equal(document.count(), 0);
    assert.equal(window.onresize, null);

    // A late timer, token, or reconnect must not open a new socket for the removed page.
    t.mock.timers.tick(60_000);
    controller.initializeWebSocket();
    controller.destroy();
    controller.cleanup();
    assert.equal(FakeWebSocket.instances.length, 1);
    assert.deepEqual(socket.closes, [1000]);
});

test('leaving the terminal page before the socket opens cancels the connection', (t) => {
    t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
    const controller = terminalPage().mount(t, { waitForConnection: false });
    controller.destroy();
    t.mock.timers.tick(60_000);
    assert.equal(FakeWebSocket.instances.length, 0);
});

test('returning to the terminal page with wire:navigate opens a new working socket', (t) => {
    t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
    const page = terminalPage();
    page.mount(t).destroy();
    page.mount(t);

    const sockets = FakeWebSocket.instances;
    assert.equal(sockets.length, 2);
    assert.deepEqual(sockets[0].closes, [1000]);
    assert.equal(sockets[1].closes, undefined);
    assert.equal(typeof sockets[1].onmessage, 'function');
});

test('returning to the terminal page with the Back button shows only the new terminal', () => {
    const { controller, terminalElement } = terminalController({ mode: 'shell' });
    // The Livewire history snapshot of the page still holds the xterm of the old session.
    terminalElement.children = ['stale xterm'];
    terminalElement.replaceChildren = function () { this.children = []; };
    controller.options.createXterm = () => ({
        term: { options: {}, open: (element) => element.children.push('new xterm'), write() {}, focus() {}, refresh() {} },
        fitAddon: { fit() {} },
    });

    controller.setupTerminal();
    controller.handleSocketMessage({ data: 'pty-ready' });
    controller.clearAllTimers();

    assert.deepEqual(terminalElement.children, ['new xterm']);
});
