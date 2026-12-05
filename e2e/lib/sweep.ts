import type { APIRequestContext } from '@playwright/test';
import { env } from './env.js';

/**
 * Deletes, through the API, the applications and then the projects whose name starts with `prefix`.
 * A project that still has resources cannot be deleted, so the applications go first.
 * Tests delete their own data. This sweep removes what a killed or failed run left behind.
 * Run only one suite at a time against one instance: the setup sweep removes every `e2e-` project.
 *
 * Teams and API tokens have no delete endpoint in /api/v1. The setup reuses one second team,
 * and its tokens expire after 7 days.
 */
export async function sweepProjects(request: APIRequestContext, rootToken: string, prefix: string): Promise<string[]> {
    const headers = { Authorization: `Bearer ${rootToken}`, Accept: 'application/json' };
    const failures = await sweepApplications(request, headers, prefix);
    const list = await request.get(`${env.baseURL}/api/v1/projects`, { headers });
    if (!list.ok()) {
        throw new Error(`GET /projects returned ${list.status()}: ${await list.text()}`);
    }
    for (const project of (await list.json()) as { uuid: string; name: string }[]) {
        if (!project.name.startsWith(prefix)) {
            continue;
        }
        const response = await request.delete(`${env.baseURL}/api/v1/projects/${project.uuid}`, { headers });
        if (!response.ok()) {
            failures.push(`${project.name}: ${response.status()} ${await response.text()}`);
        }
    }
    return failures;
}

async function sweepApplications(request: APIRequestContext, headers: Record<string, string>, prefix: string): Promise<string[]> {
    const list = await request.get(`${env.baseURL}/api/v1/applications`, { headers });
    if (!list.ok()) {
        throw new Error(`GET /applications returned ${list.status()}: ${await list.text()}`);
    }
    const failures: string[] = [];
    for (const application of (await list.json()) as { uuid: string; name: string }[]) {
        if (!application.name.startsWith(prefix)) {
            continue;
        }
        const response = await request.delete(`${env.baseURL}/api/v1/applications/${application.uuid}`, { headers });
        if (!response.ok()) {
            failures.push(`${application.name}: ${response.status()} ${await response.text()}`);
        }
    }
    return failures;
}
