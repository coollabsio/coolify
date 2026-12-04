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
