import { expect, type Page } from '@playwright/test';
import { modal } from './modal.js';

/** The UUIDs in the URL of an environment page: /project/{project}/environment/{environment}. */
export type EnvironmentPage = { projectUuid: string; environmentUuid: string };

const ENVIRONMENT_URL = /\/project\/([^/]+)\/environment\/([^/?#]+)/;

async function environmentFromUrl(page: Page): Promise<EnvironmentPage> {
    await expect(page).toHaveURL(ENVIRONMENT_URL);
    const [, projectUuid, environmentUuid] = page.url().match(ENVIRONMENT_URL)!;
    return { projectUuid, environmentUuid };
}

/** The link to a project in the list on /projects. */
export const projectLink = (page: Page, name: string) => page.getByRole('main').getByRole('link', { name: `Open ${name}`, exact: true });

/** The link to an environment in the list on the project page. */
export const environmentLink = (page: Page, name: string) => page.getByRole('main').getByRole('link', { name: `Open ${name}`, exact: true });

/** A link in the breadcrumb at the top of the page. */
export const breadcrumbLink = (page: Page, name: string) => page.getByRole('banner').getByRole('link', { name, exact: true });

export const pageHeading = (page: Page) => page.getByRole('main').getByRole('heading', { level: 1 });

/** Projects > New project. The new project opens on its production environment. */
export async function createProject(page: Page, name: string, description?: string): Promise<EnvironmentPage> {
    await page.goto('/projects');
    await page.getByRole('button', { name: 'New project' }).click();
    const form = modal(page, 'New Project');
    await form.getByLabel('Name', { exact: true }).fill(name);
    if (description) {
        await form.getByLabel('Description', { exact: true }).fill(description);
    }
    await form.getByRole('button', { name: 'Create project' }).click();
    return environmentFromUrl(page);
}

export async function openProject(page: Page, projectUuid: string): Promise<void> {
    await page.goto(`/project/${projectUuid}`);
}

/** Project page > New environment: fills in the name and submits the form. */
export async function submitNewEnvironment(page: Page, projectUuid: string, name: string): Promise<void> {
    await openProject(page, projectUuid);
    await page.getByRole('button', { name: 'New environment' }).click();
    const form = modal(page, 'New Environment');
    await form.getByLabel('Name', { exact: true }).fill(name);
    await form.getByRole('button', { name: 'Create environment' }).click();
}

/** Adds an environment. The page then opens the new environment. */
export async function addEnvironment(page: Page, projectUuid: string, name: string): Promise<EnvironmentPage> {
    await submitNewEnvironment(page, projectUuid, name);
    const opened = await environmentFromUrl(page);
    expect(opened.projectUuid).toBe(projectUuid);
    return opened;
}

/** Saves the Name field of a settings page with the bar that shows for unsaved changes. */
async function saveName(page: Page, name: string): Promise<void> {
    await page.getByRole('main').getByLabel('Name', { exact: true }).fill(name);
    await page.getByRole('button', { name: /^Save changes/ }).click();
    await expect(pageHeading(page)).toHaveText(name);
}

export async function renameProject(page: Page, projectUuid: string, name: string): Promise<void> {
    await page.goto(`/project/${projectUuid}/edit`);
    await saveName(page, name);
}

export async function renameEnvironment(page: Page, environment: EnvironmentPage, name: string): Promise<void> {
    await page.goto(`/project/${environment.projectUuid}/environment/${environment.environmentUuid}/edit`);
    await saveName(page, name);
}

/** Confirms a delete in the two-step dialog: type the name, then confirm. */
async function confirmDelete(page: Page, trigger: string, title: string, nameLabel: string, name: string): Promise<void> {
    await page.getByRole('button', { name: trigger, exact: true }).click();
    const dialog = modal(page, title);
    const confirm = dialog.getByRole('button', { name: 'Permanently Delete' });
    await expect(confirm).toBeVisible();
    // The instance setting "Disable two-step confirmation" removes the name field.
    const nameField = dialog.getByLabel(nameLabel, { exact: true });
    if (await nameField.count()) {
        await nameField.fill(name);
    }
    await confirm.click();
}

/** Project settings > Delete project. The project must be empty. The page then opens the project list. */
export async function deleteProject(page: Page, projectUuid: string, name: string): Promise<void> {
    await page.goto(`/project/${projectUuid}/edit`);
    await confirmDelete(page, 'Delete Project', 'Confirm Project Deletion?', 'Project Name', name);
    await expect(page).toHaveURL(/\/projects$/);
}

/** Environment settings > Delete. The environment must be empty. The page then opens the project. */
export async function deleteEnvironment(page: Page, environment: EnvironmentPage, name: string): Promise<void> {
    await page.goto(`/project/${environment.projectUuid}/environment/${environment.environmentUuid}/edit`);
    await confirmDelete(page, 'Delete', 'Confirm Environment Deletion?', 'Environment Name', name);
    await expect(page).toHaveURL(new RegExp(`/project/${environment.projectUuid}$`));
}

export async function searchProjects(page: Page, query: string) {
    const main = page.getByRole('main');
    await main.getByPlaceholder('Search projects', { exact: true }).fill(query);
    await expect(main.getByRole('button', { name: 'Clear search', exact: true })).toBeVisible();
}

export const projectCard = (page: Page, name: string) =>
    page.getByRole('main').getByRole('article').filter({ has: page.getByRole('link', { name: `Open ${name}`, exact: true }) });
