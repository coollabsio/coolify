import { expect, type Page } from '@playwright/test';
import { openDashboard } from './dashboard.js';
import { modal } from './modal.js';

// The switcher button is named by the current team; its title stays the same.
const switcher = (page: Page) => page.getByTitle('Switch team').filter({ visible: true });

/** Whether the user belongs to this team. GET /api/v1/teams lists only the team of the token. */
export async function hasTeam(page: Page, name: string): Promise<boolean> {
    await openDashboard(page);
    await switcher(page).click();
    await expect(page.getByRole('button', { name: 'New team' }).filter({ visible: true })).toBeVisible();
    const found = await page.getByRole('button', { name: new RegExp(`${name}$`) }).filter({ visible: true }).count();
    await switcher(page).click();
    return found > 0;
}

export async function createTeam(page: Page, name: string): Promise<void> {
    await openDashboard(page);
    await switcher(page).click();
    await page.getByRole('button', { name: 'New team' }).filter({ visible: true }).click();
    const form = modal(page, /^New team$/i);
    // TODO(T5): use getByLabel('Name') when the input labels get a `for`.
    await form.locator('input[name="name"]').fill(name);
    await form.getByRole('button', { name: 'Create team' }).click();
    await expect(page).toHaveURL(/\/team$/);
}

/** Makes this team the current team of the session. New tokens belong to the current team. */
export async function switchTeam(page: Page, name: string): Promise<void> {
    await openDashboard(page);
    if ((await switcher(page).innerText()).trim().endsWith(name)) {
        return;
    }
    await switcher(page).click();
    await page.getByRole('button', { name: new RegExp(`${name}$`) }).filter({ visible: true }).click();
    await expect(switcher(page)).toContainText(name);
}
