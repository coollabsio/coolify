import { expect, test } from '../fixtures.js';

type Server = { uuid: string; name: string };

test.describe('GET /servers', () => {
    test('lists the localhost server with a root token', async ({ api }) => {
        // The client checks the body against the Server schema of openapi.yaml.
        const response = await (await api.root()).get<Server[]>('servers');

        expect(response.status).toBe(200);
        expect(response.body.map((server) => server.name)).toContain('localhost');
    });

    test('rejects a request without a token', async ({ api }) => {
        const response = await (await api.as(null)).get<{ message: string }>('servers');

        expect(response.status).toBe(401);
        expect(response.body.message).toBe('Unauthenticated.');
    });

    test('rejects a token without the read ability', async ({ api }) => {
        const response = await (await api.withAbility('deploy')).get<{ message: string }>('servers');

        expect(response.status).toBe(403);
        expect(response.body.message).toContain('read');
    });

    test('does not list the servers of another team', async ({ api, suite }) => {
        const response = await (await api.as(suite.tokens.otherTeamRoot)).get<Server[]>('servers');

        expect(response.status).toBe(200);
        expect(response.body.map((server) => server.name)).not.toContain('localhost');
    });
});
