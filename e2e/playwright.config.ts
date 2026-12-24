import { defineConfig, devices } from '@playwright/test';
import { authFile, env } from './lib/env.js';

/**
 * Black-box suite: it uses only BASE_URL, the browser, and /api/v1, so it can run unchanged against another stack.
 *
 *   BASE_URL            the instance, for example http://localhost:8000
 *   ROOT_USER_EMAIL     the root user of the instance (the install option of the same name)
 *   ROOT_USER_PASSWORD
 *   OPENAPI_PATH        optional, default ../openapi.yaml
 *   OPENAPI_STRICT=1    optional, fail on paths and statuses that openapi.yaml does not document
 *   SSH_TARGET_HOST     optional, a server that the instance can reach over SSH, for the server journeys
 *   SSH_TARGET_PORT, SSH_TARGET_USER, SSH_TARGET_KEY_FILE
 *                       `./ssh-target.sh start <docker-network>` starts one and prints these values
 *
 * The setup project creates the tokens and the second team, and saves .auth/state.json and .auth/owner.json.
 * Run one suite at a time per instance: the setup sweep deletes every project, server, and private key whose
 * name starts with `e2e-`.
 */
export default defineConfig({
    testDir: '.',
    forbidOnly: !!process.env.CI,
    retries: process.env.CI ? 1 : 0,
    // Room for a wait on 429: the API allows 200 requests per minute for each user (fixtures.ts).
    timeout: 3 * 60_000,
    expect: { timeout: 10_000 },
    workers: process.env.CI ? 2 : undefined,
    reporter: process.env.CI ? [['blob'], ['github'], ['list']] : [['list'], ['html', { open: 'never' }]],
    use: {
        baseURL: env.baseURL,
        actionTimeout: 15_000,
        // UI_PARITY_NAVIGATION_TIMEOUT: more milliseconds, when parallel parity runs share one instance.
        navigationTimeout: Number(process.env.UI_PARITY_NAVIGATION_TIMEOUT ?? 30_000),
        trace: 'on-first-retry',
        screenshot: 'only-on-failure',
    },
    projects: [
        // Each project has its own testDir: a testMatch pattern sees the absolute path, and a checkout
        // path such as /work/coolify-api/ would then match the specs of another project.
        { name: 'setup', testDir: './setup', testMatch: /\.setup\.ts$/, teardown: 'cleanup', use: { ...devices['Desktop Chrome'] } },
        { name: 'cleanup', testDir: './setup', testMatch: /\.teardown\.ts$/ },
        { name: 'api', testDir: './api', testMatch: /\.spec\.ts$/, dependencies: ['setup'] },
        {
            name: 'ui',
            testDir: './ui',
            testMatch: /\.spec\.ts$/,
            dependencies: ['setup'],
            use: { ...devices['Desktop Chrome'], storageState: authFile('owner.json') },
        },
        // Livewire/Svelte parity screenshots: only with UI_PARITY=1 (scripts/ui-parity sets it), because they need
        // the VisualFixtureSeeder data. Their own login creates no tokens or teams.
        ...(process.env.UI_PARITY === '1'
            ? [
                  { name: 'visual-auth', testDir: './visual', testMatch: /auth\.setup\.ts$/, use: { ...devices['Desktop Chrome'] } },
                  {
                      name: 'visual',
                      testDir: './visual',
                      testMatch: /parity\.spec\.ts$/,
                      dependencies: ['visual-auth'],
                      snapshotPathTemplate: `{testDir}/output/.baseline/${process.env.VISUAL_ACTOR && process.env.VISUAL_ACTOR !== 'root' ? `${process.env.VISUAL_ACTOR}/` : ''}{arg}{ext}`,
                      use: { ...devices['Desktop Chrome'] },
                  },
              ]
            : []),
    ],
});
