// Load test of one runtime on the disposable VM: node bench.mjs <vm directory> <web port> <ssh port> <php|go> <round>
// Prints CSV rows. Every response must have the right status and content, or the run stops.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { Agent, request } from 'node:http';
import { createRequire } from 'node:module';
import { setTimeout as delay } from 'node:timers/promises';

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

const container = guest(`docker inspect -f '{{.Id}}' coolify`).trim();
const cgroup = `/sys/fs/cgroup/system.slice/docker-${container}.scope`;
// Anonymous and shared memory (with OPcache) of the container, and CPU seconds of the container, of the whole guest and
// of this load generator. The files are read outside the container, so that a reading costs the container nothing.
const memory = () => Number(guest(`awk '$1=="anon"||$1=="shmem"{s+=$2} END{printf "%d", s/1048576}' ${cgroup}/memory.stat`));
const cpu = () => {
    const [app, busy] = guest(`awk '$1=="usage_usec"{printf "%.3f\\n", $2/1e6}' ${cgroup}/cpu.stat; awk '$1=="cpu"{printf "%.2f\\n", ($2+$3+$4+$7+$8)/100}' /proc/stat`).trim().split('\n').map(Number);
    const own = process.cpuUsage();
    return { at: performance.now() / 1000, app, busy, client: (own.user + own.system) / 1e6 };
};
const used = (before, after) => ['app', 'busy', 'client'].map(key => ((after[key] - before[key]) / (after.at - before.at) * 100).toFixed(1));
const row = (workload, clients, count, rate, p50, p95, before, after) =>
    console.log([round, runtime, workload, clients, count, rate, p50, p95, ...used(before, after), (1000 * (after.app - before.app) / (count || 1)).toFixed(1), memory()].join());

// Puts the jobs in the queue while the workers wait for the end of the maintenance mode, then measures until all are done.
// "times" gives the finish times in seconds. The rate counts the middle 80% of them, because the workers wake up at
// different moments.
async function jobs(name, script, count, times) {
    const release = guest(`docker exec -i -u www-data -e RUNTIME=${runtime} coolify php <<'PHP'\n${script}\nPHP`).trim();
    const [key, database] = release.split(' ');
    assert.ok(key && database, release);
    const before = cpu();
    guest(`. /data/coolify/source/.env; docker exec -e REDISCLI_AUTH="$REDIS_PASSWORD" coolify-redis redis-cli -n ${database} del '${key}' | grep -x 1`);
    let done = [];
    for (const end = Date.now() + 240000; done.length < count; await delay(200)) {
        done = times();
        assert.ok(Date.now() < end, `${name}: ${done.length} of ${count} jobs ended`);
    }
    const after = cpu();
    assert.equal(done.length, count);
    done.sort((a, b) => a - b);
    const from = Math.floor(count * .1), to = Math.floor(count * .9);
    row(name, 0, count, ((to - from) / (done[to] - done[from])).toFixed(1), '', '', before, after);
}

// Both queues get the same jobs from PHP. The Go worker reads the format of redisqueue in Laravel Go.
const enqueue = body => `<?php
require 'vendor/autoload.php';
(require 'bootstrap/app.php')->make(Illuminate\\Contracts\\Console\\Kernel::class)->bootstrap();
$go = getenv('RUNTIME') === 'go';
Artisan::call('down');
$push = function (string $class, array $arguments) {
    $id = (string) Str::uuid();
    $payload = json_encode(['class' => $class, 'args' => Crypt::encryptString(json_encode($arguments)), 'id' => $id, 'created_at' => time()]);
    $queue = 'queues:{go-queues:'.config('database.redis.options.prefix').'inbox}';
    $redis = Illuminate\\Support\\Facades\\Redis::connection('default')->client();
    $redis->rawCommand('HSET', $queue.':payloads', $id, $payload);
    $redis->rawCommand('RPUSH', $queue, $id);
};
${body}
echo config('database.redis.options.prefix').config('cache.prefix').'illuminate:foundation:down', ' ', config('database.redis.cache.database');`;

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

// A new container still starts its services and runs the schedule for the first time.
await delay(30000);
const quiet = cpu();
await delay(60000);
row('idle', 0, '', '', '', '', quiet, cpu());
console.error(guest(`docker exec coolify ps -eo rss,args | awk 'NR>1{n=$2; if($0~/horizon/)n="horizon"; else if($0~/php-fpm/)n="php-fpm"; else if($0~/reverb/)n="reverb"; else if($0~/schedule/)n="schedule"; r[n]+=$1} END{for(n in r) if(r[n]>8000) printf "%s round %s rss %d MiB %s\\n", "${runtime}", "${round}", r[n]/1024, n}'`));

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

const projects = [], tasks = [];
for (let i = 0; i < 100; i++) {
    const { status, body } = await send('POST', '/api/v1/projects', bearer, JSON.stringify({ name: 'bench-' + i }));
    assert.equal(status, 201, body);
    projects.push(JSON.parse(body).uuid);
}
const environment = JSON.parse((await send('GET', `/api/v1/projects/${data.project_uuid}/environments`, bearer)).body).find(({ name }) => name === 'production');
const applicationPage = `/project/${data.project_uuid}/environment/${environment.uuid}/application/${data.app}`;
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
    async application() {
        const { status, body } = await send('GET', '/api/v1/applications/' + data.app, bearer);
        assert.equal(status, 200, body.slice(0, 300));
        assert.equal(JSON.parse(body).uuid, data.app);
    },
    async page() {
        const { status, body } = await send('GET', '/projects', { Cookie: cookie, Accept: 'text/html' });
        assert.equal(status, 200, body.slice(0, 300));
        assert.ok(body.includes('data-page') && body.includes(projects[0]) && body.includes(projects[99]), 'the page has no project list');
    },
    async apppage() {
        const { status, body } = await send('GET', applicationPage, { Cookie: cookie, Accept: 'text/html' });
        assert.equal(status, 200, body.slice(0, 300));
        assert.ok(body.includes('data-page') && body.includes(data.app), 'the page has no application');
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
            await load(clients, 3, work);
            const before = cpu();
            const { samples, elapsed } = await load(clients, 8, work);
            const after = cpu(), at = share => samples[Math.ceil(samples.length * share) - 1].toFixed(1);
            row(name, clients, samples.length, (samples.length / elapsed).toFixed(1), at(.5), at(.95), before, after);
            if (name === 'write') {
                for (let client = 0; client < clients; client++) {
                    assert.equal(JSON.parse((await send('GET', '/api/v1/projects/' + projects[client], bearer)).body).name, last[client]);
                }
            }
        }
    }

    const gateway = guest(`docker network inspect -f '{{(index .IPAM.Config 0).Gateway}}' coolify`).trim();
    guest(`cat >/root/bench-sink.py <<'PY'
import http.server, json, socketserver, time
seen = {}
class Sink(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def reply(self, body):
        self.send_response(200); self.send_header('Content-Length', str(len(body))); self.end_headers(); self.wfile.write(body)
    def do_POST(self):
        seen[json.loads(self.rfile.read(int(self.headers['Content-Length'])))['id']] = time.time(); self.reply(b'ok')
    def do_GET(self):
        self.reply(json.dumps(list(seen.values())).encode())
    def log_message(self, *_): pass
class Server(http.server.ThreadingHTTPServer):
    request_queue_size = 256
Server(('${gateway}', 9099), Sink).serve_forever()
PY
systemctl stop bench-sink 2>/dev/null; systemd-run -q --collect --unit bench-sink python3 /root/bench-sink.py; curl -fsS --retry 20 --retry-connrefused --retry-delay 1 http://${gateway}:9099/ >/dev/null`);
    await jobs('webhookjob', enqueue(`
instanceSettings()->forceFill(['webhook_allowed_internal_hosts' => ['${gateway}']])->save();
for ($i = 0; $i < 2000; $i++) {
    $arguments = ['payload' => ['id' => $i, 'text' => str_repeat('x', 200)], 'webhookUrl' => 'http://${gateway}:9099/'];
    $go ? $push(App\\Jobs\\SendWebhookJob::class, $arguments) : App\\Jobs\\SendWebhookJob::dispatch(...$arguments);
}`), 2000, () => JSON.parse(guest(`curl -fsS http://${gateway}:9099/`)));

    for (let i = 0; i < 80; i++) {
        const { status, body } = await send('POST', `/api/v1/applications/${data.app}/scheduled-tasks`, bearer,
            JSON.stringify({ name: 'bench-' + i, command: 'cat /proc/uptime', frequency: '0 4 1 1 *', enabled: false }));
        assert.equal(status, 201, body);
        tasks.push(JSON.parse(body).uuid);
    }
    const sql = text => guest(`docker exec coolify-db psql -U coolify -d coolify -Atc "${text}"`).trim().split('\n').filter(Boolean);
    await jobs('taskjob', enqueue(`
foreach (App\\Models\\ScheduledTask::where('name', 'like', 'bench-%')->get() as $task) {
    $go ? $push(App\\Jobs\\ScheduledTaskJob::class, ['task' => ['model' => 'ScheduledTask', 'id' => $task->id]]) : App\\Jobs\\ScheduledTaskJob::dispatch($task);
}`), 80, () => sql("SELECT status, split_part(message, ' ', 1) FROM scheduled_task_executions JOIN scheduled_tasks t ON t.id = scheduled_task_id WHERE t.name LIKE 'bench-%' AND status <> 'running'").map(line => {
        const [status, uptime] = line.split('|');
        assert.equal(status, 'success');
        assert.ok(Number(uptime) > 0, line);
        return Number(uptime);
    }));

    // From the request to the finished deployment of Nginx, which waits mostly for Docker.
    const before = cpu(), begin = performance.now();
    const { deployments: [{ deployment_uuid: deployment }] } = JSON.parse((await send('POST', '/api/v1/deploy?uuid=' + data.app, bearer)).body);
    for (let state = 'queued'; state !== 'finished'; await delay(100)) {
        state = JSON.parse((await send('GET', '/api/v1/deployments/' + deployment, bearer)).body).status;
        assert.ok(['queued', 'in_progress', 'finished'].includes(state), state);
        assert.ok(performance.now() - begin < 240000, 'the deployment did not end');
    }
    const elapsed = performance.now() - begin;
    row('deployment', 1, 1, '', elapsed.toFixed(0), '', before, cpu());
} finally {
    guest('systemctl stop bench-sink 2>/dev/null; docker exec coolify php artisan up');
    for (const uuid of tasks) await send('DELETE', `/api/v1/applications/${data.app}/scheduled-tasks/${uuid}`, bearer);
    for (const uuid of projects) await send('DELETE', '/api/v1/projects/' + uuid, bearer);
    agent.destroy();
}
