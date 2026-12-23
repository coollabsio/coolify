import test from 'node:test';
import assert from 'node:assert/strict';
import {
    consolePaste,
    isSendableConsoleLine,
    recallConsoleHistory,
    terminalControlMessageKind,
    terminalControlSequence,
    terminalFlowControl,
    terminalKeyInput,
    terminalLoadingLabel,
    terminalReconnectDelay,
    terminalWebSocketUrl,
} from './terminal-core.js';
import { terminalSessionRemainingLabel, terminalSessionTimerClass } from './terminal-session-timer.js';

test('the terminal WebSocket URL uses the page host and the configured terminal address', () => {
    const cases = [
        [{ protocol: 'https:', hostname: 'coolify.example.com', port: '' }, {}, 'wss://coolify.example.com/terminal/ws'],
        [{ protocol: 'http:', hostname: 'localhost', port: '8000' }, {}, 'ws://localhost:6002/terminal/ws'],
        [{ protocol: 'http:', hostname: 'localhost', port: '8000' }, { port: '20232' }, 'ws://localhost:20232/terminal/ws'],
        [{ protocol: 'https:', hostname: 'a.example', port: '443' }, { protocol: 'ws', host: 'b.example', port: 6002 }, 'ws://b.example:6002/terminal/ws'],
        [{ protocol: 'https:', hostname: 'a.example', port: '' }, { protocol: '', host: '', port: '' }, 'wss://a.example/terminal/ws'],
    ];
    for (const [location, config, url] of cases) {
        assert.equal(terminalWebSocketUrl(location, config), url);
    }
});

test('reconnects back off exponentially with up to one second of jitter, capped at 30 seconds', () => {
    assert.equal(terminalReconnectDelay(0, 0), 1000);
    assert.equal(terminalReconnectDelay(0, 0.999), 1999);
    assert.equal(terminalReconnectDelay(3, 0.5), 8500);
    assert.equal(terminalReconnectDelay(4, 1), 17000);
    assert.equal(terminalReconnectDelay(5, 0), 30000);
    assert.equal(terminalReconnectDelay(9, 1), 30000);
});

test('text frames of the terminal server are classified as control messages', () => {
    const cases = [
        ['pong', 'pong'],
        ['pty-ready', 'pty-ready'],
        ['unprocessable', 'unprocessable'],
        ['pty-exited', 'pty-exited'],
        ['Terminal session ended: idle', 'session-ended'],
        ['Unauthorized: host', 'startup-rejected'],
        ['Invalid SSH command: x', 'startup-rejected'],
        ['pty-ready ', 'unknown'],
        ['hello', 'unknown'],
    ];
    for (const [data, kind] of cases) {
        assert.equal(terminalControlMessageKind(data), kind, data);
    }
});

test('output pauses above five unfinished writes and resumes at two', () => {
    assert.equal(terminalFlowControl(6, false), 'pause');
    assert.equal(terminalFlowControl(5, false), null);
    assert.equal(terminalFlowControl(6, true), null);
    assert.equal(terminalFlowControl(3, true), null);
    assert.equal(terminalFlowControl(2, true), 'resume');
    assert.equal(terminalFlowControl(0, false), null);
});

test('mobile keys send their terminal bytes with the sticky modifier', () => {
    assert.equal(terminalControlSequence('ctrlC'), '\x03');
    assert.equal(terminalControlSequence('escape'), '\x1b');
    assert.equal(terminalControlSequence('arrowUp'), '\x1b[A');
    assert.equal(terminalControlSequence('toString'), undefined);
    assert.equal(terminalKeyInput('c', 'ctrl'), '\x03');
    assert.equal(terminalKeyInput('/', 'ctrl'), '\x0f');
    assert.equal(terminalKeyInput('b', 'alt'), '\x1bb');
    assert.equal(terminalKeyInput('~', null), '~');
});

test('console lines must be printable and not empty', () => {
    assert.equal(isSendableConsoleLine('say hello'), true);
    assert.equal(isSendableConsoleLine('   '), false);
    assert.equal(isSendableConsoleLine('stop\r'), false);
    assert.equal(isSendableConsoleLine('\x7f'), false);
});

test('a multi-line paste into the console waits for Enter', () => {
    assert.equal(consolePaste('one line', 'say '), null);
    assert.deepEqual(consolePaste('hello\n', 'say '), { command: 'say hello', pendingLines: [] });
    assert.deepEqual(consolePaste('a\r\n\nb\rc', ''), { command: '', pendingLines: ['a', 'b', 'c'] });
    assert.deepEqual(consolePaste('a\nb', 'say '), { command: '', pendingLines: ['say a', 'b'] });
    assert.deepEqual(consolePaste('\n\n', 'say '), { command: 'say ', pendingLines: [] });
});

test('arrow keys walk the console history and end on an empty command', () => {
    const history = ['first', 'second'];
    assert.equal(recallConsoleHistory([], -1, -1), null);
    assert.deepEqual(recallConsoleHistory(history, -1, -1), { index: 1, command: 'second' });
    assert.deepEqual(recallConsoleHistory(history, 1, -1), { index: 0, command: 'first' });
    assert.deepEqual(recallConsoleHistory(history, 0, -1), { index: 0, command: 'first' });
    assert.deepEqual(recallConsoleHistory(history, 1, 1), { index: 2, command: '' });
    assert.deepEqual(recallConsoleHistory(history, 2, 1), { index: 2, command: '' });
});

test('the loading label shows the reconnect attempt, connecting, or the container prompt', () => {
    assert.equal(terminalLoadingLabel({ connectionState: 'reconnecting', reconnectAttempts: 3, starting: true }), 'reconnecting… (attempt 3)');
    assert.equal(terminalLoadingLabel({ connectionState: 'connected', reconnectAttempts: 0, starting: true }), 'connecting…');
    assert.equal(terminalLoadingLabel({ connectionState: 'connecting', reconnectAttempts: 0, starting: false }), 'connecting…');
    assert.equal(terminalLoadingLabel({ connectionState: 'connected', reconnectAttempts: 0, starting: false }), 'choose a container to start a session');
});

test('the session timer turns yellow at 30 minutes and red at 5 minutes', () => {
    assert.equal(terminalSessionRemainingLabel(null), '');
    assert.equal(terminalSessionRemainingLabel(3600), 'Session expires in 1h 00m 00s');
    assert.equal(terminalSessionTimerClass(null), 'text-neutral-300 bg-black/70 border-white/10');
    assert.equal(terminalSessionTimerClass(30 * 60 + 1), 'text-neutral-300 bg-black/70 border-white/10');
    assert.equal(terminalSessionTimerClass(30 * 60), 'text-yellow-200 bg-yellow-950/80 border-yellow-500/40');
    assert.equal(terminalSessionTimerClass(5 * 60), 'text-red-200 bg-red-950/80 border-red-500/40');
});
