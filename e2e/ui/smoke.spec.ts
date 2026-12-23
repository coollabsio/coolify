import { expect, test } from '../fixtures.js';
import { enterCommandDuringLoad, storageName } from './pages/command-palette.js';
import { dashboardHeading, dashboardServer, openDashboard } from './pages/dashboard.js';
import { login } from './pages/login.js';
import { env } from '../lib/env.js';

test.describe('dashboard', () => {
    test.use({ storageState: { cookies: [], origins: [] } });

    test('shows the localhost server after login', async ({ page }) => {
        await login(page, env.rootEmail(), env.rootPassword());
        await openDashboard(page);

        await expect(dashboardHeading(page, 'Servers')).toBeVisible();
        await expect(dashboardServer(page, 'localhost')).toBeVisible();
    });
});

test('the saved owner session opens the dashboard without a login', async ({ page }) => {
    await openDashboard(page);

    await expect(page).not.toHaveURL(/\/login/);
    await expect(dashboardServer(page, 'localhost')).toBeVisible();
});

test('the first palette command opens its form even when search is still loading', async ({ page }) => {
    await enterCommandDuringLoad(page, 'new storage');
    await expect(storageName(page)).toBeEditable();
});
