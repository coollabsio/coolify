import fs from 'node:fs';
import { test as setup, type Browser } from '@playwright/test';
import { env } from '../lib/env.js';
import { login } from '../ui/pages/login.js';
import { switchTeam } from '../ui/pages/team-switcher.js';
import { selectedRoutes } from './routes.js';
import { actorCredentials, fixtureSessionFile, visualActor, visualAuthFile } from './session.js';

/** True when the saved session still opens a page. The login limit (5 per minute) would stop parallel runs. */
async function sessionWorks(browser: Browser): Promise<boolean> {
    if (!fs.existsSync(visualAuthFile)) {
        return false;
    }
    const context = await browser.newContext({ storageState: visualAuthFile });
    try {
        const response = await context.request.get('/profile', { maxRedirects: 0 });
        return response.status() === 200;
    } finally {
        await context.close();
    }
}

/** Logs in once for the parity spec. Unlike the main setup project, it creates no tokens or teams. */
setup(`log in as the ${visualActor} user in the root team`, async ({ page, browser }) => {
    if (await sessionWorks(browser)) {
        return;
    }
    const { email, password } = actorCredentials(env.rootEmail, env.rootPassword);
    await login(page, email, password);
    await switchTeam(page, env.rootTeamName);
    await page.context().storageState({ path: visualAuthFile });
});

/**
 * The sessions of the fixture users (VisualFixtureSeeder::seedAuthUsers()) that the selected routes need: the login
 * of `twofactor` stops at the two-factor challenge, the login of `unverified` lands on /verify. A failed login only
 * leaves the file missing, so the other routes still run; the spec then fails the route that needs the session.
 */
const fixtureSessions = [...new Set(selectedRoutes(visualActor).map((route) => route.session))].filter(
    (session): session is 'twofactor' | 'unverified' => session === 'twofactor' || session === 'unverified',
);
for (const session of fixtureSessions) {
    setup(`log in as the ${session} fixture user`, async ({ browser }) => {
        const file = fixtureSessionFile(session);
        fs.rmSync(file, { force: true });
        const context = await browser.newContext();
        try {
            const page = await context.newPage();
            await login(page, `${session}@example.com`, 'password');
            await context.storageState({ path: file });
        } catch (error) {
            console.warn(`Login of ${session}@example.com failed; seed VisualFixtureSeeder. ${String(error)}`);
        } finally {
            await context.close();
        }
    });
}
