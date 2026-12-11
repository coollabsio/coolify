import { expect, test as base, type ApiClient, type NewProject } from '../fixtures.js';

/** The fields that these specs read. The API client checks the whole body against openapi.yaml. */
export type Application = {
    uuid: string;
    name: string;
    description: string | null;
    build_pack: string;
    status: string;
    ports_exposes: string;
    fqdn: string | null;
    git_repository: string | null;
    git_branch: string | null;
    base_directory: string | null;
    docker_registry_image_name: string | null;
    docker_registry_image_tag: string | null;
    dockerfile?: string | null;
    custom_labels?: string | null;
    manual_webhook_secret_github?: string | null;
};

export type Deployment = { deployment_uuid: string; application_name: string; status: string; logs?: string | null };
export type DeployResponse = { deployments: { message: string; resource_uuid: string; deployment_uuid?: string }[] };
export type ValidationError = { message: string; errors: Record<string, string[]> };
export type Message = { message: string };

/** A container that starts in seconds and writes a log line at start. */
export const DOCKER_IMAGE = { name: 'nginx', tag: 'alpine', port: '80' };

/** A build that runs for 10 minutes, so that a test can cancel it while it is queued or in progress. */
export const SLOW_DOCKERFILE = 'FROM alpine:3.22\nRUN sleep 600\nCMD ["sleep", "infinity"]\n';

export const PUBLIC_GIT = { repository: 'https://github.com/coollabsio/coolify-examples', branch: 'v4.x', baseDirectory: '/dockerfile', port: '3000' };

export type ApplicationKind = 'dockerimage' | 'dockerfile' | 'public';

export type NewApplication = { uuid: string; name: string; project: NewProject };

/** The request body that creates an application of each kind in the production environment of a project. */
export function applicationBody(kind: ApplicationKind, project: NewProject, serverUuid: string, name: string): Record<string, unknown> {
    const target = { project_uuid: project.uuid, environment_name: 'production', server_uuid: serverUuid, name };
    switch (kind) {
        case 'dockerimage':
            return { ...target, docker_registry_image_name: DOCKER_IMAGE.name, docker_registry_image_tag: DOCKER_IMAGE.tag, ports_exposes: DOCKER_IMAGE.port };
        case 'dockerfile':
            return { ...target, dockerfile: Buffer.from(SLOW_DOCKERFILE).toString('base64') };
        case 'public':
            return {
                ...target,
                git_repository: PUBLIC_GIT.repository,
                git_branch: PUBLIC_GIT.branch,
                build_pack: 'dockerfile',
                base_directory: PUBLIC_GIT.baseDirectory,
                ports_exposes: PUBLIC_GIT.port,
            };
    }
}

/** Polls a deployment until it has one of `statuses`, and returns it. */
export async function waitForDeployment(client: ApiClient, deploymentUuid: string, statuses: string[], timeout = 5 * 60_000): Promise<Deployment> {
    let deployment: Deployment | undefined;
    await expect
        .poll(
            async () => {
                const response = await client.get<Deployment>(`deployments/${deploymentUuid}`);
                expect(response.status).toBe(200);
                deployment = response.body;
                return deployment.status;
            },
            { timeout, intervals: [2_000, 5_000], message: `deployment ${deploymentUuid} reaches ${statuses.join(' or ')}` },
        )
        .toMatch(new RegExp(`^(${statuses.join('|')})$`));
    return deployment!;
}

type ApplicationFixtures = {
    /** The UUID of the server named localhost: the host of the instance, which can build and run containers. */
    localhostServer: string;
    /** Creates a project and an application in it with the root token. The application is deleted after the test. */
    newApplication: (kind: ApplicationKind, label: string) => Promise<NewApplication>;
};

export const test = base.extend<ApplicationFixtures>({
    localhostServer: async ({ api }, use) => {
        const servers = await (await api.root()).get<{ uuid: string; name: string }[]>('servers');
        const localhost = servers.body.find((server) => server.name === 'localhost');
        expect(localhost, 'the instance has a server named localhost').toBeDefined();
        await use(localhost!.uuid);
    },

    newApplication: async ({ api, name, newProject, localhostServer }, use) => {
        const root = await api.root();
        const created: string[] = [];
        await use(async (kind, label) => {
            const project = await newProject(label);
            const applicationName = name(label);
            const response = await root.post<{ uuid: string }>(`applications/${kind}`, { data: applicationBody(kind, project, localhostServer, applicationName) });
            expect(response.status, JSON.stringify(response.body)).toBe(201);
            created.push(response.body.uuid);
            return { uuid: response.body.uuid, name: applicationName, project };
        });
        // A test can delete its application itself, so a 404 is fine here. The newProject fixture then deletes the project.
        for (const uuid of created) {
            expect([200, 404]).toContain((await root.delete(`applications/${uuid}`)).status);
        }
    },
});

export { expect };
