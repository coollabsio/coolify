import { expect, type Page } from '@playwright/test';
import { choose } from './modal.js';

/** Settings > Advanced > API access. The API is off on a fresh install. */
export async function enableApiAccess(page: Page): Promise<void> {
    await page.goto('/settings/advanced');
    const apiAccess = page.getByRole('button', { name: 'API access', exact: true });
    await expect(apiAccess).toBeVisible();
    if ((await apiAccess.innerText()).trim() !== 'Enabled') {
        await choose(page, 'API access', 'Enabled');
        await expect(apiAccess).toHaveText('Enabled');
    }
}

export type Registration = 'Anyone can register' | 'Registration disabled';

/** Settings > Advanced > Registration. Returns the earlier value. */
export async function setRegistration(page: Page, value: Registration): Promise<Registration> {
    await page.goto('/settings/advanced');
    const registration = page.getByRole('button', { name: 'Registration', exact: true });
    await expect(registration).toBeVisible();
    const earlier = (await registration.innerText()).trim() as Registration;
    if (earlier !== value) {
        await choose(page, 'Registration', value);
        // The listbox shows the new value before the server saves it.
        await expect(page.getByRole('status').filter({ hasText: 'Settings updated!' })).toBeVisible();
        await expect(registration).toHaveText(value);
    }
    return earlier;
}
