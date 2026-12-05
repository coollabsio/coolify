import { expect, test, waitForDeployment, type Application, type Deployment, type DeployResponse, type Message } from './applications.fixtures.js';

type ApplicationDeployments = { count: number; deployments: Deployment[] };
type Cancelled = { message: string; deployment_uuid: string; status: string };

/**
 * These tests deploy to the localhost server of the instance: a real `docker pull` and `docker run`,
 * and a Dockerfile build that the test cancels. In CI the localhost server is the runner.
 */
test.describe('deployments', () => {
    test.describe.configure({ timeout: 8 * 60_000 });

    test('a deploy token deploys a Docker image application, and the deployment and its logs read back', async ({ api, newApplication }) => {
        const application = await newApplication('dockerimage', 'deploy-image');
        const deploy = await api.withAbility('deploy');

        const triggered = await deploy.post<DeployResponse>('deploy', { params: { uuid: application.uuid } });
        expect(triggered.status).toBe(200);
        expect(triggered.body.deployments).toHaveLength(1);
        const [queued] = triggered.body.deployments;
        expect(queued).toMatchObject({ resource_uuid: application.uuid, message: `Application ${application.name} deployment queued.` });
        expect(queued.deployment_uuid).toEqual(expect.any(String));

        const read = await api.withAbility('read');
        const finished = await waitForDeployment(read, queued.deployment_uuid!, ['finished', 'failed', 'cancelled-by-user']);
        const sensitive = await api.withAbility('read:sensitive');
        const withLogs = await sensitive.get<Deployment>(`deployments/${queued.deployment_uuid}`);
        expect(finished.status, `deployment logs:\n${withLogs.body.logs}`).toBe('finished');
        expect(finished.application_name).toBe(application.name);

        // The deployment log is a secret: a read token gets no log.
        expect(withLogs.body.logs).toEqual(expect.any(String));
        expect(finished.logs ?? null).toBeNull();

        const history = await read.get<ApplicationDeployments>(`deployments/applications/${application.uuid}`);
        expect(history.status).toBe(200);
        expect(history.body.count).toBe(1);
        expect(history.body.deployments.map((deployment) => [deployment.deployment_uuid, deployment.status])).toEqual([[queued.deployment_uuid, 'finished']]);

        await test.step('the container logs need read:sensitive', async () => {
            const denied = await read.get<Message>(`applications/${application.uuid}/logs`);
            expect(denied.status).toBe(403);
            expect(denied.body.message).toBe('Missing required permissions: read:sensitive');

            // nginx writes its start messages to the container log.
            const logs = await sensitive.get<{ logs: string }>(`applications/${application.uuid}/logs`, { params: { lines: 100 } });
            expect(logs.status).toBe(200);
            expect(logs.body.logs).toContain('docker-entrypoint.sh');
        });

        await test.step('a deploy token stops the application', async () => {
            const stopped = await deploy.post<Message>(`applications/${application.uuid}/stop`);
            expect(stopped.status).toBe(200);
            expect(stopped.body.message).toBe('Application stopping request queued.');
            await expect
                .poll(async () => (await read.get<Application>(`applications/${application.uuid}`)).body.status, { timeout: 60_000 })
                .toMatch(/^exited/);
        });
    });

    test('a deploy token cancels a running build, and a cancelled deployment cannot be cancelled again', async ({ api, suite, newApplication }) => {
        const application = await newApplication('dockerfile', 'deploy-cancel');
        const deploy = await api.withAbility('deploy');
        const read = await api.withAbility('read');

        const triggered = await deploy.post<DeployResponse>('deploy', { data: { uuid: application.uuid, force: true } });
        expect(triggered.status).toBe(200);
        const deploymentUuid = triggered.body.deployments[0].deployment_uuid!;

        // The build sleeps for 10 minutes, so the deployment stays queued or in progress during these checks.
        const active = await read.get<Deployment[]>('deployments');
        expect(active.status).toBe(200);
        expect(active.body.map((deployment) => deployment.deployment_uuid)).toContain(deploymentUuid);
        const otherTeam = await api.as(suite.tokens.otherTeamRoot);
        const otherActive = await otherTeam.get<Deployment[]>('deployments');
        expect(otherActive.body.map((deployment) => deployment.deployment_uuid)).not.toContain(deploymentUuid);

        const byRead = await read.post<Message>(`deployments/${deploymentUuid}/cancel`);
        expect(byRead.status).toBe(403);
        expect(byRead.body.message).toBe('Missing required permissions: deploy');

        // openapi.yaml documents 403, not 404, for a deployment of another team.
        const byOtherTeam = await otherTeam.post<Message>(`deployments/${deploymentUuid}/cancel`);
        expect(byOtherTeam.status).toBe(403);
        expect((await read.get<Deployment>(`deployments/${deploymentUuid}`)).body.status).toMatch(/^(queued|in_progress)$/);

        const cancelled = await deploy.post<Cancelled>(`deployments/${deploymentUuid}/cancel`);
        expect(cancelled.status).toBe(200);
        expect(cancelled.body).toEqual({ message: 'Deployment cancelled successfully.', deployment_uuid: deploymentUuid, status: 'cancelled-by-user' });

        const after = await read.get<Deployment>(`deployments/${deploymentUuid}`);
        expect(after.body.status).toBe('cancelled-by-user');
        expect((await read.get<Deployment[]>('deployments')).body.map((deployment) => deployment.deployment_uuid)).not.toContain(deploymentUuid);

        const again = await deploy.post<Message>(`deployments/${deploymentUuid}/cancel`);
        expect(again.status).toBe(400);
        expect(again.body.message).toBe('Deployment cannot be cancelled. Current status: cancelled-by-user');
    });

    test('rejects a deploy without a token, without the deploy permission, or without a target, and queues nothing', async ({ api, newApplication }) => {
        const application = await newApplication('dockerimage', 'deploy-denied');

        const anonymous = await (await api.as(null)).post<Message>('deploy', { params: { uuid: application.uuid } });
        expect(anonymous.status).toBe(401);
        expect(anonymous.body.message).toBe('Unauthenticated.');

        const read = await api.withAbility('read');
        const byRead = await read.post<Message>('deploy', { params: { uuid: application.uuid } });
        expect(byRead.status).toBe(403);
        expect(byRead.body.message).toBe('Missing required permissions: deploy');

        const deploy = await api.withAbility('deploy');
        const noTarget = await deploy.post<Message>('deploy');
        expect(noTarget.status).toBe(400);
        expect(noTarget.body.message).toBe('You must provide uuid or tag.');

        const unknown = await deploy.post<Message>('deploy', { params: { uuid: 'e2e-unknown-uuid' } });
        expect(unknown.status).toBe(404);
        expect(unknown.body.message).toBe('No resources found.');

        // Old clients call GET /deploy. It answers 405 and deploys nothing.
        const byGet = await deploy.get<Message>('deploy', { params: { uuid: application.uuid } });
        expect(byGet.status).toBe(405);
        expect(byGet.headers.allow).toBe('POST');

        const history = await read.get<ApplicationDeployments>(`deployments/applications/${application.uuid}`);
        expect(history.body).toEqual({ count: 0, deployments: [] });
    });

    test('another team cannot deploy the application or read its deployments', async ({ api, suite, newApplication }) => {
        const application = await newApplication('dockerimage', 'deploy-other-team');
        const otherTeam = await api.as(suite.tokens.otherTeamRoot);

        const triggered = await otherTeam.post<Message>('deploy', { params: { uuid: application.uuid } });
        expect(triggered.status).toBe(404);
        expect(triggered.body.message).toBe('No resources found.');
        expect((await otherTeam.post(`applications/${application.uuid}/start`)).status).toBe(404);
        expect((await otherTeam.get(`deployments/applications/${application.uuid}`)).status).toBe(404);
        expect((await otherTeam.get(`applications/${application.uuid}/logs`)).status).toBe(404);

        const read = await api.withAbility('read');
        const history = await read.get<ApplicationDeployments>(`deployments/applications/${application.uuid}`);
        expect(history.body.count).toBe(0);

        // A deployment that this team starts is not visible to the other team.
        const started = await (await api.withAbility('deploy')).post<{ message: string; deployment_uuid: string }>(`applications/${application.uuid}/start`);
        expect(started.status).toBe(200);
        expect(started.body.message).toBe('Deployment request queued.');
        expect((await otherTeam.get<Message>(`deployments/${started.body.deployment_uuid}`)).status).toBe(404);
        expect((await read.get(`deployments/${started.body.deployment_uuid}`)).status).toBe(200);
        await waitForDeployment(read, started.body.deployment_uuid, ['finished', 'failed', 'cancelled-by-user']);
    });
});
