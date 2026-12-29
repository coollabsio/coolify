import { expect, type Page } from '@playwright/test';

/** Team > General. Changes the name and the description of the current team. */
export async function updateTeam(page: Page, team: { name: string; description: string }): Promise<void> {
    await page.goto('/team');
    await page.getByLabel('Name', { exact: true }).filter({ visible: true }).fill(team.name);
    await page.getByLabel('Description', { exact: true }).filter({ visible: true }).fill(team.description);
    await page.getByRole('button', { name: 'Save changes' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Team updated.' })).toBeVisible();
}
