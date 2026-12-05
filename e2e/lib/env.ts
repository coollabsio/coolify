import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));

function required(name: string): string {
    const value = process.env[name];
    if (!value) {
        throw new Error(`Set ${name}. See the header of e2e/playwright.config.ts.`);
    }
    return value;
}

export const env = {
    baseURL: (process.env.BASE_URL ?? 'http://localhost:8000').replace(/\/$/, ''),
    rootEmail: () => required('ROOT_USER_EMAIL'),
    rootPassword: () => required('ROOT_USER_PASSWORD'),
    /** The team of the root user on a fresh install. */
    rootTeamName: process.env.ROOT_TEAM_NAME ?? 'Root Team',
    /** The spec that every API response is checked against. Another stack keeps the same file. */
    openApiPath: process.env.OPENAPI_PATH ?? path.join(root, '..', 'openapi.yaml'),
    knownMismatchesPath: path.join(root, 'openapi-known-mismatches.json'),
    authDir: path.join(root, '.auth'),
};

export type SshTarget = { host: string; port: number; user: string; privateKey: string };

/**
 * A server that the instance can reach over SSH, with Docker or without (Coolify installs it).
 * `e2e/ssh-target.sh start <network>` starts one and prints these variables. Without SSH_TARGET_HOST,
 * the journeys that need a server skip.
 */
export function sshTarget(): SshTarget | null {
    const host = process.env.SSH_TARGET_HOST;
    if (!host) {
        return null;
    }
    return {
        host,
        port: Number(process.env.SSH_TARGET_PORT ?? 22),
        user: process.env.SSH_TARGET_USER ?? 'root',
        privateKey: fs.readFileSync(required('SSH_TARGET_KEY_FILE'), 'utf8'),
    };
}

/** Every name that the suite creates starts with this, so the sweep finds leftovers of earlier runs. */
export const NAME_PREFIX = 'e2e-';

export const authFile = (name: string) => path.join(env.authDir, name);
