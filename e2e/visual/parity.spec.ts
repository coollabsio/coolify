import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test, type Browser, type BrowserContextOptions } from '@playwright/test';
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

        const response = await page.goto(withStack(route.path, stack), { waitUntil: 'networkidle' });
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
            // The dev-only stack pill (components/ui-stack-hint.blade.php) differs by design.
            style: '[data-ui-stack-hint] { display: none !important; }',
        });
        // Inertia <Link> writes absolute hrefs; Blade writes relative ones. Both go to the same page.
        const origin = new URL(page.url()).origin;
        // An error page (403 of a non-root actor) may have no <main>.
        const main = page.locator('main');
        let aria = ((await main.count()) > 0 ? await main.ariaSnapshot() : '').replaceAll(`/url: ${origin}/`, '/url: /');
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
