import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { chromium } from 'playwright';

test('pty-ready keeps the console input focused after the 500 ms retry', async () => {
    const browser = await chromium.launch({ headless: true });
    try {
        const page = await browser.newPage();
        await page.route('http://terminal.test/**', (route) => {
            const path = new URL(route.request().url()).pathname;
            if (path.endsWith('.js')) {
                // terminal-core.js and its imports, as ES modules.
                return route.fulfill({ contentType: 'text/javascript', body: readFileSync(new URL(`.${path}`, import.meta.url), 'utf8') });
            }

            return route.fulfill({ contentType: 'text/html', body: '<div class="xterm-viewport" tabindex="0">Container output</div><input id="consoleInput" placeholder="Console command">' });
        });
        await page.goto('http://terminal.test/');
        await page.evaluate(async () => {
            const { createTerminalState, TerminalController } = await import('/terminal-core.js');
            window.terminalHost = { mode: 'attach' };
            const controller = new TerminalController({
                state: createTerminalState(),
                elements: {
                    root: () => null,
                    wrapper: () => null,
                    terminal: () => null,
                    consoleInput: () => document.querySelector('#consoleInput'),
                },
                createXterm: () => null,
                nextTick: (callback) => queueMicrotask(callback),
                isConsoleMode: () => window.terminalHost.mode === 'attach',
            });
            controller.term = { _initialized: true, write() {}, focus: () => document.querySelector('.xterm-viewport').focus() };
            controller.startTerminalSessionCountdown = () => {};
            controller.resizeTerminal = () => {};
            controller.handleSocketMessage({ data: 'pty-ready' });
            window.terminalController = controller;
        });
        await page.waitForTimeout(650);
        assert.equal(await page.locator('#consoleInput').evaluate((input) => document.activeElement === input), true);
        await page.evaluate(() => {
            window.terminalHost.mode = 'shell';
            window.terminalController.handleSocketMessage({ data: 'pty-ready' });
        });
        await page.waitForTimeout(650);
        assert.equal(await page.locator('.xterm-viewport').evaluate((terminal) => document.activeElement === terminal), true);
    } finally {
        await browser.close();
    }
});
