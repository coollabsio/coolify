// Load test of one runtime on the disposable VM: node bench.mjs <vm directory> <web port> <ssh port> <php|go> <round>
// Prints CSV rows. Every response must have the right status and content, or the run stops.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { Agent, request } from 'node:http';
import { createRequire } from 'node:module';

const { chromium } = createRequire(new URL('../../e2e/package.json', import.meta.url))('playwright');
const [, , dir, webPort, sshPort, runtime, round] = process.argv;
const port = Number(webPort), data = JSON.parse(readFileSync(dir + '/data.json', 'utf8'));
const agent = new Agent({ keepAlive: true, maxSockets: 64 });
const bearer = { Authorization: 'Bearer ' + data.token, Accept: 'application/json', 'Content-Type': 'application/json' };

function guest(script) {
    const run = spawnSync('ssh', ['-F', '/dev/null', '-i', dir + '/key', '-p', sshPort, '-o', 'BatchMode=yes', '-o', 'IdentitiesOnly=yes',
        '-o', 'UserKnownHostsFile=' + dir + '/hosts', 'root@127.0.0.1', script]);
    assert.equal(run.status, 0, run.stderr.toString().slice(0, 500));
    return run.stdout.toString();
}

function send(method, path, headers, body) {
    return new Promise((resolve, reject) => {
        const call = request({ host: '127.0.0.1', port, method, path, headers: { ...headers, ...(body ? { 'Content-Length': Buffer.byteLength(body) } : {}) }, agent, timeout: 60000 }, response => {
            const parts = [];
            response.on('data', part => parts.push(part)).on('end', () => resolve({ status: response.statusCode, body: Buffer.concat(parts).toString() })).on('error', reject);
        });
        call.on('timeout', () => call.destroy(Error('timeout'))).on('error', reject).end(body);
    });
}

// Anonymous and shared memory (with OPcache) of the container, and CPU time of the container and of the whole guest.
const memory = () => Number(guest(`docker exec coolify awk '$1=="anon"||$1=="shmem"{s+=$2} END{printf "%d", s/1048576}' /sys/fs/cgroup/memory.stat`));
const cpu = () => {
    const [app, busy] = guest(`docker exec coolify awk '$1=="usage_usec"{print $2}' /sys/fs/cgroup/cpu.stat; awk '$1=="cpu"{print ($2+$3+$4+$7+$8)*10000}' /proc/stat`).trim().split('\n').map(Number);
    return { app, busy };
};

async function load(clients, seconds, work) {
    const samples = [], begin = performance.now();
    await Promise.all(Array.from({ length: clients }, async (_, client) => {
        for (let turn = 0; performance.now() - begin < seconds * 1000; turn++) {
            const before = performance.now();
            await work(client, turn);
            samples.push(performance.now() - before);
        }
    }));
    return { samples: samples.sort((a, b) => a - b), elapsed: (performance.now() - begin) / 1000 };
}

const idle = memory();
console.error(`${runtime} round ${round}: idle ${idle} MiB\n` + guest(`docker exec coolify ps -eo rss,args | awk 'NR>1{n=$2; if($0~/horizon/)n="horizon"; else if($0~/php-fpm/)n="php-fpm"; else if($0~/reverb/)n="reverb"; else if($0~/coolify-go/)n=$2; else if($0~/schedule/)n="schedule"; else if($0~/node/)n="node"; r[n]+=$1} END{for(n in r) if(r[n]>8000) printf "  rss %d MiB %s\\n", r[n]/1024, n}'`));

const browser = await chromium.launch();
const page = await (await browser.newContext({ baseURL: 'http://127.0.0.1:' + port })).newPage();
await page.goto('/login');
await page.locator('input[name="email"]').fill(data.email);
await page.locator('input[name="password"]').fill(data.password);
await page.locator('button[type="submit"]').first().click();
await page.waitForURL(url => !url.pathname.startsWith('/login'));
await page.goto('/projects?ui=svelte');
const cookie = (await page.context().cookies()).map(({ name, value }) => name + '=' + value).join('; ');
await browser.close();

const projects = [];
for (let i = 0; i < 100; i++) {
    const { status, body } = await send('POST', '/api/v1/projects', bearer, JSON.stringify({ name: 'bench-' + i }));
    assert.equal(status, 201, body);
    projects.push(JSON.parse(body).uuid);
}
const last = [];
const workloads = {
    async static() {
        assert.equal((await send('GET', '/robots.txt', {})).status, 200);
    },
    async projects() {
        const { status, body } = await send('GET', '/api/v1/projects', bearer);
        assert.equal(status, 200, body.slice(0, 300));
        assert.ok(JSON.parse(body).length > 100);
    },
    async page() {
        const { status, body } = await send('GET', '/projects', { Cookie: cookie, Accept: 'text/html' });
        assert.equal(status, 200, body.slice(0, 300));
        assert.ok(body.includes('data-page') && body.includes(projects[0]) && body.includes(projects[99]), 'the page has no project list');
    },
    async write(client, turn) {
        const name = `bench-${client}-${turn}`;
        const { status, body } = await send('PATCH', '/api/v1/projects/' + projects[client], bearer, JSON.stringify({ name }));
        assert.equal(status, 201, body.slice(0, 300));
        last[client] = name;
    },
};
try {
    for (const [name, work] of Object.entries(workloads)) {
        for (const clients of [1, 8]) {
            await load(clients, 4, work);
            const before = cpu();
            const { samples, elapsed } = await load(clients, 10, work);
            const after = cpu();
            console.log([round, runtime, name, clients, samples.length, (samples.length / elapsed).toFixed(1), samples[Math.ceil(samples.length / 2) - 1].toFixed(1),
                samples[Math.ceil(samples.length * .95) - 1].toFixed(1), ((after.app - before.app) / elapsed / 1e4).toFixed(0), ((after.busy - before.busy) / elapsed / 1e4).toFixed(0), idle, memory()].join());
            if (name === 'write') {
                for (let client = 0; client < clients; client++) {
                    assert.equal(JSON.parse((await send('GET', '/api/v1/projects/' + projects[client], bearer)).body).name, last[client]);
                }
            }
        }
    }
} finally {
    for (const uuid of projects) await send('DELETE', '/api/v1/projects/' + uuid, bearer);
    agent.destroy();
}
