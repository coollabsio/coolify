import { expect, type Locator, type Page } from '@playwright/test';

/** Opens the dashboard. A fresh install first shows the onboarding, which this skips. */
export async function openDashboard(page: Page): Promise<void> {
    await page.goto('/');
    if (new URL(page.url()).pathname === '/onboarding') {
        await page.getByRole('button', { name: 'Skip setup' }).click();
        await expect(page).not.toHaveURL(/\/onboarding/);
    }
}

/** The link to a server in the Servers section of the dashboard. */
export function dashboardServer(page: Page, serverName: string): Locator {
    return page.getByRole('main').getByRole('link', { name: new RegExp(`^${serverName}\\b`) });
}

export function dashboardHeading(page: Page, title: 'Projects' | 'Servers'): Locator {
    return page.getByRole('heading', { name: title, exact: true });
}
