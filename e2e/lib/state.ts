import fs from 'node:fs';
import { authFile, env, NAME_PREFIX } from './env.js';

export const ABILITIES = ['read', 'read:sensitive', 'write', 'delete', 'deploy', 'terminal'] as const;
export type Ability = (typeof ABILITIES)[number];

/** What the setup project creates. Tests read it, and never create tokens or teams themselves. */
export type SuiteState = {
    runId: string;
    tokens: {
        root: string;
        /** One token for each ability that the instance offers. */
        ability: Partial<Record<Ability, string>>;
        /** A read token that can use only `scopedProject`. */
        projectScoped: string;
        /** A root token of the second team. */
        otherTeamRoot: string;
    };
    scopedProject: { uuid: string; name: string };
    otherTeam: { id: number; name: string };
};

const stateFile = authFile('state.json');

/** Removes the state of an earlier run, so a failed setup leaves no stale tokens for the tests. */
export function clearState(): void {
    fs.rmSync(stateFile, { force: true });
}

export function writeState(state: SuiteState): void {
    fs.mkdirSync(env.authDir, { recursive: true });
    fs.writeFileSync(stateFile, JSON.stringify(state, null, 2), { mode: 0o600 });
}

export const hasState = () => fs.existsSync(stateFile);

export function readState(): SuiteState {
    if (!fs.existsSync(stateFile)) {
        throw new Error(`${stateFile} is missing. Run the setup project first (it runs as a dependency of "api" and "ui").`);
    }
    return JSON.parse(fs.readFileSync(stateFile, 'utf8')) as SuiteState;
}

/** A name unique to this run, for example `e2e-m3x9k2-servers-list`. */
export function runName(state: Pick<SuiteState, 'runId'>, label: string): string {
    return `${NAME_PREFIX}${state.runId}-${label}`;
}

export function newRunId(): string {
    return `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
}
