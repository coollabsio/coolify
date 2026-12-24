import { expect, type Locator, type Page } from '@playwright/test';
import { confirmInModal } from './modal.js';

const twoFactorSection = (page: Page): Locator =>
    page.locator('section').filter({ has: page.getByRole('heading', { name: 'Two-factor authentication', exact: true }) });

/**
 * Clicks a button of a security setting, confirms its modal with the password, and waits for `done`.
 * After a recent password confirmation, the modal does not ask for the password again.
 */
async function clickWithPassword(page: Page, button: Locator, title: string, done: Locator, password: string): Promise<void> {
    await button.click();
    await confirmInModal(page, title, { password });
    await expect(done).toBeVisible();
}

export async function changeName(page: Page, name: string): Promise<void> {
    await page.goto('/profile');
    await page.getByLabel('Name', { exact: true }).filter({ visible: true }).fill(name);
    await page.getByRole('button', { name: 'Save changes' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Profile updated.' })).toBeVisible();
}

export async function profileName(page: Page): Promise<Locator> {
    await page.goto('/profile');
    return page.getByLabel('Name', { exact: true }).filter({ visible: true });
}

/**
 * Turns on two-factor authentication with the setup key, and confirms it with a code from `codeFor`.
 * Returns the setup key and the recovery codes that the page shows once.
 */
export async function enableTwoFactor(
    page: Page,
    password: string,
    codeFor: (secret: string) => string,
): Promise<{ secret: string; recoveryCodes: string[] }> {
    await page.goto('/profile');
    const showManualSetup = page.getByRole('button', { name: 'Show manual setup' });
    await clickWithPassword(page, page.getByRole('button', { name: 'Configure 2FA' }), 'Configure two-factor authentication?', showManualSetup, password);

    await showManualSetup.click();
    const secret = await page.getByLabel('Setup key', { exact: true }).inputValue();
    expect(secret).toMatch(/^[A-Z2-7]+=*$/);

    await page.getByLabel('One-time code', { exact: true }).fill(codeFor(secret));
    await page.getByRole('button', { name: 'Validate 2FA' }).click();

    const codes = page.getByRole('list', { name: 'Recovery codes' }).getByRole('listitem');
    await expect(codes.first()).toBeVisible();
    const recoveryCodes = (await codes.allInnerTexts()).map((code) => code.trim());
    return { secret, recoveryCodes };
}

/** The state that the Two-factor authentication section shows. */
export async function twoFactorEnabled(page: Page): Promise<Locator> {
    await page.goto('/profile');
    return twoFactorSection(page).getByText('Enabled', { exact: true });
}

export async function disableTwoFactor(page: Page, password: string): Promise<void> {
    await page.goto('/profile');
    const configure = twoFactorSection(page).getByRole('button', { name: 'Configure 2FA' });
    await clickWithPassword(page, page.getByRole('button', { name: 'Disable 2FA' }), 'Disable two-factor authentication?', configure, password);
}

/** Profile > Danger zone > Delete account. */
export async function deleteAccount(page: Page, email: string, password: string): Promise<void> {
    await page.goto('/profile');
    await page.getByRole('button', { name: 'Delete account' }).click();
    await confirmInModal(page, 'Confirm Account Deletion?', {
        text: { label: 'Email', value: email },
        password,
        passwordButton: 'Permanently Delete',
    });
}
