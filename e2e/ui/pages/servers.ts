import { expect, type Locator, type Page } from '@playwright/test';
import { modal } from './modal.js';

export type NewServer = { name: string; host: string; port?: number; user?: string };

/** The listbox that selects the private key on the Add Docker server page. Its text is the selected key. */
export const privateKeyPicker = (page: Page) => page.getByRole('main').getByRole('button', { name: 'Private key', exact: true });

/** Servers > Add > Connect a server, the form for a server that already exists. */
export async function openNewServer(page: Page): Promise<void> {
    await page.goto('/servers/new/manual');
    await expect(page.getByRole('heading', { name: 'Add Docker server', level: 1 })).toBeVisible();
}

/** New key > Generate ED25519. Returns the name that Coolify gave the new key, which becomes the selected key. */
export async function generatePrivateKey(page: Page): Promise<string> {
    const before = (await privateKeyPicker(page).innerText()).trim();
    await page.getByRole('button', { name: 'New key' }).click();
    await page.getByRole('menuitem', { name: 'Generate ED25519' }).click();
    await expect(privateKeyPicker(page)).not.toHaveText(before);
    return (await privateKeyPicker(page).innerText()).trim();
}

/** Fills in the connection and submits the form. The page then opens the new server. Returns its UUID. */
export async function submitNewServer(page: Page, server: NewServer): Promise<string> {
    const main = page.getByRole('main');
    await main.getByLabel('IP address or domain', { exact: true }).fill(server.host);
    await main.getByLabel('Name', { exact: true }).fill(server.name);
    if (server.port !== undefined || server.user !== undefined) {
        await main.getByRole('button', { name: 'Advanced settings' }).click();
        if (server.user !== undefined) {
            await main.getByLabel('User', { exact: true }).fill(server.user);
        }
        if (server.port !== undefined) {
            await main.getByLabel('Port', { exact: true }).fill(String(server.port));
        }
    }
    await main.getByRole('button', { name: 'Continue' }).click();
    await expect(page).toHaveURL(/\/server\/[^/]+$/);
    return new URL(page.url()).pathname.split('/').pop()!;
}

/** Server page > Validate connection. Returns the dialog that shows the steps and their result. */
export async function validateServer(page: Page): Promise<Locator> {
    await page.getByRole('button', { name: 'Validate connection' }).click();
    return modal(page, 'Validate and configure');
}

/** The warning on the page of a server whose IP address Coolify replaced with a placeholder. */
export const restorePreviousIpButton = (page: Page) => page.getByRole('button', { name: 'Restore previous IP', exact: true });

/** Server page > Restore previous IP. Returns the dialog that shows the validation, which starts by itself. */
export async function restorePreviousIp(page: Page): Promise<Locator> {
    await restorePreviousIpButton(page).click();
    return modal(page, 'Validate and configure');
}

/** The button on the server page is named "Revalidate connection" once the server is validated and usable. */
export const revalidateButton = (page: Page) => page.getByRole('button', { name: 'Revalidate connection' });

/** A step in the "Validation checkpoints" list of the validate dialog. Its icon is named Done, Failed, In progress, or Waiting. */
export const checkpoint = (dialog: Locator, title: string) =>
    dialog.getByRole('list', { name: 'Validation checkpoints' }).getByRole('listitem').filter({ hasText: title });

/** The icon of a step once the step has ended, named Done or Failed. */
export const checkpointResult = (dialog: Locator, title: string) => checkpoint(dialog, title).getByRole('img', { name: /^(Done|Failed)$/ });

/** New key > Add manually. Returns the dialog with the private key form. */
export async function openAddPrivateKey(page: Page): Promise<Locator> {
    await page.getByRole('button', { name: 'New key' }).click();
    await page.getByRole('menuitem', { name: 'Add manually' }).click();
    const dialog = modal(page, 'Add Private Key Manually');
    await expect(dialog).toBeVisible();
    return dialog;
}

/**
 * Adds a private key in the "Add manually" dialog: pastes the key and saves at once. The pointer is on the save
 * button before the paste, so the click follows the paste in a few milliseconds, as a fast user does.
 */
export async function addPrivateKey(page: Page, name: string, privateKey: string): Promise<Locator> {
    const dialog = await openAddPrivateKey(page);
    await dialog.getByLabel('Name', { exact: true }).fill(name);
    await dialog.getByRole('button', { name: 'Continue', exact: true }).hover();
    await dialog.getByLabel('Private key', { exact: true }).fill(privateKey);
    await page.mouse.down();
    await page.mouse.up();
    return dialog;
}
