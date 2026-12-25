// Real operations on the disposable VM, through public interfaces: node journeys.mjs <vm directory> <web port> <ssh port> [name...]
// Each journey creates what it needs, checks the result on the host, and deletes it again.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHmac, randomUUID } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';

const [, , dir, webPort, sshPort, ...selected] = process.argv;
const base = 'http://127.0.0.1:' + Number(webPort);
const data = JSON.parse(readFileSync(dir + '/data.json', 'utf8'));
const target = { project_uuid: data.project_uuid, environment_name: 'production', server_uuid: data.server_uuid };

function guest(script, input) {
    const run = spawnSync('ssh', ['-F', '/dev/null', '-i', dir + '/key', '-p', sshPort, '-o', 'BatchMode=yes', '-o', 'IdentitiesOnly=yes',
        '-o', 'UserKnownHostsFile=' + dir + '/hosts', 'root@127.0.0.1', script], { input, maxBuffer: 64 << 20 });
    assert.equal(run.status, 0, 'guest command failed: ' + run.stderr.toString().slice(0, 500));
    return run.stdout;
}

async function api(method, path, body, expected = [200, 201, 202]) {
    for (let attempt = 0; ; attempt++) {
        const form = body instanceof FormData;
        const response = await fetch(base + '/api/v1/' + path, {
            method, redirect: 'error', signal: AbortSignal.timeout(120000), body: form || body === undefined ? body : JSON.stringify(body),
            headers: { Authorization: 'Bearer ' + data.token, Accept: 'application/json', ...(form ? {} : { 'Content-Type': 'application/json' }) },
        });
        if (response.status === 429 && attempt < 3) {
            await delay(1000 * Math.max(1, Number(response.headers.get('retry-after'))));
            continue;
        }
        const text = await response.text();
        assert.ok(expected.includes(response.status), method + ' ' + path + ' returned ' + response.status + ' ' + text.slice(0, 500));
        return text && response.headers.get('content-type')?.includes('json') ? JSON.parse(text) : text;
    }
}

async function until(what, seconds, check) {
    for (const end = Date.now() + seconds * 1000; ;) {
        const value = await check();
        if (value) return value;
        if (Date.now() > end) throw Error('Timed out: ' + what);
        await delay(2000);
    }
}

async function deployed(id) {
    const { status } = await until('deployment ' + id, 300, async () => {
        const row = await api('GET', 'deployments/' + id);
        return ['finished', 'failed', 'cancelled-by-user'].includes(row.status) && row;
    });
    assert.equal(status, 'finished');
}

const remove = path => api('DELETE', path, undefined, [200, 404]);

const journeys = {
    async deployment() {
        const before = guest(`docker ps -q --no-trunc --filter name=${data.app}-`).toString();
        const { deployments } = await api('POST', 'deploy?uuid=' + data.app, {});
        await deployed(deployments[0].deployment_uuid);
        await until('one new Nginx container', 60, () => {
            const now = guest(`docker ps -q --no-trunc --filter name=${data.app}-`).toString();
            return now !== before && now.trim().split('\n').length === 1;
        });
        await until('running status', 90, async () => (await api('GET', 'applications/' + data.app)).status.startsWith('running'));
    },

    async service() {
        await api('POST', `services/${data.service}/start`, {});
        await until('service container', 120, () => guest(`docker ps -q --filter name=web-${data.service}`).toString().trim());
        await until('running status', 90, async () => (await api('GET', 'services/' + data.service)).status.startsWith('running'));
        await api('POST', `services/${data.service}/stop`, {});
        await until('stopped service', 120, () => !guest(`docker ps -q --filter name=web-${data.service}`).toString().trim());
    },

    // A database start, a backup, and its restore after the data was lost.
    async database() {
        const { uuid } = await api('POST', 'databases/postgresql', { ...target, name: 'journey-db', postgres_user: 'journey', postgres_db: 'journey' });
        const sql = text => guest(`docker exec -i ${uuid} psql -v ON_ERROR_STOP=1 -U journey -d journey -At`, text).toString().trim();
        try {
            await api('POST', `databases/${uuid}/start`, {});
            await until('healthy database', 240, async () => (await api('GET', 'databases/' + uuid)).status === 'running:healthy');
            const secret = randomUUID();
            sql(`CREATE TABLE journey(value text); INSERT INTO journey VALUES ('${secret}');`);
            const backup = await api('POST', `databases/${uuid}/backups`, { frequency: '0 4 * * *', enabled: false, backup_now: true });
            const execution = await until('backup', 240, async () => {
                const executions = await api('GET', `databases/${uuid}/backups/${backup.uuid}/executions`);
                return executions[0]?.status !== 'running' && executions[0];
            });
            assert.equal(execution.status, 'success', execution.message);
            assert.match(execution.filename, /^\/data\/coolify\/backups\/[\w./-]+$/);
            const file = guest('cat ' + execution.filename);
            assert.equal(file.length, Number(execution.size));
            sql('DROP TABLE journey;');
            const form = new FormData(), upload = randomUUID();
            form.set('upload_id', upload);
            form.set('file', new Blob([file]), 'journey.dmp');
            await api('POST', `databases/${uuid}/imports/uploads`, form);
            const started = await api('POST', `databases/${uuid}/imports`, { source: 'upload', upload_id: upload });
            const activity = started.activity_id ?? started.id;
            assert.ok(activity, 'the import has no activity');
            const result = await until('restore', 240, async () => {
                const row = await api('GET', `databases/${uuid}/imports/${activity}`);
                return !['queued', 'in_progress'].includes(row.status) && row;
            });
            assert.equal(result.status, 'finished', result.output);
            assert.equal(sql('SELECT value FROM journey'), secret);
        } finally {
            await remove('databases/' + uuid);
        }
        await until('deleted database', 180, () => !guest(`docker ps -aq --filter name=${uuid}`).toString().trim());
    },

    // Runs through the scheduler, at the start of a minute.
    async schedule() {
        const task = await api('POST', `applications/${data.app}/scheduled-tasks`, { name: 'journey', command: 'echo journey-$((6*7))', frequency: '* * * * *' });
        try {
            const execution = await until('scheduled task', 200, async () =>
                (await api('GET', `applications/${data.app}/scheduled-tasks/${task.uuid}/executions`)).find(row => row.status !== 'running'));
            assert.equal(execution.status, 'success', execution.message);
            assert.match(execution.message, /journey-42/);
        } finally {
            await remove(`applications/${data.app}/scheduled-tasks/${task.uuid}`);
        }
    },

    // A signed push of GitHub deploys the commit of a public repository.
    async webhook() {
        const secret = randomUUID();
        const { uuid } = await api('POST', 'applications/public', { ...target, name: 'journey-push', git_repository: 'https://github.com/coollabsio/coolify-examples',
            git_branch: 'main', build_pack: 'static', base_directory: '/static', ports_exposes: '80', autogenerate_domain: false });
        try {
            await api('PATCH', 'applications/' + uuid, { manual_webhook_secret_github: secret });
            const { sha } = await (await fetch('https://api.github.com/repos/coollabsio/coolify-examples/commits/main')).json();
            const push = async (key, commit) => {
                const body = JSON.stringify({ ref: 'refs/heads/main', after: commit, repository: { full_name: 'coollabsio/coolify-examples' }, commits: [{ added: [], removed: [], modified: ['static/index.html'] }], head_commit: { message: 'Journey' } });
                const response = await fetch(base + '/webhooks/source/github/events/manual', { method: 'POST', body, headers: { 'Content-Type': 'application/json',
                    'X-GitHub-Event': 'push', 'X-Hub-Signature-256': 'sha256=' + createHmac('sha256', key).update(body).digest('hex') } });
                return { status: response.status, body: await response.text() };
            };
            const list = async () => (await api('GET', `deployments/applications/${uuid}`)).deployments;
            const refused = await push('wrong', sha);
            assert.equal((await list()).length, 0, 'a wrong signature queued a deployment');
            assert.match(refused.body, /signature/i);
            const accepted = await push(secret, sha);
            assert.equal(accepted.status, 200, accepted.body);
            const [deployment] = await until('queued deployment', 60, async () => { const rows = await list(); return rows.length && rows; });
            assert.equal(deployment.commit, sha);
            assert.equal(Boolean(deployment.is_webhook), true);
            await deployed(deployment.deployment_uuid);
            const id = guest(`docker ps -q --filter name=${uuid}-`).toString().trim();
            assert.match(guest(`docker exec ${id} wget -qO- http://127.0.0.1/`).toString(), /<html/i);
        } finally {
            await remove('applications/' + uuid);
        }
    },

    async mcp() {
        await api('POST', 'mcp/enable', {});
        const call = async (method, params, token = data.token) => {
            const response = await fetch(base + '/mcp', { method: 'POST', body: JSON.stringify({ jsonrpc: '2.0', id: 1, method, params }),
                headers: { 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream', Authorization: 'Bearer ' + token } });
            return { status: response.status, body: await response.json().catch(() => ({})) };
        };
        assert.equal((await call('tools/list', {}, 'wrong')).status, 401);
        const hello = await call('initialize', { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'journey', version: '1' } });
        assert.equal(hello.status, 200, JSON.stringify(hello.body));
        const { body: { result: { tools } } } = await call('tools/list', { per_page: 100 });
        assert.ok(tools.some(tool => tool.name === 'list_projects'), tools.map(tool => tool.name).join());
        const { body } = await call('tools/call', { name: 'list_projects', arguments: {} });
        assert.ok(!body.result?.isError, JSON.stringify(body).slice(0, 500));
        assert.ok(JSON.stringify(body.result).includes(data.project_uuid));
    },

    // Another writer reads each change back in "verify" after a change of the runtime.
    async writes() {
        const { uuid } = await api('POST', 'projects', { name: 'Journey ' + randomUUID().slice(0, 8), description: 'Created' });
        try {
            await api('PATCH', 'projects/' + uuid, { description: 'Changed to Größe & "Name" = 2' });
            assert.equal((await api('GET', 'projects/' + uuid)).description, 'Changed to Größe & "Name" = 2');
            await api('POST', `projects/${uuid}/environments`, { name: 'staging' });
            assert.deepEqual((await api('GET', `projects/${uuid}/environments`)).map(row => row.name).sort(), ['production', 'staging']);
        } finally {
            await remove('projects/' + uuid);
        }
    },
};

// "queue" leaves work in the queues, and "queued" checks it after the container was replaced: the stop of a database (an
// action; a start does not survive a restart of Coolify), a Docker cleanup, and with PHP also two encrypted webhook messages, one of them delayed.
const waiting = {
    async queue() {
        const php = !guest('docker exec coolify php -v').toString().includes('without PHP');
        await api('POST', `databases/${data.database}/start`, {});
        await until('started database', 240, async () => (await api('GET', 'databases/' + data.database)).status === 'running:healthy');
        guest('docker exec coolify php artisan horizon:pause');
        await until('paused worker', 60, () => /paused/i.test(guest('docker exec coolify php artisan horizon:status || true').toString()));
        const before = Number(guest('docker exec coolify-db psql -U coolify -d coolify -Atc "SELECT count(*) FROM docker_cleanup_executions"'));
        await api('POST', `databases/${data.database}/stop`, {});
        await api('POST', `servers/${data.server_uuid}/docker-cleanup/run`, {});
        if (php) {
            const gateway = guest(`docker network inspect -f '{{(index .IPAM.Config 0).Gateway}}' coolify`).toString().trim();
            guest(`cat >/root/journey-sink.py <<'PY'
import http.server
class Sink(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        open('/root/journey-sink.log', 'ab').write(self.rfile.read(int(self.headers['Content-Length'])) + b'\\n')
        self.send_response(200); self.end_headers()
    def log_message(self, *_): pass
http.server.ThreadingHTTPServer(('${gateway}', 9098), Sink).serve_forever()
PY
rm -f /root/journey-sink.log; systemctl stop journey-sink 2>/dev/null; systemd-run -q --collect --unit journey-sink python3 /root/journey-sink.py`);
            guest('docker exec -i -u www-data coolify php', `<?php
require 'vendor/autoload.php';
(require 'bootstrap/app.php')->make(Illuminate\\Contracts\\Console\\Kernel::class)->bootstrap();
instanceSettings()->forceFill(['webhook_allowed_internal_hosts' => ['${gateway}']])->save();
App\\Jobs\\SendWebhookJob::dispatch(['journey' => 'ready'], 'http://${gateway}:9098/');
App\\Jobs\\SendWebhookJob::dispatch(['journey' => 'delayed'], 'http://${gateway}:9098/')->delay(120);`);
        }
        guest(`echo '${before} ${php}' >/root/journey-queue`);
    },
    async queued() {
        const [before, php] = guest('cat /root/journey-queue').toString().trim().split(' ');
        await until('stopped database', 120, () => !guest(`docker ps -q --filter name=${data.database}`).toString().trim());
        await until('Docker cleanup', 240, () => Number(guest(`docker exec coolify-db psql -U coolify -d coolify -Atc "SELECT count(*) FROM docker_cleanup_executions WHERE status='success'"`)) > Number(before));
        if (php === 'true') {
            await until('two webhook messages', 240, () => guest('cat /root/journey-sink.log 2>/dev/null || true').toString().trim().split('\n').length === 2);
            assert.deepEqual(guest('sort /root/journey-sink.log').toString().trim().split('\n').map(line => JSON.parse(line).journey), ['delayed', 'ready']);
            guest('systemctl stop journey-sink');
        }
    },
};

let failed = false;
for (const [name, run] of Object.entries(selected.length ? { ...journeys, ...waiting } : journeys)) {
    if (selected.length && !selected.includes(name)) continue;
    const begin = Date.now();
    try {
        await run();
        console.log(`journey ${name}: passed in ${Math.round((Date.now() - begin) / 1000)} s`);
    } catch (error) {
        failed = true;
        console.error(`journey ${name}: FAILED ${error.message}`);
    }
}
process.exitCode = failed ? 1 : 0;
