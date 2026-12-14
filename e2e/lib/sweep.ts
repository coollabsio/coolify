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

/**
 * Deletes, through the API, the servers and then the private keys whose name starts with `prefix`.
 * A server blocks a new server with the same host and port, and a key blocks a new key with the same
 * fingerprint, so a killed run must not leave them behind.
 */
export async function sweepServers(request: APIRequestContext, rootToken: string, prefix: string): Promise<string[]> {
    const headers = { Authorization: `Bearer ${rootToken}`, Accept: 'application/json' };
    const failures: string[] = [];
    // Servers first: a key that a server uses cannot be deleted.
    for (const path of ['servers', 'security/keys']) {
        const response = await request.get(`${env.baseURL}/api/v1/${path}`, { headers });
        if (!response.ok()) {
            throw new Error(`GET /${path} returned ${response.status()}: ${await response.text()}`);
        }
        for (const record of (await response.json()) as { uuid: string; name: string }[]) {
            if (!record.name.startsWith(prefix)) {
                continue;
            }
            const deleted = await request.delete(`${env.baseURL}/api/v1/${path}/${record.uuid}`, { headers });
            if (!deleted.ok()) {
                failures.push(`${record.name}: ${deleted.status()} ${await deleted.text()}`);
            }
        }
    }
    return failures;
}
