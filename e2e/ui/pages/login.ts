import { expect, type Page } from '@playwright/test';

export async function login(page: Page, email: string, password: string): Promise<void> {
    await page.goto('/login');
    // TODO(T5): use getByLabel('Email') and getByLabel('Password') when the input labels get a `for`.
    await page.locator('input[name="email"]').fill(email);
    await page.locator('input[name="password"]').fill(password);
    await page.getByRole('button', { name: 'Login' }).click();
    await expect(page).not.toHaveURL(/\/login/);
}
