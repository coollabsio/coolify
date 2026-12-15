import { expect, type Locator, type Page } from '@playwright/test';

/** Fills and sends the login form, and does not check where it leads. */
export async function submitLogin(page: Page, email: string, password: string): Promise<void> {
    if (new URL(page.url()).pathname !== '/login') {
        await page.goto('/login');
    }
    // Exact: the "Toggle password visibility" button also matches "Password".
    await page.getByLabel('Email', { exact: true }).fill(email);
    await page.getByLabel('Password', { exact: true }).fill(password);
    await page.getByRole('button', { name: 'Login' }).click();
}

export async function login(page: Page, email: string, password: string): Promise<void> {
    await submitLogin(page, email, password);
    await expect(page).not.toHaveURL(/\/login/);
}

/** The error that the login and two-factor screens show after a rejected attempt. */
export const authError = (page: Page): Locator => page.getByRole('alert');

/** The second login step of a user with two-factor authentication. */
export async function submitTwoFactorCode(page: Page, code: string): Promise<void> {
    await expect(page).toHaveURL(/\/two-factor-challenge/);
    // The field sends the form by itself after the sixth digit.
    await page.getByLabel('Two-factor authentication code', { exact: true }).fill(code);
}

export async function submitRecoveryCode(page: Page, code: string): Promise<void> {
    await expect(page).toHaveURL(/\/two-factor-challenge/);
    await page.getByRole('button', { name: 'Use a recovery code' }).click();
    await page.getByLabel('Recovery code', { exact: true }).fill(code);
    await page.getByRole('button', { name: 'Verify and continue' }).click();
}

/** Logs out through the account menu. */
export async function logout(page: Page): Promise<void> {
    await page.getByRole('button', { name: /^Account menu for / }).filter({ visible: true }).click();
    await page.getByRole('button', { name: 'Log out' }).click();
    await expect(page).toHaveURL(/\/login/);
}
