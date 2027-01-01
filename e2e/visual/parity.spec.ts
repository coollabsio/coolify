import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test, type Browser, type BrowserContextOptions, type Request } from '@playwright/test';
import { selectedRoutes, type ParityRoute } from './routes.js';
import { actorDir, FIXED_NOW, fixtureSessionFile, pinBrowserState, visualActor, visualAuthFile, type Theme } from './session.js';

/**
 * Proves that the Svelte version of each page in routes.ts looks like its Livewire version: the full-page
 * screenshots must match pixel for pixel, and the accessibility trees of <main> must be equal.
 *
 * The Livewire shot becomes the snapshot baseline of the test (under output/.baseline/, written on every
 * run), and toMatchSnapshot compares the Svelte shot with it. On a difference, both shots, the diff image,
 * and both accessibility trees go to output/<route>-<mode>/.
 */

const outputRoot = path.join(path.dirname(fileURLToPath(import.meta.url)), 'output', actorDir);

type Stack = 'livewire' | 'svelte';
type Viewport = { name: 'desktop' | 'mobile'; options: BrowserContextOptions };

const themes: Theme[] = ['light', 'dark'];
const viewports: Viewport[] = [
    { name: 'desktop', options: { viewport: { width: 1440, height: 900 } } },
    { name: 'mobile', options: { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true } },
];

function withStack(routePath: string, stack: Stack): string {
    return `${routePath}${routePath.includes('?') ? '&' : '?'}ui=${stack}`;
}

/** The saved session of the route: none for a guest, a fixture user (auth.setup.ts), or the actor. */
function storageStateOf(route: ParityRoute): string | undefined {
    if (route.session === 'guest') {
        return undefined;
    }
    if (!route.session) {
        return visualAuthFile;
    }
    const file = fixtureSessionFile(route.session);
    if (!fs.existsSync(file)) {
        throw new Error(`No ${route.session} session (${file}): the login of the fixture user failed. Run ./scripts/dev exec php artisan db:seed --class=VisualFixtureSeeder.`);
    }
    return file;
}

async function capture(browser: Browser, route: ParityRoute, stack: Stack, theme: Theme, viewport: Viewport) {
    const context = await browser.newContext({
        ...viewport.options,
        storageState: storageStateOf(route),
        colorScheme: theme,
        deviceScaleFactor: 1,
        locale: 'en-US',
        timezoneId: 'UTC',
        reducedMotion: 'reduce',
    });
    try {
        await context.clock.setFixedTime(FIXED_NOW);
        await context.addInitScript(pinBrowserState, { theme, now: FIXED_NOW });
        const page = await context.newPage();

        // A container that starts or stops on this host changes its network interfaces. Chrome then aborts the open
        // requests, so the page has no script or no style sheet. Load it again.
        let networkChanged = false;
        page.on('requestfailed', (request) => {
            networkChanged ||= request.failure()?.errorText === 'net::ERR_NETWORK_CHANGED';
        });
        // `waitForLoadState('networkidle')` returns at once when the page was idle before, so it does not see the
        // request of a click. Count the open requests instead.
        const openRequests = new Set<Request>();
        page.on('request', (request) => openRequests.add(request));
        page.on('requestfinished', (request) => openRequests.delete(request));
        page.on('requestfailed', (request) => openRequests.delete(request));
        const requestsSettle = async (): Promise<void> => {
            await page.waitForTimeout(100);
            const deadline = Date.now() + 20_000;
            while (openRequests.size > 0 && Date.now() < deadline) {
                await page.waitForTimeout(50);
            }
            // The UI renders the answer after the request ends.
            await page.waitForTimeout(100);
        };
        const open = () => page.goto(withStack(route.path, stack), { waitUntil: 'networkidle' });
        let response = await open();
        for (let attempt = 0; networkChanged && attempt < 3; attempt++) {
            networkChanged = false;
            response = await open();
        }
        const status = response?.status();
        const finalPath = new URL(page.url()).pathname;
        const redirected = finalPath !== new URL(route.path, page.url()).pathname;
        // The root user may open every page. Another actor may get a 403 or a redirect, which the spec
        // compares between the two stacks instead.
        if (visualActor === 'root') {
            expect(status, `${stack} ${route.path}`).toBe(200);
            expect(redirected, `${stack} ${route.path} redirected to ${finalPath}`).toBe(false);
        }
        if (status === 200 && !redirected) {
            // Inertia renders its page object in a data-page attribute; a Livewire page has none.
            expect(await page.locator('[data-page]').count() > 0, `${route.path}?ui=${stack} is served by ${stack}`).toBe(stack === 'svelte');
        }
        // A terminal connects through its WebSocket, which `networkidle` does not count.
        await page.waitForFunction(() => !/connecting…/.test(document.querySelector('main')?.innerText ?? ''), null, { timeout: 20_000 }).catch(() => {});

        // A palette step shows its spinner 150 ms after the request starts, and removes it with the answer.
        const paletteSettles = async (): Promise<void> => {
            await page.waitForTimeout(400);
            await expect(page.locator('.command-palette .animate-spin, .command-palette .command-palette-section.pointer-events-none').filter({ visible: true })).toHaveCount(0);
            // The blur of the step fades out. Before its end, the corners of the panel differ by some levels.
            await page.waitForTimeout(1500);
        };
        if (route.palette !== undefined) {
            await page.keyboard.press('Control+k');
            const search = page.locator('.command-palette-input');
            await search.waitFor({ state: 'visible' });
            await paletteSettles();
            await search.fill(route.palette);
            await paletteSettles();
        }
        // Another actor than root can get a notice instead of the part. The spec then compares the notice.
        const visible = async (selector: string): Promise<void> => {
            const part = page.locator(selector).filter({ visible: true }).first();
            await (visualActor === 'root' ? part.waitFor() : part.waitFor({ timeout: 2500 }).catch(() => {}));
        };
        // An error page (403 of a non-root actor) has no part to wait for and nothing to click.
        let opened = (status ?? 200) < 400;
        // Another actor than root does not have every control. The spec then compares the page at the first control
        // that is missing or disabled, and its selector, which must be the same on both stacks.
        let refusedControl = '';
        if (opened && route.waitFor) {
            await visible(route.waitFor);
        }
        for (const selector of opened ? (route.clicks ?? []) : []) {
            const control = page.locator(selector).filter({ visible: true }).first();
            if (visualActor === 'root') {
                await control.click();
            } else if (!(await control.click({ timeout: 1500 }).then(() => true, () => false))) {
                refusedControl = selector;
                opened = false;
                break;
            }
            await requestsSettle();
            if (route.palette !== undefined) {
                await paletteSettles();
            }
        }
        if (opened && route.fill) {
            await page.locator(route.fill[0]).filter({ visible: true }).first().fill(route.fill[1]);
            // The debounce of a search field is 300 ms.
            await page.waitForTimeout(600);
            await requestsSettle();
        }
        for (const selector of opened ? (route.settled ?? []) : []) {
            await visible(selector);
        }
        if (route.clicks || route.fill) {
            // Dialogs move the focus and finish their transition after the click.
            await page.waitForTimeout(500);
            // A dropdown measures its panel during the scale-in transition, so its x depends on the frame (up to 3 px
            // on both stacks). A resize places it again from the final size.
            await page.evaluate(() => window.dispatchEvent(new Event('resize')));
        }
        await page.evaluate(async () => {
            await document.fonts.ready;
            // Chrome paints <use href="sprite#id"> icons 1-15 levels different when the external sprite
            // arrives after their first paint, and that depends on cache timing (Livewire differs from
            // itself cold vs warm). A full relayout gives both stacks the same final paint.
            const html = document.documentElement;
            html.style.display = 'none';
            void html.offsetHeight;
            html.style.display = '';
            await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
        });

        const png = await page.screenshot({
            fullPage: true,
            animations: 'disabled',
            caret: 'hide',
            scale: 'css',
            mask: (route.mask ?? []).map((selector) => page.locator(selector)),
            maskColor: '#ff00ff',
            // Dev-only: the stack pill (components/ui-stack-hint.blade.php) differs by design, and the
            // Server-Timing badge (components/server-timing-hud.blade.php) shows the response time.
            // Log lines have content-visibility: auto, so lines below the viewport are sometimes not painted yet.
            // The capture resizes the viewport to 1x1 and back. The margin of the content then runs its 200 ms transition, and
            // an open dropdown places itself from the first frame of it, up to 224 px too far left on either stack.
            // Monaco draws its own blinking cursor, which `caret: 'hide'` does not reach.
            style: '[data-ui-stack-hint], [data-server-timing-hud] { display: none !important; } .log-line { content-visibility: visible !important; } .transition-\\[margin\\] { transition: none !important; } .monaco-editor .cursors-layer { display: none !important; }',
        });
        // Inertia <Link> writes absolute hrefs; Blade writes relative ones. Both go to the same page.
        const origin = new URL(page.url()).origin;
        // An error page (403 of a non-root actor) may have no <main>.
        const main = page.locator('main');
        let aria = ((await main.count()) > 0 ? await main.ariaSnapshot() : '').replaceAll(`/url: ${origin}/`, '/url: /');
        if (refusedControl !== '') {
            aria += `\n# no usable control: ${refusedControl}`;
        }
        if ((status ?? 200) >= 400) {
            // "Go back" of the error pages (resources/views/errors/) is the previous URL of the session.
            aria = aria.replace(/(link "Go back":\n\s+- \/url: ).*/, '$1<previous>');
        }
        // The live server usage of the dashboard, which a non-root actor also reaches through a redirect.
        for (const pattern of ['CPU \\d+% Mem \\d+%', ...(route.ariaMask ?? [])]) {
            aria = aria.replace(new RegExp(pattern, 'g'), '<masked>');
        }
        return { png, aria, outcome: `${status} ${finalPath}` };
    } finally {
        await context.close();
    }
}

test.beforeAll(({}, testInfo) => {
    const mode = testInfo.config.updateSnapshots;
    if (mode === 'all' || mode === 'changed') {
        throw new Error('Do not pass --update-snapshots: the Livewire shot is the baseline, and an update would accept the Svelte shot.');
    }
});

for (const route of selectedRoutes(visualActor)) {
    test.describe(route.name, () => {
        for (const theme of themes) {
            for (const viewport of viewports) {
                const mode = `${theme}-${viewport.name}`;

                test(mode, async ({ browser }, testInfo) => {
                    const livewire = await capture(browser, route, 'livewire', theme, viewport);
                    const svelte = await capture(browser, route, 'svelte', theme, viewport);

                    expect.soft(svelte.outcome, 'status and final path').toBe(livewire.outcome);

                    const shotName = `${route.name}-${mode}.png`;
                    const baseline = testInfo.snapshotPath(shotName);
                    fs.mkdirSync(path.dirname(baseline), { recursive: true });
                    fs.writeFileSync(baseline, livewire.png);

                    expect.soft(svelte.png, 'Svelte screenshot equals the Livewire screenshot').toMatchSnapshot(shotName, {
                        maxDiffPixels: route.maxDiffPixels ?? 0,
                        threshold: route.threshold ?? 0,
                    });
                    expect.soft(svelte.aria, 'accessibility tree of <main>').toBe(livewire.aria);

                    const failureDir = path.join(outputRoot, `${route.name}-${mode}`);
                    fs.rmSync(failureDir, { recursive: true, force: true });
                    if (testInfo.errors.length === 0) {
                        return;
                    }
                    fs.mkdirSync(failureDir, { recursive: true });
                    fs.writeFileSync(path.join(failureDir, 'livewire.png'), livewire.png);
                    fs.writeFileSync(path.join(failureDir, 'svelte.png'), svelte.png);
                    fs.writeFileSync(path.join(failureDir, 'livewire.aria.yml'), `${livewire.aria}\n`);
                    fs.writeFileSync(path.join(failureDir, 'svelte.aria.yml'), `${svelte.aria}\n`);
                    const diff = fs.existsSync(testInfo.outputDir)
                        ? fs.readdirSync(testInfo.outputDir).find((file) => file.endsWith('-diff.png'))
                        : undefined;
                    if (diff) {
                        fs.copyFileSync(path.join(testInfo.outputDir, diff), path.join(failureDir, 'diff.png'));
                    }
                    testInfo.annotations.push({ type: 'parity-output', description: failureDir });
                });
            }
        }
    });
}
