// Drives a terminal server and stands in for Coolify: node session.mjs <server URL> <port of Coolify> <HOME of the server>
// Prints what the page and Coolify got. testdata/bin/ssh must be the ssh of the server.
import http from 'node:http';
import { existsSync, readFileSync, rmSync } from 'node:fs';

const server = new URL(process.argv[2]);
const [coolifyPort, home] = [Number(process.argv[3]), process.argv[4]];
const result = {};
const token = (letter) => letter.repeat(64);
const until = async (what, check) => {
    for (const end = Date.now() + 15_000; Date.now() < end; await new Promise((resolve) => setTimeout(resolve, 10))) {
        const value = check();
        if (value) return value;
    }
    throw new Error('Timed out: ' + what);
};

const options = '-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o PasswordAuthentication=no -o ConnectTimeout=10 -o ServerAliveInterval=20 -F /dev/null -o IdentitiesOnly=yes -o ClearAllForwardings=yes -o ForwardAgent=no -o RequestTTY=no -o LogLevel=ERROR';
const ssh = (remote, { extra = '', target = "'root'@'10.0.0.5'" } = {}) =>
    `timeout 3600 ssh -i '/var/www/html/storage/app/ssh/keys/ssh_key@cm123' ${options} -o ControlMaster=auto -o ControlPath='/var/www/html/storage/app/ssh/mux/mux_abc' -o ControlPersist=3600${extra} -p '22' -- ${target} 'bash -se' << \\S3cret\n${remote}\nS3cret`;
const shell = `exec sh -c "stty -echo; echo READY; while IFS= read -r line; do eval \\"\\$line\\"; done"`;
const attach = `trap "" INT; stty raw -echo; echo docker attach fake; dd bs=2 count=1 2>/dev/null | od -An -tx1 > attach.keys`;

const coolify = { requests: [], ends: [], tokens: new Map(), authStatus: () => 200, ips: { status: 200, body: { ipAddresses: ['10.0.0.5'] } } };
http.createServer(async (request, response) => {
    let body = '';
    for await (const part of request) body += part;
    const reply = (status, value) => { response.writeHead(status, { 'Content-Type': 'application/json' }); response.end(value === undefined ? '' : JSON.stringify(value)); };
    const headers = Object.fromEntries(['cookie', 'x-xsrf-token', 'x-forwarded-proto', 'accept', 'content-type'].filter((name) => request.headers[name]).map((name) => [name, request.headers[name]]));
    if (request.url === '/terminal/session/end') {
        coolify.ends.push([JSON.parse(body), headers]);
        return reply(204);
    }
    coolify.requests.push([request.method, request.url, headers, body]);
    if (request.url === '/terminal/auth') {
        const status = coolify.authStatus(request.headers['x-xsrf-token']);
        return status === 0 ? request.socket.destroy() : reply(status, {});
    }
    if (request.url === '/terminal/auth/ips') return reply(coolify.ips.status, coolify.ips.body);
    const command = coolify.tokens.get(JSON.parse(body).token);
    coolify.tokens.delete(JSON.parse(body).token);
    return command ? reply(200, { command, session_id: 'id-' + JSON.parse(body).token[0] }) : reply(403, { message: 'Invalid or expired terminal token.' });
}).listen(coolifyPort, '127.0.0.1');

class Page {
    constructor(headers = { Cookie: 'coolify_session=s; XSRF-TOKEN-HTTP=good%3D', Origin: 'http://coolify.test:8000' }) {
        this.texts = [];
        this.output = '';
        this.socket = new WebSocket(new URL('/terminal/ws', server.href.replace('http', 'ws')), { headers });
        this.socket.binaryType = 'arraybuffer';
        this.socket.onmessage = ({ data }) => { if (typeof data === 'string') this.texts.push(data); else this.output += new TextDecoder().decode(data); };
        this.opened = new Promise((resolve) => { this.socket.onopen = resolve; });
        this.closed = new Promise((resolve) => { this.socket.onclose = ({ code, reason }) => resolve([code, reason]); });
    }
    raw(text) { this.socket.send(text); }
    send(message) { this.raw(JSON.stringify(message)); }
    async text() { await until('a text frame', () => this.texts.length > 0); return this.texts.shift(); }
    // The text frames before the answer to a ping.
    async sync() {
        this.send({ ping: true });
        const texts = [];
        for (;;) {
            const text = await this.text();
            if (text === 'pong') return texts;
            texts.push(text);
        }
    }
    async start(letter, command) {
        coolify.tokens.set(token(letter), command);
        this.send({ terminalToken: token(letter) });
        const text = await this.text();
        if (text === 'pty-ready') await this.outputHas('READY');
        return text;
    }
    async outputHas(text) {
        await until(`${JSON.stringify(text)} in the output`, () => this.output.includes(text));
        const output = this.output;
        this.output = '';
        return output.replaceAll('\r\n', '\n').replace(text, '').trim();
    }
    async run(command) { this.send({ message: `${command}; echo END$((40+2))\n` }); return this.outputHas('END42'); }
}
async function page() { const p = new Page(); await p.opened; await p.sync(); coolify.requests.length = 0; return p; }
const file = async (name) => { const path = `${home}/${name}`; await until(name, () => existsSync(path) && readFileSync(path, 'utf8')); const text = readFileSync(path, 'utf8'); rmSync(path); return text; };
const ended = async (count) => { await until(`${count} ends`, () => coolify.ends.length >= count); return coolify.ends.splice(0); };
const gone = (pid) => until('the end of the process', () => { try { process.kill(pid, 0); } catch { return true; } });

const upgrade = (path) => new Promise((resolve) => http.get(new URL(path, server), { headers: { Connection: 'Upgrade', Upgrade: 'websocket', 'Sec-WebSocket-Version': '13', 'Sec-WebSocket-Key': 'AAAAAAAAAAAAAAAAAAAAAA==' } }, (response) => { response.resume(); resolve(response.statusCode); }));
const get = async (path) => { const response = await fetch(new URL(path, server)); return [response.status, (await response.text()).trim()]; };
result.http = { ready: await get('/ready'), other: await get('/other'), socketWithoutUpgrade: (await get('/terminal/ws'))[0], otherUpgrade: await upgrade('/other'), requests: coolify.requests.splice(0).length };

result.login = {};
for (const [name, [headers, status]] of Object.entries({
    noCookie: [{}, () => 200], noToken: [{ Cookie: 'coolify_session=s' }, () => 200], emptyToken: [{ Cookie: 'XSRF-TOKEN=' }, () => 200], refused: [{ Cookie: 'XSRF-TOKEN=bad' }, () => 419], redirect: [{ Cookie: 'XSRF-TOKEN=bad' }, () => 302],
    second: [{ Cookie: 'XSRF-TOKEN=other; XSRF-TOKEN=good; XSRF-TOKEN=good', Origin: 'https://coolify.test' }, (value) => (value === 'good' ? 200 : 419)],
    pageScheme: [{ Cookie: 'XSRF-TOKEN-HTTP=plain; XSRF-TOKEN=secure', Origin: 'https://coolify.test' }, () => 200], otherOrigin: [{ Cookie: 'XSRF-TOKEN=a%zz', Origin: 'https://evil.test' }, () => 200],
    many: [{ Cookie: '123456789'.split('').map((n) => 'XSRF-TOKEN=' + n).join('; ') }, () => 419], lineBreak: [{ Cookie: 'XSRF-TOKEN=a%0D%0AX-Evil:%201' }, () => 200],
    unavailable: [{ Cookie: 'XSRF-TOKEN=x' }, () => 0],
})) {
    coolify.authStatus = status;
    const p = new Page(headers);
    await p.opened;
    const frames = await Promise.race([p.closed, p.sync().catch(() => new Promise(() => {}))]);
    result.login[name] = { frames, requests: coolify.requests.splice(0) };
    p.socket.close();
}
coolify.authStatus = () => 200;
coolify.ips.status = 500;
result.login.noHosts = await new Page().closed;
coolify.ips.status = 200;

let p = await page();
for (const text of ['{', 'null', '5', '"x"', '[]', '[{"checkActive":true}]', '{}', '{"__proto__":{"checkActive":1}}', '{"constructor":1,"toString":1,"Message":"x","message":"x","resize":{"cols":1},"pause":1,"resume":1}']) p.raw(text);
result.beforeStart = await p.sync();
p.send({ checkActive: true });
p.send({ checkActive: 'force' });
result.beforeStart.push(await p.sync());

result.tokens = {};
for (const [name, value] of Object.entries({ short: 'a', long: token('a') + 'a', sign: 'a'.repeat(63) + '-', newline: token('a') + '\n', number: 5, list: [token('a')], null: null, command: ssh('id'), unknown: token('u') })) {
    const other = await page();
    other.send({ terminalToken: value });
    result.tokens[name] = [await other.closed, other.texts, coolify.requests.splice(0)];
}

result.start = [await p.start('a', ssh(shell)), coolify.requests.splice(0), (await file('ssh.args')).split('\n'), (await file('ssh.env')).split('\n')];
const size = () => p.run('stty size');
result.size = [await size()];
for (const value of [{ cols: 132, rows: 43 }, { cols: 0, rows: 5000 }, { cols: '90', rows: 20.5 }, null, { cols: 100, rows: 20.0 }]) { p.send({ resize: value }); result.size.push(await size()); }
result.modes = (await p.run('stty -a')).match(/-?(iutf8|ixany|imaxbel|brkint|icrnl|ixon|onlcr|isig|icanon|iexten|echoe|echok|echoctl|echoke|cs8)\b/g).sort().join(' ');
result.text = await p.run('echo "é \u{1F600} 漢字"');
p.send({ message: 5 });
p.send({ message: ['x'] });
result.active = [await p.run('echo ok'), await p.sync()];
p.send({ checkActive: true });
result.active.push(await p.sync());
result.spoof = [await p.run('printf "pty-exited"; echo "Terminal session ended: x"'), await p.sync()];
result.large = (await p.run('head -c 3000000 /dev/zero | tr "\\0" x; echo')).length;
p.send({ pause: true });
p.send({ message: 'head -c 1000000 /dev/zero | tr "\\0" y; echo END$((40+2))\n' });
await p.sync();
await new Promise((resolve) => setTimeout(resolve, 300));
result.paused = p.output.length < 500_000;
p.send({ resume: true });
result.resumed = (await p.outputHas('END42')).length;
p.send({ message: `v=${'z'.repeat(3000)}; ` });
result.longInput = await p.run('echo ${#v}');
p.send({ message: 'echo last; exit 3\n' });
result.exit = [await p.text(), p.output.trim(), await ended(1)];
result.afterExit = await p.sync();

result.startAgain = await p.start('b', ssh(shell));
const first = Number(await file('ssh.pid'));
coolify.requests.length = 0;
coolify.tokens.set(token('c'), ssh(shell));
p.send({ terminalToken: token('c') });
result.replaced = [await p.text(), await p.text(), await ended(1)];
await gone(first);
await p.outputHas('READY');
p.send({ checkActive: 'force' });
result.forced = [await p.text(), await ended(1), await p.sync()];
await p.start('d', ssh(shell));
await file('ssh.args');
const last = Number(await until('the process', () => readFileSync(`${home}/ssh.pid`, 'utf8')));
p.socket.close(1000);
result.disconnected = [(await p.closed)[0], await ended(1)];
await gone(last);

p = await page();
coolify.tokens.set(token('e'), ssh(attach));
p.send({ terminalToken: token('e') });
await p.text();
await p.outputHas('docker attach fake');
p.send({ checkActive: 'force' });
result.attach = [await p.text(), (await file('attach.keys')).trim(), await ended(1)];

rmSync(`${home}/ssh.args`, { force: true });
result.hostile = {};
for (const [name, command] of Object.entries({
    proxyCommand: ssh(shell, { extra: " -o ProxyCommand='sh -c id'" }), cloudflare: ssh(shell, { extra: " -o ProxyCommand='cloudflared access ssh --hostname %h'" }), otherHost: ssh(shell, { target: "'root'@'127.0.0.1'" }),
    optionUser: ssh(shell, { target: "'-oProxyCommand=id'@'10.0.0.5'" }), secondHost: ssh(shell, { target: "'root'@'10.0.0.5' 'root'@'127.0.0.1'" }), localShell: 'sh -c id', noHost: 'ssh -V', empty: ' ',
})) {
    result.hostile[name] = [await p.start('h', command), await p.sync()];
    if (result.hostile[name][0] === 'pty-ready') { p.send({ checkActive: 'force' }); await p.text(); await file('ssh.args'); }
    result.hostile[name].push(await ended(1), existsSync(`${home}/ssh.args`));
}
p.raw(JSON.stringify({ ping: 'x'.repeat(1024 * 1024 - 11) }));
result.messageAtLimit = await p.text();
p.raw(JSON.stringify({ ping: 'x'.repeat(1024 * 1024 - 10) }));
result.messageOverLimit = (await p.closed)[0];
const sorted = (value) => (value && typeof value === 'object' && !Array.isArray(value) ? Object.fromEntries(Object.keys(value).sort().map((key) => [key, value[key]])) : value);
console.log(JSON.stringify(result, (_, value) => sorted(value), 1));
process.exit(0);
