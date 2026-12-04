import { test as base, expect, type APIRequestContext } from '@playwright/test';
import { env } from './lib/env.js';
import fs from 'node:fs';
import { OpenApiValidator, type KnownMismatch } from './lib/openapi.js';
import { dismissPopups } from './ui/pages/popups.js';
import { readState, runName, type Ability, type SuiteState } from './lib/state.js';

export type ApiResponse<T = unknown> = { status: number; body: T; headers: Record<string, string> };

type RequestOptions = { data?: unknown; params?: Record<string, string | number | boolean> };

/**
 * A REST client for /api/v1. It checks every response against openapi.yaml: a body that does not
 * match its documented schema fails the test. A path or status that the spec does not document is
 * added to the report as an `openapi-gap` annotation, and fails the test only with OPENAPI_STRICT=1.
 */
export class ApiClient {
    constructor(
        private readonly request: APIRequestContext,
        private readonly validator: OpenApiValidator,
        private readonly onGap: (message: string) => void,
    ) {}

    get<T = unknown>(path: string, options: RequestOptions = {}) {
        return this.send<T>('GET', path, options);
    }

    post<T = unknown>(path: string, options: RequestOptions = {}) {
        return this.send<T>('POST', path, options);
    }

    patch<T = unknown>(path: string, options: RequestOptions = {}) {
        return this.send<T>('PATCH', path, options);
    }

    delete<T = unknown>(path: string, options: RequestOptions = {}) {
        return this.send<T>('DELETE', path, options);
    }

    private async send<T>(method: string, path: string, options: RequestOptions): Promise<ApiResponse<T>> {
        const response = await this.request.fetch(path.replace(/^\//, ''), { method, ...options, failOnStatusCode: false });
        const text = await response.text();
        const isJson = (response.headers()['content-type'] ?? '').includes('json');
        const body = (isJson && text ? JSON.parse(text) : text) as T;

        const check = this.validator.check(method, response.url(), response.status(), body);
        if (check.kind === 'invalid') {
            throw new Error(`OpenAPI contract: ${check.message}`);
        }
        if (check.kind === 'gap') {
            this.onGap(check.message);
        }
        return { status: response.status(), body, headers: response.headers() };
    }
}

type Api = {
    /** A client that sends this bearer token, or no token for `null`. */
    as(token: string | null): Promise<ApiClient>;
    root(): Promise<ApiClient>;
    withAbility(ability: Ability): Promise<ApiClient>;
};

export type NewProject = { uuid: string; name: string };

type TestFixtures = {
    api: Api;
    name: (label: string) => string;
    /** Creates a project with the root token, and deletes it after the test. */
    newProject: (label: string) => Promise<NewProject>;
};

export const test = base.extend<TestFixtures, { suite: SuiteState; validator: OpenApiValidator }>({
    suite: [async ({}, use) => use(readState()), { scope: 'worker' }],

    validator: [
        async ({}, use) => {
            const known = JSON.parse(fs.readFileSync(env.knownMismatchesPath, 'utf8')) as KnownMismatch[];
            await use(new OpenApiValidator(env.openApiPath, known));
        },
        { scope: 'worker' },
    ],

    page: async ({ page }, use) => {
        await dismissPopups(page);
        await use(page);
    },

    /** A resource name with the run prefix. The setup sweep deletes such leftovers of earlier runs. */
    name: async ({ suite }, use) => use((label: string) => runName(suite, label)),

    api: async ({ playwright, suite, validator }, use, testInfo) => {
        const contexts: APIRequestContext[] = [];
        const onGap = (message: string) => {
            if (process.env.OPENAPI_STRICT === '1') {
                throw new Error(`OpenAPI gap: ${message}`);
            }
            if (!testInfo.annotations.some((annotation) => annotation.description === message)) {
                testInfo.annotations.push({ type: 'openapi-gap', description: message });
            }
        };
        const as = async (token: string | null) => {
            const context = await playwright.request.newContext({
                baseURL: `${env.baseURL}/api/v1/`,
                extraHTTPHeaders: { Accept: 'application/json', ...(token ? { Authorization: `Bearer ${token}` } : {}) },
            });
            contexts.push(context);
            return new ApiClient(context, validator, onGap);
        };

        await use({
            as,
            root: () => as(suite.tokens.root),
            withAbility: (ability) => {
                const token = suite.tokens.ability[ability];
                testInfo.skip(!token, `the instance does not offer the ${ability} permission`);
                return as(token!);
            },
        });

        await Promise.all(contexts.map((context) => context.dispose()));
    },

    newProject: async ({ api, name }, use) => {
        const root = await api.root();
        const created: string[] = [];
        await use(async (label) => {
            const projectName = name(label);
            const response = await root.post<{ uuid: string }>('projects', { data: { name: projectName } });
            expect(response.status, JSON.stringify(response.body)).toBe(201);
            created.push(response.body.uuid);
            return { uuid: response.body.uuid, name: projectName };
        });
        // A test can delete its project itself, so a 404 is fine here.
        for (const uuid of created) {
            expect([200, 404]).toContain((await root.delete(`projects/${uuid}`)).status);
        }
    },
});

export { expect };
