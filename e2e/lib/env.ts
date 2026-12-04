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

/** Every name that the suite creates starts with this, so the sweep finds leftovers of earlier runs. */
export const NAME_PREFIX = 'e2e-';

export const authFile = (name: string) => path.join(env.authDir, name);
