import type { Locator } from '@playwright/test';
import { expect, test } from '../fixtures.js';
import { sshTarget } from '../lib/env.js';
import { chooseResourceType, serverChoice } from './pages/new-resource.js';
import {
    addPrivateKey,
    checkpointResult,
    generatePrivateKey,
    openAddPrivateKey,
    openNewServer,
    privateKeyPicker,
    restorePreviousIp,
    restorePreviousIpButton,
    revalidateButton,
    submitNewServer,
    validateServer,
} from './pages/servers.js';

type Server = { uuid: string; name: string; ip: string; settings: { is_reachable: boolean; is_usable: boolean } };
type PrivateKey = { uuid: string; name: string };

const target = sshTarget();
const NEEDS_TARGET = 'needs an SSH target: set SSH_TARGET_HOST and SSH_TARGET_KEY_FILE (e2e/ssh-target.sh)';

/** Every step of the validation ends with success. */
async function expectValidated(dialog: Locator): Promise<void> {
    // A server without the prerequisites or Docker gets them installed first, which takes minutes.
    for (const step of ['Server is reachable', 'Supported OS type', 'Prerequisites are installed', 'Docker is installed', 'Docker Compose is installed', 'Minimum Docker version']) {
        await expect(checkpointResult(dialog, step), step).toBeVisible({ timeout: 8 * 60_000 });
        await expect(checkpointResult(dialog, step), step).toHaveAccessibleName('Done');
    }
}

/**
 * Each test deletes its server and then its private key through the API. The tests of this file run one
 * after the other in one worker, so the servers that use the SSH target never exist at the same time:
 * Coolify allows one server for each host and port.
 */
const serverTest = test.extend<{ removeAfterTest: { server: (uuid: string) => void; key: (name: string) => void } }>({
    removeAfterTest: async ({ api }, use) => {
        const servers: string[] = [];
        const keys: string[] = [];
        await use({ server: (uuid) => servers.push(uuid), key: (name) => keys.push(name) });

        const root = await api.root();
        for (const uuid of servers) {
            expect([200, 404]).toContain((await root.delete(`servers/${uuid}`)).status);
        }
        const all = (await root.get<PrivateKey[]>('security/keys')).body;
        for (const key of all.filter((candidate) => keys.includes(candidate.name))) {
            expect((await root.delete(`security/keys/${key.uuid}`)).status).toBe(200);
        }
    },
});

serverTest.describe('servers', () => {
    serverTest('a server that does not resolve fails validation with the reason', async ({ page, api, name, removeAfterTest }) => {
        await openNewServer(page);
        removeAfterTest.key(await generatePrivateKey(page));
        const uuid = await submitNewServer(page, { name: name('unknown-host'), host: `${name('host')}.invalid` });
        removeAfterTest.server(uuid);

        const dialog = await validateServer(page);
        await expect(checkpointResult(dialog, 'Server is reachable')).toBeVisible({ timeout: 60_000 });
        await expect(checkpointResult(dialog, 'Server is reachable')).toHaveAccessibleName('Failed');
        await expect(dialog).toContainText('Server is not reachable');
        await expect(dialog).toContainText(/Could not resolve hostname/i);

        const server = await (await api.root()).get<Server>(`servers/${uuid}`);
        expect(server.body.settings).toMatchObject({ is_reachable: false, is_usable: false });
    });

    serverTest('a key that the server does not accept fails validation with the reason', async ({ page, api, name, removeAfterTest }) => {
        serverTest.skip(!target, NEEDS_TARGET);
        await openNewServer(page);
        removeAfterTest.key(await generatePrivateKey(page));
        const uuid = await submitNewServer(page, { name: name('wrong-key'), host: target!.host, port: target!.port, user: target!.user });
        removeAfterTest.server(uuid);

        const dialog = await validateServer(page);
        await expect(checkpointResult(dialog, 'Server is reachable')).toBeVisible({ timeout: 60_000 });
        await expect(checkpointResult(dialog, 'Server is reachable')).toHaveAccessibleName('Failed');
        await expect(dialog).toContainText('Server is not reachable');
        await expect(dialog).toContainText(/Permission denied/i);

        const server = await (await api.root()).get<Server>(`servers/${uuid}`);
        expect(server.body.settings).toMatchObject({ is_reachable: false, is_usable: false });
    });

    serverTest('a server added with its private key validates and is ready for resources with Docker', async ({ page, api, name, newProject, removeAfterTest }) => {
        serverTest.skip(!target, NEEDS_TARGET);
        serverTest.setTimeout(10 * 60_000);
        const serverName = name('server');
        const keyName = name('key');

        const root = await api.root();

        await openNewServer(page);
        await serverTest.step('add the private key manually: paste it and save at once', async () => {
            removeAfterTest.key(keyName);
            const dialog = await addPrivateKey(page, keyName, target!.privateKey);
            await expect(dialog).toBeHidden();
            await expect(page.getByRole('status').filter({ hasText: 'Private key created successfully.' })).toBeVisible();
            await expect(privateKeyPicker(page)).toHaveText(keyName);
            const keys = (await root.get<PrivateKey[]>('security/keys')).body;
            expect(keys.filter((candidate) => candidate.name === keyName)).toHaveLength(1);
        });
        await serverTest.step('the dialog opens again with an empty form', async () => {
            const dialog = await openAddPrivateKey(page);
            await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue('');
            await expect(dialog.getByLabel('Private key', { exact: true })).toHaveValue('');
            await dialog.getByRole('button', { name: 'Close', exact: true }).click();
            await expect(dialog).toBeHidden();
        });
        const uuid = await submitNewServer(page, { name: serverName, host: target!.host, port: target!.port, user: target!.user });
        removeAfterTest.server(uuid);

        const dialog = await validateServer(page);
        await expectValidated(dialog);
        await dialog.getByRole('button', { name: 'Close', exact: true }).first().click();
        await expect(revalidateButton(page)).toBeVisible();

        await page.reload();
        await expect(revalidateButton(page)).toBeVisible();

        const server = await root.get<Server>(`servers/${uuid}`);
        expect(server.body).toMatchObject({ name: serverName, ip: target!.host });
        expect(server.body.settings).toMatchObject({ is_reachable: true, is_usable: true });

        await serverTest.step('a new resource can use the server', async () => {
            const project = await newProject('server-resources');
            const [environment] = (await root.get<{ uuid: string }[]>(`projects/${project.uuid}/environments`)).body;
            const usable = (await root.get<Server[]>('servers')).body.filter((candidate) => candidate.settings.is_usable);
            await chooseResourceType(page, project.uuid, environment.uuid, 'Docker Image');
            if (usable.length > 1) {
                await expect(serverChoice(page, serverName)).toBeVisible();
            } else {
                // The only usable server is the new one, so the page selects it and asks for the image.
                expect(usable.map((candidate) => candidate.uuid)).toEqual([uuid]);
                await expect(page.getByRole('main').getByLabel('Image name', { exact: true })).toBeVisible();
            }
        });
    });

    serverTest('restoring the previous IP of a server with a placeholder IP shows the validation and connects again', async ({ page, api, name, removeAfterTest }) => {
        serverTest.skip(!target, NEEDS_TARGET);
        serverTest.setTimeout(10 * 60_000);
        const root = await api.root();
        const keyName = name('restore-key');
        removeAfterTest.key(keyName);
        const key = await root.post<{ uuid: string }>('security/keys', { data: { name: keyName, private_key: target!.privateKey } });
        expect(key.status, JSON.stringify(key.body)).toBe(201);
        const created = await root.post<{ uuid: string }>('servers', {
            data: { name: name('restore-ip'), ip: target!.host, port: target!.port, user: target!.user, private_key_uuid: key.body.uuid },
        });
        expect(created.status, JSON.stringify(created.body)).toBe(201);
        const uuid = created.body.uuid;
        removeAfterTest.server(uuid);

        // The cleanup of Coolify Cloud sets this placeholder on a server that stays unreachable.
        const parked = await root.patch(`servers/${uuid}`, { data: { ip: '1.2.3.4' } });
        expect(parked.status, JSON.stringify(parked.body)).toBe(201);
        expect((await root.get<Server>(`servers/${uuid}`)).body.ip).toBe('1.2.3.4');

        await page.goto(`/server/${uuid}`);
        const dialog = await restorePreviousIp(page);
        await expect(dialog).toBeVisible();
        await expectValidated(dialog);
        await dialog.getByRole('button', { name: 'Close', exact: true }).first().click();
        await expect(restorePreviousIpButton(page)).toBeHidden();

        const server = await root.get<Server>(`servers/${uuid}`);
        expect(server.body.ip).toBe(target!.host);
        expect(server.body.settings).toMatchObject({ is_reachable: true, is_usable: true });
    });
});
