import type { Browser, BrowserContext, Page } from '@playwright/test';
import { randomBytes } from 'node:crypto';
import { expect, test } from '../fixtures.js';
import { authFile, env } from '../lib/env.js';
import { runName } from '../lib/state.js';
import { currentStep, totp } from '../lib/totp.js';
import { setRegistration, type Registration } from './pages/advanced-settings.js';
import { createApiToken, findApiTokens, revokeApiToken } from './pages/api-tokens.js';
import { openDashboard } from './pages/dashboard.js';
import { deleteInstanceUsers } from './pages/instance-users.js';
import { authError, login, logout, submitLogin, submitRecoveryCode, submitTwoFactorCode } from './pages/login.js';
import { dismissPopups } from './pages/popups.js';
import { changeName, deleteAccount, disableTwoFactor, enableTwoFactor, profileName, twoFactorEnabled } from './pages/profile.js';
import { register, type NewAccount } from './pages/register.js';
import { updateTeam } from './pages/team-settings.js';

/**
 * The life of one account: registration, login, two-factor authentication, profile and team settings,
 * API tokens, and account deletion. The tests run in order and share the browser of the new user.
 *
 * Each run registers one user: the instance allows 3 registrations from one address in 10 minutes and
 * 5 logins of one email in a minute. The root user deletes users of earlier runs that a failure left.
 */
test.describe.configure({ mode: 'serial' });

/** Users of this spec, of any run. A rename keeps the prefix. */
const ACCOUNT_USERS = /^e2e-[a-z0-9]+-account-/;

let account: NewAccount;
let user: Page;
let userContext: BrowserContext;
let registrationBefore: Registration | undefined;

const twoFactor = { secret: '', recoveryCodes: [] as string[], lastStep: 0 };
const tokens = { read: '', writeDelete: '' };

/** A code for a time step after the last used one: the instance accepts each code only once. */
function nextCode(): string {
    const step = Math.max(currentStep(), twoFactor.lastStep + 1);
    twoFactor.lastStep = step;
    return totp(twoFactor.secret, step);
}

/** A new password for each run, with the upper case, lower case, digit, and symbol that the instance asks for. */
function newPassword(): string {
    return `${randomBytes(12).toString('base64url')}Aa1!`;
}

async function newPage(context: BrowserContext): Promise<Page> {
    const page = await context.newPage();
    await dismissPopups(page);
    return page;
}

async function asRoot<T>(browser: Browser, action: (page: Page) => Promise<T>): Promise<T> {
    const context = await browser.newContext({ storageState: authFile('owner.json') });
    try {
        return await action(await newPage(context));
    } finally {
        await context.close();
    }
}

test.beforeAll(async ({ browser, suite }, testInfo) => {
    // A retry starts the journey again with a new user.
    const label = `account-${testInfo.retry}`;
    account = {
        name: runName(suite, label),
        email: `${runName(suite, label)}@example.com`,
        password: newPassword(),
    };
    userContext = await browser.newContext({ storageState: { cookies: [], origins: [] } });
    user = await newPage(userContext);
});

test.afterAll(async ({ browser }) => {
    await userContext?.close();
    await asRoot(browser, async (page) => {
        if (registrationBefore) {
            await setRegistration(page, registrationBefore);
        }
        // The user of a failed attempt, and users that a killed run left.
        await deleteInstanceUsers(page, 'e2e-', ACCOUNT_USERS, env.rootPassword());
    });
});

test('the registration page follows the instance setting', async ({ page }) => {
    registrationBefore = await setRegistration(page, 'Registration disabled');
    await user.goto('/register');
    await expect(user).toHaveURL(/\/login$/);

    await setRegistration(page, 'Anyone can register');
    await register(user, account);
    await expect(user, 'registered (the instance allows 3 registrations from one address in 10 minutes)').not.toHaveURL(/\/(register|login)$/);
    await openDashboard(user);

    await setRegistration(page, registrationBefore);
});

test('logging out ends the session, and protected pages then open the login page', async () => {
    await logout(user);
    for (const path of ['/projects', '/team', '/profile']) {
        await user.goto(path);
        await expect(user, `${path} without a session`).toHaveURL(/\/login$/);
    }
});

test('a guest who opens a protected page lands on that page after the login', async ({ browser }) => {
    // A new browser: the first page of the session is the one to come back to.
    await userContext.close();
    userContext = await browser.newContext({ storageState: { cookies: [], origins: [] } });
    user = await newPage(userContext);

    await user.goto('/profile');
    await expect(user).toHaveURL(/\/login$/);
    await login(user, account.email, account.password);
    await expect(user).toHaveURL(/\/profile$/);
});

test('a wrong password shows an error and opens no session', async ({ browser }) => {
    const guest = await browser.newContext({ storageState: { cookies: [], origins: [] } });
    const page = await guest.newPage();
    await submitLogin(page, account.email, `${account.password}-wrong`);

    await expect(authError(page)).toBeVisible();
    await expect(page).toHaveURL(/\/login$/);
    await page.goto('/profile');
    await expect(page).toHaveURL(/\/login$/);
    await guest.close();
});

test('two-factor authentication turns on with a code from the setup key', async () => {
    const result = await enableTwoFactor(user, account.password, (secret) => {
        twoFactor.secret = secret;
        return nextCode();
    });
    twoFactor.recoveryCodes = result.recoveryCodes;

    expect(result.recoveryCodes.length).toBeGreaterThan(0);
    await expect(await twoFactorEnabled(user)).toBeVisible();
});

test('the login asks for the second factor and accepts each recovery code once', async () => {
    const [recoveryCode] = twoFactor.recoveryCodes;
    await logout(user);
    await submitLogin(user, account.email, account.password);
    await submitRecoveryCode(user, recoveryCode);
    await expect(user).not.toHaveURL(/\/(login|two-factor-challenge)/);

    await logout(user);
    await submitLogin(user, account.email, account.password);
    await submitRecoveryCode(user, recoveryCode);
    await expect(authError(user)).toBeVisible();
    await expect(user).toHaveURL(/\/two-factor-challenge$/);

    await submitTwoFactorCode(user, nextCode());
    await expect(user).not.toHaveURL(/\/(login|two-factor-challenge)/);
});

test('two-factor authentication turns off, and the login asks only for the password', async () => {
    await disableTwoFactor(user, account.password);

    await logout(user);
    await login(user, account.email, account.password);
    await expect(user).not.toHaveURL(/\/two-factor-challenge/);
});

test('the profile name and the team settings are saved', async ({ api, name }) => {
    const newName = `${account.name}-renamed`;
    await changeName(user, newName);
    await expect(await profileName(user)).toHaveValue(newName);
    await expect(user.getByRole('button', { name: `Account menu for ${newName}` }).filter({ visible: true })).toBeVisible();

    const team = { name: name('account-team'), description: 'Changed by the e2e suite' };
    await updateTeam(user, team);
    await user.reload();
    await expect(user.getByLabel('Name', { exact: true }).filter({ visible: true })).toHaveValue(team.name);
    await expect(user.getByLabel('Description', { exact: true }).filter({ visible: true })).toHaveValue(team.description);

    tokens.read = await createApiToken(user, { description: name('account-read'), permissions: ['read'] });
    const reader = await api.as(tokens.read);
    const current = await reader.get<{ name: string; description: string }>('teams/current');
    expect(current.status).toBe(200);
    expect(current.body).toMatchObject(team);
    const members = await reader.get<{ name: string; email: string }[]>('teams/current/members');
    expect(members.status).toBe(200);
    expect(members.body).toEqual([expect.objectContaining({ name: newName, email: account.email })]);
});

test('an API token is shown once, can do only what its permissions allow, and stops working when revoked', async ({ api, name }) => {
    const readDescription = name('account-read');
    const writeDescription = name('account-write-delete');
    tokens.writeDelete = await createApiToken(user, { description: writeDescription, permissions: ['write', 'delete'] });

    await findApiTokens(user, name('account-'));
    await expect(user.getByText(readDescription, { exact: true })).toBeVisible();
    await expect(user.getByText(writeDescription, { exact: true })).toBeVisible();
    const page = await user.content();
    for (const token of [tokens.read, tokens.writeDelete]) {
        expect(page, 'the token list shows no token value').not.toContain(token.split('|').pop());
    }

    const reader = await api.as(tokens.read);
    const writer = await api.as(tokens.writeDelete);
    expect((await reader.post('projects', { data: { name: name('account-denied') } })).status).toBe(403);
    expect((await writer.get('teams/current')).status).toBe(403);
    const created = await writer.post<{ uuid: string }>('projects', { data: { name: name('account-project') } });
    expect(created.status).toBe(201);
    expect((await writer.delete(`projects/${created.body.uuid}`)).status).toBe(200);
    expect((await reader.get(`projects/${created.body.uuid}`)).status).toBe(404);

    await revokeApiToken(user, readDescription);
    expect((await reader.get('teams/current')).status).toBe(401);
});

test('a deleted account can no longer use its session or its tokens', async ({ api, name }) => {
    await deleteAccount(user, account.email, account.password);

    await expect(user).toHaveURL(/\/login$/);
    await user.goto('/profile');
    await expect(user).toHaveURL(/\/login$/);
    expect((await (await api.as(tokens.writeDelete)).post('projects', { data: { name: name('account-never') } })).status).toBe(401);
});
