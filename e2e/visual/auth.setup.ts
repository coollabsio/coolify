import { test as setup } from '@playwright/test';
import { env } from '../lib/env.js';
import { login } from '../ui/pages/login.js';
import { switchTeam } from '../ui/pages/team-switcher.js';
import { actorCredentials, visualActor, visualAuthFile } from './session.js';

/** Logs in once for the parity spec. Unlike the main setup project, it creates no tokens or teams. */
setup(`log in as the ${visualActor} user in the root team`, async ({ page }) => {
    const { email, password } = actorCredentials(env.rootEmail, env.rootPassword);
    await login(page, email, password);
    await switchTeam(page, env.rootTeamName);
    await page.context().storageState({ path: visualAuthFile });
});
