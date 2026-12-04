import type { APIRequestContext } from '@playwright/test';
import { env } from './env.js';

/**
 * Deletes, through the API, the projects whose name starts with `prefix`.
 * Tests delete their own data. This sweep removes what a killed or failed run left behind.
 * Run only one suite at a time against one instance: the setup sweep removes every `e2e-` project.
 *
 * Teams and API tokens have no delete endpoint in /api/v1. The setup reuses one second team,
 * and its tokens expire after 7 days.
 */
export async function sweepProjects(request: APIRequestContext, rootToken: string, prefix: string): Promise<string[]> {
    const headers = { Authorization: `Bearer ${rootToken}`, Accept: 'application/json' };
    const list = await request.get(`${env.baseURL}/api/v1/projects`, { headers });
    if (!list.ok()) {
        throw new Error(`GET /projects returned ${list.status()}: ${await list.text()}`);
    }
    const failures: string[] = [];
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
