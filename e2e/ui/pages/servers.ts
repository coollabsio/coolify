import { expect, type Locator, type Page } from '@playwright/test';
import { choose, modal } from './modal.js';

export type NewServer = { name: string; host: string; port?: number; user?: string };

/** The listbox that selects the private key on the New server page. Its text is the selected key. */
export const privateKeyPicker = (page: Page) => page.getByRole('main').getByRole('button', { name: 'Private key', exact: true });

/** Servers > Add > Connect a server, the form for a server that already exists. */
export async function openNewServer(page: Page): Promise<void> {
    await page.goto('/servers/new/manual');
    await expect(page.getByRole('heading', { name: 'New server', level: 1 })).toBeVisible();
}

/** Selects a private key of the team by its name. */
export async function selectPrivateKey(page: Page, name: string): Promise<void> {
    await choose(page.getByRole('main'), 'Private key', name);
    await expect(privateKeyPicker(page)).toHaveText(name);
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

/** The button on the server page is named "Revalidate connection" once the server is validated and usable. */
export const revalidateButton = (page: Page) => page.getByRole('button', { name: 'Revalidate connection' });

/** A step in the "Validation checkpoints" list of the validate dialog. Its icon is named Done, Failed, In progress, or Waiting. */
export const checkpoint = (dialog: Locator, title: string) =>
    dialog.getByRole('list', { name: 'Validation checkpoints' }).getByRole('listitem').filter({ hasText: title });

/** The icon of a step once the step has ended, named Done or Failed. */
export const checkpointResult = (dialog: Locator, title: string) => checkpoint(dialog, title).getByRole('img', { name: /^(Done|Failed)$/ });
