import { expect, test as teardown } from '@playwright/test';
import { NAME_PREFIX } from '../lib/env.js';
import { hasState, readState } from '../lib/state.js';
import { sweepProjects } from '../lib/sweep.js';

teardown('delete the projects of this run', async ({ request }) => {
    teardown.skip(!hasState(), 'the setup did not finish');
    const state = readState();
    const failures = await sweepProjects(request, state.tokens.root, `${NAME_PREFIX}${state.runId}-`);
    expect(failures).toEqual([]);
});
