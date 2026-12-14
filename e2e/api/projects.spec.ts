import { expect, test } from '../fixtures.js';

type ProjectSummary = { uuid: string; name: string; description: string | null };
type ProjectDetail = ProjectSummary & { environments: { name: string; uuid: string }[] };
type ValidationError = { message: string; errors: Record<string, string[]> };
type Message = { message: string };

test.describe('projects', () => {
    test('a write token creates a project that reads back with a production environment', async ({ api, name }) => {
        const projectName = name('created');
        const created = await (await api.withAbility('write')).post<{ uuid: string }>('projects', {
            data: { name: projectName, description: 'Made by the e2e suite' },
        });
        expect(created.status).toBe(201);

        const root = await api.root();
        try {
            const detail = await root.get<ProjectDetail>(`projects/${created.body.uuid}`);
            expect(detail.status).toBe(200);
            expect(detail.body).toMatchObject({ uuid: created.body.uuid, name: projectName, description: 'Made by the e2e suite' });
            expect(detail.body.environments.map((environment) => environment.name)).toEqual(['production']);

            const list = await root.get<ProjectSummary[]>('projects');
            expect(list.body.map((project) => project.uuid)).toContain(created.body.uuid);
        } finally {
            await root.delete(`projects/${created.body.uuid}`);
        }
    });

    test('a write token renames a project and changes its description', async ({ api, name, newProject }) => {
        const project = await newProject('rename');
        const newName = name('renamed');

        const updated = await (await api.withAbility('write')).patch<ProjectSummary>(`projects/${project.uuid}`, {
            data: { name: newName, description: 'Changed' },
        });
        expect(updated.status).toBe(201);
        expect(updated.body).toMatchObject({ uuid: project.uuid, name: newName, description: 'Changed' });

        const detail = await (await api.root()).get<ProjectDetail>(`projects/${project.uuid}`);
        expect(detail.body).toMatchObject({ name: newName, description: 'Changed' });
    });

    test('a delete token deletes an empty project', async ({ api, newProject }) => {
        const project = await newProject('delete');

        const deleted = await (await api.withAbility('delete')).delete<Message>(`projects/${project.uuid}`);
        expect(deleted.status).toBe(200);
        expect(deleted.body.message).toBe('Project deleted.');

        expect((await (await api.root()).get(`projects/${project.uuid}`)).status).toBe(404);
    });

    test('rejects a request without a token', async ({ api }) => {
        const response = await (await api.as(null)).get<Message>('projects');

        expect(response.status).toBe(401);
        expect(response.body.message).toBe('Unauthenticated.');
    });

    test('a read token cannot create, change, or delete a project', async ({ api, name, newProject }) => {
        const project = await newProject('read-only');
        const read = await api.withAbility('read');

        const created = await read.post<Message>('projects', { data: { name: name('not-created') } });
        expect(created.status).toBe(403);
        expect(created.body.message).toContain('write');

        const updated = await read.patch<Message>(`projects/${project.uuid}`, { data: { name: name('not-renamed') } });
        expect(updated.status).toBe(403);

        const deleted = await read.delete<Message>(`projects/${project.uuid}`);
        expect(deleted.status).toBe(403);
        expect(deleted.body.message).toContain('delete');

        const detail = await (await api.root()).get<ProjectDetail>(`projects/${project.uuid}`);
        expect(detail.body.name).toBe(project.name);
    });

    test('a write token cannot delete a project', async ({ api, newProject }) => {
        const project = await newProject('write-no-delete');

        const deleted = await (await api.withAbility('write')).delete<Message>(`projects/${project.uuid}`);
        expect(deleted.status).toBe(403);

        expect((await (await api.root()).get(`projects/${project.uuid}`)).status).toBe(200);
    });

    test('another team cannot see, change, or delete the project', async ({ api, suite, name, newProject }) => {
        const project = await newProject('other-team');
        const otherTeam = await api.as(suite.tokens.otherTeamRoot);

        const list = await otherTeam.get<ProjectSummary[]>('projects');
        expect(list.status).toBe(200);
        expect(list.body.map((item) => item.uuid)).not.toContain(project.uuid);

        expect((await otherTeam.get<Message>(`projects/${project.uuid}`)).status).toBe(404);
        expect((await otherTeam.patch<Message>(`projects/${project.uuid}`, { data: { name: name('stolen') } })).status).toBe(404);
        expect((await otherTeam.delete<Message>(`projects/${project.uuid}`)).status).toBe(404);

        const detail = await (await api.root()).get<ProjectDetail>(`projects/${project.uuid}`);
        expect(detail.body.name).toBe(project.name);
    });

    test('a project-scoped token sees only its own project', async ({ api, suite, newProject }) => {
        const otherProject = await newProject('outside-scope');
        const scoped = await api.as(suite.tokens.projectScoped);

        const list = await scoped.get<ProjectSummary[]>('projects');
        expect(list.status).toBe(200);
        expect(list.body.map((project) => project.uuid)).toEqual([suite.scopedProject.uuid]);

        expect((await scoped.get(`projects/${suite.scopedProject.uuid}`)).status).toBe(200);
        expect((await scoped.get(`projects/${otherProject.uuid}`)).status).toBe(404);
        expect((await scoped.get(`projects/${otherProject.uuid}/environments`)).status).toBe(404);
    });

    test('rejects an invalid project with the fields that failed', async ({ api, name, newProject }) => {
        const write = await api.withAbility('write');

        const missingName = await write.post<ValidationError>('projects', { data: { description: 'No name' } });
        expect(missingName.status).toBe(422);
        expect(missingName.body.message).toBe('Validation failed.');
        expect(Object.keys(missingName.body.errors)).toEqual(['name']);

        const badName = await write.post<ValidationError>('projects', { data: { name: 'ab', unknown: 'x' } });
        expect(badName.status).toBe(422);
        expect(Object.keys(badName.body.errors).sort()).toEqual(['name', 'unknown']);
        expect(badName.body.errors.unknown).toEqual(['This field is not allowed.']);

        const project = await newProject('invalid-update');
        const badUpdate = await write.patch<ValidationError>(`projects/${project.uuid}`, { data: { name: `${name('bad')};rm` } });
        expect(badUpdate.status).toBe(422);
        expect(Object.keys(badUpdate.body.errors)).toEqual(['name']);
    });
});
