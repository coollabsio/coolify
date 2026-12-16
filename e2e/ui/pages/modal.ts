import { expect, type Locator, type Page } from '@playwright/test';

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

export type Confirmation = {
    /** The label of the field that asks for a confirmation text, and the text to type. */
    text?: { label: string; value: string };
    /** The confirm button of the text step, when the modal names it. Else "Continue" or "Confirm". */
    button?: string;
    /** The password, when the modal asks for it. A recent password confirmation skips that step. */
    password?: string;
    /** The confirm button of the password step. */
    passwordButton?: string;
};

/**
 * Goes through an open confirmation modal for a destructive action. The instance setting "Destructive action
 * confirmation" can skip the text and password steps. The confirm button of the text step says "Continue"
 * when a password step follows.
 */
export async function confirmInModal(page: Page, title: string, confirmation: Confirmation = {}): Promise<void> {
    const dialog = modal(page, title);
    const confirm = dialog.getByRole('button', { name: confirmation.button ?? /^(Continue|Confirm)$/ }).filter({ visible: true });
    await expect(confirm).toBeVisible();
    const textField = confirmation.text ? dialog.getByLabel(confirmation.text.label, { exact: true }) : null;
    if (textField && (await textField.count()) > 0) {
        await textField.fill(confirmation.text!.value);
    }
    const asksForPassword = (await confirm.innerText()).trim() === 'Continue';
    await confirm.click();
    if (asksForPassword) {
        if (!confirmation.password) {
            throw new Error(`The modal "${title}" asks for a password.`);
        }
        await dialog.getByLabel('Your Password', { exact: true }).fill(confirmation.password);
        await dialog.getByRole('button', { name: confirmation.passwordButton ?? 'Confirm', exact: true }).filter({ visible: true }).click();
    }
    await expect(dialog).toBeHidden();
}
