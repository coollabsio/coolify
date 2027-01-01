import {
    DOCKER_IMAGE,
    PUBLIC_GIT,
    SLOW_DOCKERFILE,
    applicationBody,
    expect,
    test,
    type Application,
    type Message,
    type ValidationError,
} from './applications.fixtures.js';

type Created = { uuid: string; domains: string };
type EnvironmentVariable = {
    uuid: string;
    key: string;
    value?: string | null;
    real_value?: string | null;
    is_preview: boolean;
    is_literal: boolean;
    is_multiline: boolean;
};

test.describe('applications', () => {
    for (const { label, tag, expected } of [
        { label: 'explicit', tag: DOCKER_IMAGE.tag, expected: DOCKER_IMAGE.tag },
        { label: 'zero', tag: '0', expected: '0' },
        { label: 'omitted', tag: undefined, expected: 'latest' },
        { label: 'empty', tag: '', expected: 'latest' },
    ]) {
        test(`a write token creates a Docker image application that reads back and is listed (${label} tag)`, async ({ api, name, newProject, localhostServer }) => {
            const project = await newProject('app-image');
            const applicationName = name('app-image');

            const created = await (await api.withAbility('write')).post<Created>('applications/dockerimage', {
                data: { ...applicationBody('dockerimage', project, localhostServer, applicationName), docker_registry_image_tag: tag },
            });
            expect(created.status).toBe(201);
            // Without a domain in the request, the application gets a generated URL with its UUID.
            expect(created.body.domains).toContain(created.body.uuid);

            const root = await api.root();
            try {
                const detail = await root.get<Application>(`applications/${created.body.uuid}`);
                expect(detail.status).toBe(200);
                expect(detail.body).toMatchObject({
                    uuid: created.body.uuid,
                    name: applicationName,
                    build_pack: 'dockerimage',
                    docker_registry_image_name: DOCKER_IMAGE.name,
                    docker_registry_image_tag: expected,
                    ports_exposes: DOCKER_IMAGE.port,
                    fqdn: created.body.domains,
                });

                const list = await root.get<Application[]>('applications');
                expect(list.status).toBe(200);
                expect(list.body.map((application) => application.uuid)).toContain(created.body.uuid);
            } finally {
                await root.delete(`applications/${created.body.uuid}`);
            }
        });
    }

    test('a write token creates an application from a public Git repository', async ({ api, name, newProject, localhostServer }) => {
        const project = await newProject('app-git');

        const created = await (await api.withAbility('write')).post<Created>('applications/public', {
            data: applicationBody('public', project, localhostServer, name('app-git')),
        });
        expect(created.status).toBe(201);

        const root = await api.root();
        try {
            const detail = await root.get<Application>(`applications/${created.body.uuid}`);
            expect(detail.body).toMatchObject({
                build_pack: 'dockerfile',
                git_branch: PUBLIC_GIT.branch,
                base_directory: PUBLIC_GIT.baseDirectory,
                ports_exposes: PUBLIC_GIT.port,
            });
            // A github.com URL is stored as owner/repository.
            expect(detail.body.git_repository).toMatch(/coollabsio\/coolify-examples$/);
        } finally {
            await root.delete(`applications/${created.body.uuid}`);
        }
    });

    test('a write token creates a Dockerfile application, and the root token reads the Dockerfile back', async ({ api, name, newProject, localhostServer }) => {
        const project = await newProject('app-dockerfile');

        const created = await (await api.withAbility('write')).post<Created>('applications/dockerfile', {
            data: applicationBody('dockerfile', project, localhostServer, name('app-dockerfile')),
        });
        expect(created.status).toBe(201);

        const root = await api.root();
        try {
            const detail = await root.get<Application>(`applications/${created.body.uuid}`);
            expect(detail.body.build_pack).toBe('dockerfile');
            expect(detail.body.dockerfile).toBe(SLOW_DOCKERFILE);
        } finally {
            await root.delete(`applications/${created.body.uuid}`);
        }
    });

    test('rejects an invalid application with the fields that failed', async ({ api, newProject, localhostServer }) => {
        const project = await newProject('app-invalid');
        const write = await api.withAbility('write');
        const target = { project_uuid: project.uuid, environment_name: 'production', server_uuid: localhostServer };

        const noImage = await write.post<ValidationError>('applications/dockerimage', { data: target });
        expect(noImage.status).toBe(422);
        expect(noImage.body.message).toBe('Validation failed.');
        expect(Object.keys(noImage.body.errors)).toEqual(['docker_registry_image_name']);

        // Unknown fields are rejected before the other rules run.
        const unknownField = await write.post<ValidationError>('applications/public', { data: { ...target, unknown_field: 'x' } });
        expect(unknownField.status).toBe(422);
        expect(unknownField.body.errors.unknown_field).toEqual(['This field is not allowed.']);

        const badRepository = await write.post<ValidationError>('applications/public', { data: { ...target, git_repository: 'not a url', build_pack: 'unknown' } });
        expect(badRepository.status).toBe(422);
        expect(Object.keys(badRepository.body.errors).sort()).toEqual(['build_pack', 'git_branch', 'git_repository']);

        const noEnvironment = await write.post<Message>('applications/dockerimage', {
            data: { project_uuid: project.uuid, server_uuid: localhostServer, docker_registry_image_name: 'nginx' },
        });
        expect(noEnvironment.status).toBe(422);

        const environment = await (await api.root()).get<{ applications: unknown[] }>(`projects/${project.uuid}/production`);
        expect(environment.body.applications).toEqual([]);
    });

    test('a write token changes an application, and invalid changes are rejected', async ({ api, name, newApplication }) => {
        const application = await newApplication('dockerimage', 'app-update');
        const write = await api.withAbility('write');
        const newName = name('app-updated');

        const updated = await write.patch<{ uuid: string }>(`applications/${application.uuid}`, {
            data: { name: newName, description: 'Changed by the e2e suite', ports_exposes: '8080' },
        });
        expect(updated.status).toBe(200);
        expect(updated.body.uuid).toBe(application.uuid);

        const invalid = await write.patch<ValidationError>(`applications/${application.uuid}`, { data: { ports_exposes: 'abc', unknown_field: 1 } });
        expect(invalid.status).toBe(422);
        expect(Object.keys(invalid.body.errors).sort()).toEqual(['ports_exposes', 'unknown_field']);

        const detail = await (await api.root()).get<Application>(`applications/${application.uuid}`);
        expect(detail.body).toMatchObject({ name: newName, description: 'Changed by the e2e suite', ports_exposes: '8080' });
    });

    test('a delete token deletes an application', async ({ api, newApplication }) => {
        const application = await newApplication('dockerimage', 'app-delete');

        const deleted = await (await api.withAbility('delete')).delete<Message>(`applications/${application.uuid}`);
        expect(deleted.status).toBe(200);
        expect(deleted.body.message).toBe('Application deletion request queued.');

        const root = await api.root();
        expect((await root.get(`applications/${application.uuid}`)).status).toBe(404);
        const list = await root.get<Application[]>('applications');
        expect(list.body.map((item) => item.uuid)).not.toContain(application.uuid);
    });

    test('rejects a request without a token', async ({ api, newApplication }) => {
        const application = await newApplication('dockerimage', 'app-no-token');
        const anonymous = await api.as(null);

        for (const response of [
            await anonymous.get<Message>('applications'),
            await anonymous.get<Message>(`applications/${application.uuid}`),
            await anonymous.delete<Message>(`applications/${application.uuid}`),
        ]) {
            expect(response.status).toBe(401);
            expect(response.body.message).toBe('Unauthenticated.');
        }
        expect((await (await api.root()).get(`applications/${application.uuid}`)).status).toBe(200);
    });

    test('each operation needs its permission', async ({ api, name, newApplication, localhostServer }) => {
        const application = await newApplication('dockerimage', 'app-abilities');

        const deployOnly = await api.withAbility('deploy');
        const read = await deployOnly.get<Message>(`applications/${application.uuid}`);
        expect(read.status).toBe(403);
        expect(read.body.message).toBe('Missing required permissions: read');

        const readOnly = await api.withAbility('read');
        const create = await readOnly.post<Message>('applications/dockerimage', {
            data: applicationBody('dockerimage', application.project, localhostServer, name('app-not-created')),
        });
        expect(create.status).toBe(403);
        expect(create.body.message).toBe('Missing required permissions: write');
        expect((await readOnly.patch<Message>(`applications/${application.uuid}`, { data: { name: name('app-not-renamed') } })).status).toBe(403);

        const writeOnly = await api.withAbility('write');
        const deleted = await writeOnly.delete<Message>(`applications/${application.uuid}`);
        expect(deleted.status).toBe(403);
        expect(deleted.body.message).toBe('Missing required permissions: delete');

        // instant_deploy starts a deployment, so it also needs the deploy permission.
        const instant = await writeOnly.post<Message>('applications/dockerimage', {
            data: { ...applicationBody('dockerimage', application.project, localhostServer, name('app-instant')), instant_deploy: true },
        });
        expect(instant.status).toBe(403);
        expect(instant.body.message).toBe('Missing required permissions: deploy');

        const root = await api.root();
        expect((await root.get<Application>(`applications/${application.uuid}`)).body.name).toBe(application.name);
        const environment = await root.get<{ applications: { uuid: string }[] }>(`projects/${application.project.uuid}/production`);
        expect(environment.body.applications.map((item) => item.uuid)).toEqual([application.uuid]);
    });

    test('another team cannot see, change, or delete the application, or create one in the project', async ({ api, suite, name, newApplication, localhostServer }) => {
        const application = await newApplication('dockerimage', 'app-other-team');
        const otherTeam = await api.as(suite.tokens.otherTeamRoot);

        const list = await otherTeam.get<Application[]>('applications');
        expect(list.status).toBe(200);
        expect(list.body.map((item) => item.uuid)).not.toContain(application.uuid);

        expect((await otherTeam.get(`applications/${application.uuid}`)).status).toBe(404);
        expect((await otherTeam.patch(`applications/${application.uuid}`, { data: { name: name('app-stolen') } })).status).toBe(404);
        expect((await otherTeam.get(`applications/${application.uuid}/envs`)).status).toBe(404);
        expect((await otherTeam.post(`applications/${application.uuid}/envs`, { data: { key: 'STOLEN', value: 'x' } })).status).toBe(404);
        expect((await otherTeam.delete(`applications/${application.uuid}`)).status).toBe(404);

        const created = await otherTeam.post<Message>('applications/dockerimage', {
            data: applicationBody('dockerimage', application.project, localhostServer, name('app-foreign')),
        });
        expect(created.status).toBe(404);
        expect(created.body.message).toBe('Project not found.');

        const root = await api.root();
        expect((await root.get<Application>(`applications/${application.uuid}`)).body.name).toBe(application.name);
        const envs = await root.get<EnvironmentVariable[]>(`applications/${application.uuid}/envs`);
        expect(envs.body.map((variable) => variable.key)).not.toContain('STOLEN');
    });

    test('a project-scoped token sees only the applications of its project', async ({ api, suite, name, newApplication, localhostServer }) => {
        const outside = await newApplication('dockerimage', 'app-outside-scope');
        const root = await api.root();
        const inside = await root.post<Created>('applications/dockerimage', {
            data: applicationBody('dockerimage', suite.scopedProject, localhostServer, name('app-in-scope')),
        });
        expect(inside.status).toBe(201);

        try {
            const scoped = await api.as(suite.tokens.projectScoped);
            const list = await scoped.get<Application[]>('applications');
            expect(list.status).toBe(200);
            expect(list.body.map((application) => application.uuid)).toEqual([inside.body.uuid]);
            expect((await scoped.get(`applications/${inside.body.uuid}`)).status).toBe(200);
            expect((await scoped.get(`applications/${outside.uuid}`)).status).toBe(404);
        } finally {
            await root.delete(`applications/${inside.body.uuid}`);
        }
    });

    test('secrets of an application are shown only to a token with read:sensitive', async ({ api, newApplication }) => {
        const application = await newApplication('dockerimage', 'app-secrets');
        expect((await (await api.root()).post(`applications/${application.uuid}/envs`, { data: { key: 'E2E_SECRET', value: 'e2e-secret-value' } })).status).toBe(201);

        const sensitive = await api.withAbility('read:sensitive');
        const full = await sensitive.get<Application>(`applications/${application.uuid}`);
        expect(full.status).toBe(200);
        // Coolify generates the webhook secrets and the proxy labels of every new application.
        expect(full.body.manual_webhook_secret_github).toEqual(expect.any(String));
        expect(full.body.custom_labels).toEqual(expect.any(String));
        const fullEnvs = await sensitive.get<EnvironmentVariable[]>(`applications/${application.uuid}/envs`);
        expect(fullEnvs.body.find((variable) => variable.key === 'E2E_SECRET' && !variable.is_preview)?.value).toBe('e2e-secret-value');

        const read = await api.withAbility('read');
        const masked = await read.get<Application>(`applications/${application.uuid}`);
        expect(masked.status).toBe(200);
        for (const field of ['manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea', 'custom_labels', 'dockerfile', 'docker_compose_raw', 'http_basic_auth_password']) {
            expect(masked.body, `the read token sees ${field}`).not.toHaveProperty(field);
        }
        const maskedEnvs = await read.get<EnvironmentVariable[]>(`applications/${application.uuid}/envs`);
        expect(maskedEnvs.body.map((variable) => variable.key)).toContain('E2E_SECRET');
        expect(JSON.stringify(maskedEnvs.body)).not.toContain('e2e-secret-value');

        const list = await read.get<Application[]>('applications');
        expect(JSON.stringify(list.body.find((item) => item.uuid === application.uuid))).not.toContain(full.body.manual_webhook_secret_github!);
    });
});

test.describe('application environment variables', () => {
    test('a write token adds variables, and each one also gets a copy for preview deployments', async ({ api, newApplication }) => {
        const application = await newApplication('dockerimage', 'env-create');
        const write = await api.withAbility('write');

        const created = await write.post<{ uuid: string }>(`applications/${application.uuid}/envs`, { data: { key: 'E2E_SINGLE', value: 'one' } });
        expect(created.status).toBe(201);

        const bulk = await write.patch<EnvironmentVariable[]>(`applications/${application.uuid}/envs/bulk`, {
            data: { data: [{ key: 'E2E_LITERAL', value: '$NOT_EXPANDED', is_literal: true }, { key: 'E2E_MULTILINE', value: 'line 1\nline 2', is_multiline: true }] },
        });
        expect(bulk.status).toBe(201);
        expect(bulk.body.map((variable) => variable.key).sort()).toEqual(['E2E_LITERAL', 'E2E_MULTILINE']);

        const envs = await (await api.root()).get<EnvironmentVariable[]>(`applications/${application.uuid}/envs`);
        expect(envs.status).toBe(200);
        const variables = envs.body.map(({ key, value, is_preview, is_literal, is_multiline }) => ({ key, value, is_preview, is_literal, is_multiline }));
        const expected = [
            { key: 'E2E_SINGLE', value: 'one', is_literal: false, is_multiline: false },
            { key: 'E2E_LITERAL', value: '$NOT_EXPANDED', is_literal: true, is_multiline: false },
            { key: 'E2E_MULTILINE', value: 'line 1\nline 2', is_literal: false, is_multiline: true },
        ];
        for (const isPreview of [false, true]) {
            expect(variables.filter((variable) => variable.is_preview === isPreview).sort((a, b) => a.key.localeCompare(b.key))).toEqual(
                expected.map((variable) => ({ ...variable, is_preview: isPreview })).sort((a, b) => a.key.localeCompare(b.key)),
            );
        }
        expect(envs.body.find((variable) => variable.uuid === created.body.uuid)?.is_preview).toBe(false);
    });

    test('a write token changes a variable, and a delete token deletes it', async ({ api, newApplication }) => {
        const application = await newApplication('dockerimage', 'env-update');
        const write = await api.withAbility('write');
        const created = await write.post<{ uuid: string }>(`applications/${application.uuid}/envs`, { data: { key: 'E2E_CHANGE', value: 'before' } });

        const updated = await write.patch<EnvironmentVariable>(`applications/${application.uuid}/envs`, { data: { key: 'E2E_CHANGE', value: 'after' } });
        expect(updated.status).toBe(201);
        expect(updated.body).toMatchObject({ uuid: created.body.uuid, key: 'E2E_CHANGE' });

        const root = await api.root();
        const read = async () => (await root.get<EnvironmentVariable[]>(`applications/${application.uuid}/envs`)).body;
        expect((await read()).find((variable) => variable.uuid === created.body.uuid)?.value).toBe('after');

        expect((await write.delete<Message>(`applications/${application.uuid}/envs/${created.body.uuid}`)).status).toBe(403);
        const deleted = await (await api.withAbility('delete')).delete<Message>(`applications/${application.uuid}/envs/${created.body.uuid}`);
        expect(deleted.status).toBe(200);
        expect(deleted.body.message).toBe('Environment variable deleted.');

        const remaining = await read();
        expect(remaining.map((variable) => variable.uuid)).not.toContain(created.body.uuid);
        // Only the variable for regular deployments is deleted. Its preview copy stays.
        expect(remaining.filter((variable) => variable.key === 'E2E_CHANGE').map((variable) => variable.is_preview)).toEqual([true]);
    });

    test('rejects a duplicate, a missing key, and a change to an unknown variable', async ({ api, newApplication }) => {
        const application = await newApplication('dockerimage', 'env-invalid');
        const write = await api.withAbility('write');
        expect((await write.post(`applications/${application.uuid}/envs`, { data: { key: 'E2E_DUPLICATE', value: 'first' } })).status).toBe(201);

        const duplicate = await write.post<Message>(`applications/${application.uuid}/envs`, { data: { key: 'E2E_DUPLICATE', value: 'second' } });
        expect(duplicate.status).toBe(409);
        expect(duplicate.body.message).toBe('Environment variable already exists. Use PATCH request to update it.');

        const noKey = await write.post<ValidationError>(`applications/${application.uuid}/envs`, { data: { value: 'no key' } });
        expect(noKey.status).toBe(422);
        expect(Object.keys(noKey.body.errors)).toEqual(['key']);

        const unknown = await write.patch<Message>(`applications/${application.uuid}/envs`, { data: { key: 'E2E_UNKNOWN', value: 'x' } });
        expect(unknown.status).toBe(404);

        const readOnly = await api.withAbility('read');
        expect((await readOnly.post<Message>(`applications/${application.uuid}/envs`, { data: { key: 'E2E_READ', value: 'x' } })).status).toBe(403);

        const envs = await (await api.root()).get<EnvironmentVariable[]>(`applications/${application.uuid}/envs`);
        expect(envs.body.filter((variable) => !variable.is_preview).map(({ key, value }) => ({ key, value }))).toEqual([{ key: 'E2E_DUPLICATE', value: 'first' }]);
    });
});
