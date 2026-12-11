import type { APIRequestContext } from '@playwright/test';
import { expect, test as setup } from '../fixtures.js';
import { authFile, env, NAME_PREFIX } from '../lib/env.js';
import { ABILITIES, clearState, newRunId, runName, writeState, type Ability, type SuiteState } from '../lib/state.js';
import { sweepProjects, sweepServers } from '../lib/sweep.js';
import { enableApiAccess } from '../ui/pages/advanced-settings.js';
import { createApiToken, offeredPermissions } from '../ui/pages/api-tokens.js';
import { login } from '../ui/pages/login.js';
import { createTeam, hasTeam, switchTeam } from '../ui/pages/team-switcher.js';

/**
 * Prepares the instance with user-visible features only, no test-only endpoint:
 * the root user comes from ROOT_USER_EMAIL and ROOT_USER_PASSWORD (the install options), the browser
 * turns on API access and creates the tokens and the second team, and everything else goes through /api/v1.
 */

const OTHER_TEAM = `${NAME_PREFIX}other-team`;


async function apiGet<T>(request: APIRequestContext, token: string, path: string): Promise<T> {
    const response = await request.get(`${env.baseURL}/api/v1/${path}`, { headers: { Authorization: `Bearer ${token}`, Accept: 'application/json' } });
    expect(response.status(), `GET /api/v1/${path}: ${await response.text()}`).toBe(200);
    return (await response.json()) as T;
}

setup('prepare the instance through the UI and the API', async ({ page, request }) => {
    setup.setTimeout(5 * 60_000);
    clearState();
    const runId = newRunId();

    await setup.step('wait for the instance', async () => {
        await expect.poll(async () => (await request.get(`${env.baseURL}/api/health`).catch(() => null))?.status(), { timeout: 120_000 }).toBe(200);
    });

    await setup.step('log in as the root user', async () => {
        await login(page, env.rootEmail(), env.rootPassword());
        // New tokens belong to the current team, and the session can still be in the team of an earlier run.
        await switchTeam(page, env.rootTeamName);
    });
    await setup.step('turn on API access', () => enableApiAccess(page));

    const rootToken = await setup.step('create the root token', () =>
        createApiToken(page, { description: runName({ runId }, 'root'), permissions: ['root'] }));
    await setup.step('check that the API accepts the root token', async () => {
        const team = await apiGet<{ name: string }>(request, rootToken, 'teams/current');
        expect(team.name).toBe(env.rootTeamName);
    });

    await setup.step('sweep leftovers of earlier runs', async () => {
        const failures = await sweepProjects(request, rootToken, NAME_PREFIX);
        expect(failures, 'projects that the sweep could not delete').toEqual([]);
        expect(await sweepServers(request, rootToken, NAME_PREFIX), 'servers and keys that the sweep could not delete').toEqual([]);
    });

    const scopedProjectName = runName({ runId }, 'scoped');
    const scopedProject = await setup.step('create the project of the scoped token', async () => {
        const response = await request.post(`${env.baseURL}/api/v1/projects`, {
            headers: { Authorization: `Bearer ${rootToken}`, Accept: 'application/json' },
            data: { name: scopedProjectName },
        });
        expect(response.status(), await response.text()).toBe(201);
        return { uuid: ((await response.json()) as { uuid: string }).uuid, name: scopedProjectName };
    });

    const offered = await setup.step('read the offered permissions', () => offeredPermissions(page));
    const ability: Partial<Record<Ability, string>> = {};
    for (const name of ABILITIES.filter((candidate) => offered.includes(candidate))) {
        ability[name] = await setup.step(`create the ${name} token`, () =>
            createApiToken(page, { description: runName({ runId }, name.replace(':', '-')), permissions: [name] }));
    }

    await setup.step('check the abilities of the tokens through the API', async () => {
        for (const [name, token] of Object.entries(ability) as [Ability, string][]) {
            const response = await request.get(`${env.baseURL}/api/v1/teams/current`, { headers: { Authorization: `Bearer ${token}`, Accept: 'application/json' } });
            expect(response.status(), `GET /teams/current (needs read) with the ${name} token`).toBe(name.startsWith('read') ? 200 : 403);
        }
    });

    const projectScoped = await setup.step('create the project-scoped token', () =>
        createApiToken(page, { description: runName({ runId }, 'project-scoped'), permissions: ['read'], scope: scopedProjectName }));
    await setup.step('check that the scoped token reads its project', () => apiGet(request, projectScoped, `projects/${scopedProject.uuid}`));

    const otherTeamRoot = await setup.step('create the second team and its root token', async () => {
        if (!(await hasTeam(page, OTHER_TEAM))) {
            await createTeam(page, OTHER_TEAM);
        }
        await switchTeam(page, OTHER_TEAM);
        const token = await createApiToken(page, { description: runName({ runId }, 'other-team-root'), permissions: ['root'] });
        await switchTeam(page, env.rootTeamName);
        return token;
    });

    const otherTeam = await setup.step('read the second team back', async () => {
        const team = await apiGet<{ id: number; name: string }>(request, otherTeamRoot, 'teams/current');
        expect(team.name).toBe(OTHER_TEAM);
        return { id: team.id, name: team.name };
    });

    await page.context().storageState({ path: authFile('owner.json') });

    const state: SuiteState = { runId, tokens: { root: rootToken, ability, projectScoped, otherTeamRoot }, scopedProject, otherTeam };
    writeState(state);
});
