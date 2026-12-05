import type { Locator, Page } from '@playwright/test';

/** The open modal with this title. */
export function modal(page: Page, title: string | RegExp): Locator {
    return page.getByRole('dialog', { name: title, exact: true });
}

/** Opens a listbox by its label and picks one option, by its full name or a pattern. */
export async function choose(scope: Page | Locator, label: string, option: string | RegExp): Promise<void> {
    await scope.getByRole('button', { name: label, exact: true }).click();
    const page = 'page' in scope ? scope.page() : scope;
    await page.getByRole('option', { name: option, exact: true }).click();
}
