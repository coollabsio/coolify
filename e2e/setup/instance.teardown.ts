import { expect, test as teardown } from '@playwright/test';
import { NAME_PREFIX } from '../lib/env.js';
import { hasState, readState } from '../lib/state.js';
import { sweepProjects, sweepServers } from '../lib/sweep.js';

teardown('delete the projects, servers, and keys of this run', async ({ request }) => {
    teardown.skip(!hasState(), 'the setup did not finish');
    const state = readState();
    const prefix = `${NAME_PREFIX}${state.runId}-`;
    expect(await sweepProjects(request, state.tokens.root, prefix)).toEqual([]);
    expect(await sweepServers(request, state.tokens.root, prefix)).toEqual([]);
});
