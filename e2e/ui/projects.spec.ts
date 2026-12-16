import { expect, test } from '../fixtures.js';
import {
    addEnvironment,
    breadcrumbLink,
    createProject,
    deleteEnvironment,
    deleteProject,
    environmentLink,
    openProject,
    pageHeading,
    projectLink,
    renameEnvironment,
    renameProject,
    submitNewEnvironment,
} from './pages/projects.js';
import { modal } from './pages/modal.js';

type Project = { uuid: string; name: string; description: string | null };
type Environment = { uuid: string; name: string };

test.describe('projects', () => {
    test('a project created in the UI keeps its new name after a reload and in the API, and delete removes it', async ({ page, api, name }) => {
        const root = await api.root();
        const original = name('ui-project');
        const renamed = name('ui-project-renamed');

        const created = await test.step('create the project', () => createProject(page, original, 'Made in the UI'));
        await test.step('the API has the project with a production environment', async () => {
            const project = await root.get<Project>(`projects/${created.projectUuid}`);
            expect(project.status).toBe(200);
            expect(project.body).toMatchObject({ name: original, description: 'Made in the UI' });
            const environments = await root.get<Environment[]>(`projects/${created.projectUuid}/environments`);
            expect(environments.body.map((environment) => environment.name)).toEqual(['production']);
            expect(environments.body[0].uuid).toBe(created.environmentUuid);
        });
        await test.step('the project list shows it', async () => {
            await page.goto('/projects');
            await expect(projectLink(page, original)).toBeVisible();
        });

        await test.step('rename the project', () => renameProject(page, created.projectUuid, renamed));
        await test.step('the new name stays after a reload and in the API', async () => {
            await openProject(page, created.projectUuid);
            await expect(pageHeading(page)).toHaveText(renamed);
            await expect(breadcrumbLink(page, renamed)).toBeVisible();
            await page.goto('/projects');
            await expect(projectLink(page, renamed)).toBeVisible();
            await expect(projectLink(page, original)).toHaveCount(0);
            expect((await root.get<Project>(`projects/${created.projectUuid}`)).body.name).toBe(renamed);
        });

        await test.step('delete the project', () => deleteProject(page, created.projectUuid, renamed));
        await test.step('the project is gone from the list and the API', async () => {
            await expect(projectLink(page, renamed)).toHaveCount(0);
            expect((await root.get(`projects/${created.projectUuid}`)).status).toBe(404);
        });
    });
});

test.describe('environments', () => {
    test('an environment added in the UI can be renamed and deleted, and the API agrees', async ({ page, api, newProject }) => {
        const root = await api.root();
        const project = await newProject('ui-environments');
        const environmentNames = async () => (await root.get<Environment[]>(`projects/${project.uuid}/environments`)).body.map((environment) => environment.name).sort();

        const staging = await test.step('add the staging environment', () => addEnvironment(page, project.uuid, 'staging'));
        await test.step('the project page and the API list it', async () => {
            expect(await environmentNames()).toEqual(['production', 'staging']);
            await openProject(page, project.uuid);
            await expect(environmentLink(page, 'staging')).toBeVisible();
        });

        await test.step('rename it to preview', () => renameEnvironment(page, staging, 'preview'));
        await test.step('the new name stays after a reload and in the API', async () => {
            await openProject(page, project.uuid);
            await expect(environmentLink(page, 'preview')).toBeVisible();
            await expect(environmentLink(page, 'staging')).toHaveCount(0);
            await page.goto(`/project/${project.uuid}/environment/${staging.environmentUuid}`);
            await expect(breadcrumbLink(page, 'preview')).toBeVisible();
            const detail = await root.get<Environment>(`projects/${project.uuid}/${staging.environmentUuid}`);
            expect(detail.body).toMatchObject({ uuid: staging.environmentUuid, name: 'preview' });
        });

        await test.step('delete it', () => deleteEnvironment(page, staging, 'preview'));
        await test.step('only production is left in the project page and the API', async () => {
            await expect(environmentLink(page, 'production')).toBeVisible();
            await expect(environmentLink(page, 'preview')).toHaveCount(0);
            expect(await environmentNames()).toEqual(['production']);
        });
    });

    test('a duplicate environment name keeps the dialog open and announces the reason that the API gives', async ({ page, api, newProject }) => {
        const root = await api.root();
        const project = await newProject('ui-duplicate-environment');

        await submitNewEnvironment(page, project.uuid, 'production');
        // The toast is outside the open dialog, and a screen reader must still announce it.
        await expect(page.getByRole('alert').filter({ hasText: 'Environment with this name already exists.' })).toBeVisible();
        await expect(modal(page, 'New Environment')).toBeVisible();

        const viaApi = await root.post<{ message: string }>(`projects/${project.uuid}/environments`, { data: { name: 'production' } });
        expect(viaApi.status).toBe(409);
        expect(viaApi.body.message).toBe('Environment with this name already exists.');
        const environments = (await root.get<Environment[]>(`projects/${project.uuid}/environments`)).body;
        expect(environments.map((environment) => environment.name)).toEqual(['production']);
    });
});
