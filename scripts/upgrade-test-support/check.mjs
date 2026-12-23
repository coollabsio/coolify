import assert from 'node:assert/strict';
import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { setTimeout as delay } from 'node:timers/promises';

const { chromium } = createRequire(new URL('../../e2e/package.json', import.meta.url))('playwright');
const [, , mode, dir, port] = process.argv;
const baseURL = 'http://127.0.0.1:' + Number(port);
const file = dir + '/data.json';
const data = JSON.parse(readFileSync(file, 'utf8'));
const save = () => writeFileSync(file, JSON.stringify(data), { mode: 0o600 });

async function api(path, body) {
    const response = await fetch(baseURL + '/api/v1/' + path, {
        method: body ? 'POST' : 'GET',
        headers: { Authorization: 'Bearer ' + data.token, 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify(body), redirect: 'error', signal: AbortSignal.timeout(30000),
    });
    if (!response.ok) {
        const error = await response.json().catch(() => ({}));
        throw Error(path + ' returned ' + response.status + ' ' + Object.keys(error.errors ?? {}).join(', '));
    }
    return response.json();
}

async function deploy() {
    const result = await api('deploy?uuid=' + data.app, {});
    const id = result.deployments[0].deployment_uuid;
    assert.ok(id);
    for (let i = 0; i < 90; i++) {
        const { status } = await api('deployments/' + id);
        if (status === 'finished') return id;
        if (['failed', 'cancelled-by-user'].includes(status)) throw Error('Deployment ' + id + ' ' + status);
        await delay(3000);
    }
    throw Error('Deployment timed out');
}

async function seed() {
    const target = { project_uuid: data.project_uuid, environment_name: 'production', server_uuid: data.server_uuid };
    async function create(key, path, body) {
        if (data[key]) return;
        const result = await api(path, body);
        assert.ok(result.uuid, path + ' did not return a UUID');
        data[key] = result.uuid;
        save();
    }
    await create('app', 'applications/dockerimage', { ...target, name: 'upgrade-web', docker_registry_image_name: 'nginx',
        docker_registry_image_tag: 'alpine', ports_exposes: '80' });
    await create('env', 'applications/' + data.app + '/envs', { key: 'UPGRADE_PROBE', value: 'retained' });
    const compose = 'services:\n  web:\n    image: nginx:alpine\n    volumes:\n      - contents:/usr/share/nginx/html\n';
    await create('service', 'services', { ...target, name: 'upgrade-compose', docker_compose_raw: Buffer.from(compose).toString('base64') });
    await create('database', 'databases/postgresql', { ...target, name: 'upgrade-db' });
    if (!data.schedule) {
        await api('databases/' + data.database + '/backups', { frequency: '0 3 * * *', enabled: false });
        data.schedule = true;
        save();
    }
    if (!data.deployment) {
        data.deployment = await deploy();
        save();
    }
}

async function verify() {
    assert.equal((await api('projects/' + data.project_uuid)).name, 'Upgrade fixture');
    assert.equal((await api('applications/' + data.app)).name, 'upgrade-web');
    assert.equal((await api('services/' + data.service)).name, 'upgrade-compose');
    assert.equal((await api('databases/' + data.database)).name, 'upgrade-db');
    const schedules = await api('databases/' + data.database + '/backups');
    assert.ok(schedules.some(row => row.frequency === '0 3 * * *'));
    const env = await api('applications/' + data.app + '/envs');
    assert.ok(env.some(row => row.key === 'UPGRADE_PROBE' && row.value === 'retained'));
    assert.equal((await api('deployments/' + data.deployment)).status, 'finished');
    console.log('Original API token, project, application, service, database, schedule, environment and deployment verified');
    const browser = await chromium.launch();
    try {
        const page = await browser.newPage({ baseURL });
        page.setDefaultTimeout(15000);
        await page.goto('/login');
        await page.locator('input[name=email]').fill(data.email);
        await page.locator('input[name=password]').fill(data.password);
        await page.getByRole('button', { name: 'Login', exact: true }).click();
        await page.waitForURL(url => url.pathname !== '/login');
        for (const ui of ['verify', 'restart'].includes(mode) ? ['livewire', 'svelte', 'livewire'] : ['livewire']) {
            const response = await page.goto('/projects?ui=' + ui);
            assert.equal(response.status(), 200);
            await page.getByRole('main').getByText('Upgrade fixture', { exact: true }).first().waitFor();
            assert.equal(await page.locator('[data-page]').count() > 0, ui === 'svelte');
            if (ui === 'svelte' && existsSync(dir + '/mixed')) {
                assert.equal(response.headers()['x-coolify-project-summary'], 'go');
                const initial = await page.locator('script[data-page]').evaluate(el => JSON.parse(el.textContent));
                const navigation = await page.request.get('/projects', {
                    headers: { 'X-Inertia': 'true', 'X-Inertia-Version': initial.version ?? '' },
                });
                assert.equal(navigation.status(), 200);
                assert.equal(navigation.headers()['x-coolify-project-summary'], 'go');
                const next = await navigation.json();
                assert.equal(next.component, 'Project/Index');
                assert.deepEqual(next.props.projects, initial.props.projects);
                const project = next.props.projects.find(item => item.uuid === data.project_uuid);
                assert.ok(project?.resourceCount >= 3, 'Missing application, service or database in Go summary');
                console.log('Go summaries verified on initial and Inertia requests');
            }
            console.log('Project visible in ' + ui);
        }
    } finally {
        await browser.close();
    }
}

if (mode === 'seed') await seed();
await verify();
if (mode === 'verify') {
    await deploy();
    console.log('Redeployment passed');
}
