import type { Page } from '@playwright/test';

/** Environment > New resource, then the card of one resource type, for example "Docker Image". */
export async function chooseResourceType(page: Page, projectUuid: string, environmentUuid: string, type: string): Promise<void> {
    await page.goto(`/project/${projectUuid}/environment/${environmentUuid}/new`);
    await page.getByRole('button', { name: `Configure ${type}`, exact: true }).click();
}

const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

/**
 * A server in the "Select a server" step. The page shows this step only when more than one server is
 * usable; with one usable server, it selects that server and goes to the next step.
 */
export const serverChoice = (page: Page, serverName: string) =>
    page.getByRole('main').getByRole('button', { name: new RegExp(`^${escapeRegExp(serverName)}\\b`) });
