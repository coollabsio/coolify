import type { Page } from '@playwright/test';

export type NewAccount = { name: string; email: string; password: string };

/** Fills and sends the registration form. */
export async function register(page: Page, account: NewAccount): Promise<void> {
    await page.goto('/register');
    await page.getByLabel('Name', { exact: true }).fill(account.name);
    await page.getByLabel('Email', { exact: true }).fill(account.email);
    await page.getByLabel('Password', { exact: true }).fill(account.password);
    await page.getByLabel('Password again', { exact: true }).fill(account.password);
    await page.getByRole('button', { name: 'Create account' }).click();
}
