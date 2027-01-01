import { expect, test } from '../api/applications.fixtures.js';
import { projectCard, projectLink, searchProjects } from './pages/projects.js';

test('the project grid shows resources for the current team and opens their environment', async ({ api, name, newApplication, page, suite }) => {
    const { project } = await newApplication('dockerimage', 'ui-summary');
    const root = await api.root();
    const environments = await root.get<{ uuid: string }[]>(`projects/${project.uuid}/environments`);
    expect(environments.status).toBe(200);
    expect(environments.body).toHaveLength(1);

    const other = await api.as(suite.tokens.otherTeamRoot);
    const foreignName = name('ui-summary-other');
    const foreign = await other.post<{ uuid: string }>('projects', { data: { name: foreignName } });
    expect(foreign.status).toBe(201);
    try {
        expect((await root.get(`projects/${foreign.body.uuid}`)).status).toBe(404);
        const response = await page.goto('/projects?ui=svelte&view=grid');
        if (process.env.EXPECT_GO_PROJECT_SUMMARY === '1') {
            expect(await response?.headerValue('x-coolify-project-summary')).toBe('go');
        }

        // Both projects match the search. Only the current team's project should appear.
        await searchProjects(page, project.name);
        const card = projectCard(page, project.name);
        await expect(card).toContainText('localhost');
        await expect(card).toContainText(/(?<!\d)1\s*environment\b/);
        await expect(card).toContainText(/(?<!\d)1\s*resource\b/);
        await expect(projectLink(page, foreignName)).toHaveCount(0);

        await projectLink(page, project.name).click();
        const path = `/project/${project.uuid}/environment/${environments.body[0].uuid}`;
        await expect(page).toHaveURL((url) => url.pathname === path);
        await page.goBack();
        await expect(page).toHaveURL((url) => url.pathname === '/projects');
        await searchProjects(page, project.name);
        await expect(projectLink(page, project.name)).toBeVisible();
    } finally {
        expect((await other.delete(`projects/${foreign.body.uuid}`)).status).toBe(200);
    }
});
