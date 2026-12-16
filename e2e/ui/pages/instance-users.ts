import { expect, type Page } from '@playwright/test';
import { confirmInModal } from './modal.js';

/** Team > Admin view of the root team: every user of the instance. Deletes the users whose name matches. */
export async function deleteInstanceUsers(page: Page, search: string, matches: RegExp, rootPassword: string): Promise<string[]> {
    await page.goto('/team/admin');
    await page.getByLabel('Search users', { exact: true }).fill(search);
    const deleteButtons = page.getByRole('button', { name: /^Delete / });
    const deleted: string[] = [];
    for (;;) {
        await expect(page.getByRole('button', { name: /^Delete / }).first().or(page.getByText('No users found'))).toBeVisible();
        const names = (await deleteButtons.evaluateAll((buttons) => buttons.map((button) => button.getAttribute('aria-label') ?? '')))
            .map((label) => label.replace(/^Delete /, ''))
            .filter((name) => matches.test(name));
        if (names.length === 0) {
            return deleted;
        }
        await page.getByRole('button', { name: `Delete ${names[0]}`, exact: true }).click();
        await confirmInModal(page, 'Confirm User Deletion?', { text: { label: 'User name', value: names[0] }, password: rootPassword });
        await expect(page.getByRole('button', { name: `Delete ${names[0]}`, exact: true })).toBeHidden();
        deleted.push(names[0]);
    }
}
