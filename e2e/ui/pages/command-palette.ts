import type { Page } from '@playwright/test';

export async function enterCommandDuringLoad(page: Page, command: string): Promise<void> {
    await page.goto('/projects?ui=svelte');
    await page.getByRole('main').waitFor();
    // Hold the first index request until the user finishes typing.
    await page.route('**/shell/search', async (route) => {
        await page.getByRole('dialog', { name: 'Search', exact: true }).getByRole('textbox').fill(command);
        await route.continue();
    }, { times: 1 });
    await page.keyboard.press('Control+k');
}

export function storageName(page: Page) {
    return page.getByRole('dialog', { name: 'New S3 storage' }).getByRole('textbox', { name: 'Name', exact: true });
}
