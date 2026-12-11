import { expect, type Page } from '@playwright/test';
import { choose, confirmInModal, modal } from './modal.js';

export type TokenPermission = 'root' | 'read' | 'read:sensitive' | 'write' | 'delete' | 'deploy' | 'terminal';

export type NewToken = {
    description: string;
    permissions: TokenPermission[];
    expiresIn?: string;
    /** The label of one project, environment, resource, or server. Without it, the token can use the whole team. */
    scope?: string;
};

const LABELS: Record<TokenPermission, string> = {
    root: 'Root',
    write: 'Write',
    delete: 'Delete',
    deploy: 'Deploy',
    terminal: 'Terminal',
    read: 'Read',
    'read:sensitive': 'Read sensitive data',
};

/**
 * A permission checkbox by its label. Older versions also put the name of the helper button in the name
 * ("Root More information").
 */
const checkbox = (page: Page, permission: TokenPermission) =>
    page.getByRole('checkbox', { name: new RegExp(`^${LABELS[permission]}( More information)?$`) });

/**
 * The summary on the permission button after the server applied a change: the server sorts the list.
 * Wait for it after each click. The page sends list changes by position, so a click before the page has the
 * sorted list changes the wrong permission.
 */
const summary = (permissions: Set<TokenPermission>) =>
    `Selected permissions: ${[...permissions]
        .sort()
        .map((permission) => permission.split(':').map((word) => word[0].toUpperCase() + word.slice(1)).join(' '))
        .join(', ')}`;

/** The permissions that the New token form offers. Older versions have no Terminal permission. */
export async function offeredPermissions(page: Page): Promise<TokenPermission[]> {
    await page.goto('/security/api-tokens');
    await page.getByRole('button', { name: 'New token' }).click();
    const trigger = modal(page, 'New API token').getByRole('button', { name: /^Selected permissions:/ });
    await trigger.click();
    await expect(checkbox(page, 'read')).toBeVisible();
    const offered: TokenPermission[] = [];
    for (const permission of Object.keys(LABELS) as TokenPermission[]) {
        if (await checkbox(page, permission).count()) {
            offered.push(permission);
        }
    }
    return offered;
}

/** Security > API tokens. Creates a token for the current team and returns its one-time value. */
export async function createApiToken(page: Page, token: NewToken): Promise<string> {
    await page.goto('/security/api-tokens');
    await page.getByRole('button', { name: 'New token' }).click();
    const form = modal(page, 'New API token');

    await form.getByPlaceholder('CI deployment token').fill(token.description);
    await choose(form, 'Expires in', token.expiresIn ?? '7 days');

    const trigger = form.getByRole('button', { name: /^Selected permissions:/ });
    await trigger.click();
    // A new form starts with Read. Root and Terminal replace all others, and Read sensitive data adds Read.
    let selected = new Set<TokenPermission>(['read']);
    for (const permission of token.permissions) {
        if (selected.has(permission)) {
            continue;
        }
        await checkbox(page, permission).check();
        selected = permission === 'root' || permission === 'terminal' ? new Set([permission]) : selected.add(permission);
        if (permission === 'read:sensitive') {
            selected.add('read');
        }
        await expect(trigger).toHaveText(summary(selected));
    }
    if (selected.has('read') && !token.permissions.includes('read') && !token.permissions.includes('read:sensitive')) {
        await checkbox(page, 'read').uncheck();
        selected.delete('read');
        await expect(trigger).toHaveText(summary(selected));
    }
    await trigger.click();

    if (token.scope) {
        // The option names the scope kinds, and newer versions add servers.
        await choose(form, 'Resources', /^Selected projects/);
        const selected = form.getByRole('button', { name: 'Selected', exact: true });
        await selected.click();
        await page.getByRole('option', { name: token.scope, exact: true }).click();
        // Escape would close the whole modal, and the open picker covers its trigger, so click outside it.
        await form.getByRole('heading', { name: 'Access' }).click();
        await expect(form.getByRole('button', { name: `Remove ${token.scope}` })).toBeVisible();
    }

    await form.getByRole('button', { name: 'Create token' }).click();

    const issued = modal(page, 'Copy your token');
    const value = issued.getByRole('textbox');
    await expect(value).toHaveValue(/\S/);
    const secret = await value.inputValue();
    await issued.getByRole('button', { name: 'Done' }).click();
    return secret;
}

/** Security > API tokens, filtered to the tokens whose description contains `description`. */
export async function findApiTokens(page: Page, description: string): Promise<void> {
    await page.goto('/security/api-tokens');
    await page.getByLabel('Search tokens', { exact: true }).fill(description);
}

/** Revokes the one token whose description is `description`. */
export async function revokeApiToken(page: Page, description: string): Promise<void> {
    await page.goto('/security/api-tokens');
    await page.getByRole('button', { name: `Actions for ${description}`, exact: true }).click();
    await page.getByRole('menuitem', { name: 'Revoke' }).filter({ visible: true }).click();
    await confirmInModal(page, 'Confirm API Token Revocation?', {
        text: { label: 'Token description', value: description },
        button: 'Revoke token',
    });
    await expect(page.getByText(description, { exact: true })).toBeHidden();
}
