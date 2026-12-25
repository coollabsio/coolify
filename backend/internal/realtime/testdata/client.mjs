// Drives a Pusher server with raw frames, with laravel-echo and pusher-js of the pages, and with the signed HTTP API.
// Prints what the clients got: node client.mjs <base URL>. The credentials are app-id, app-key and app-secret.
import { createHash, createHmac } from 'node:crypto';
import Echo from 'laravel-echo';
import Pusher from 'pusher-js';

const base = new URL(process.argv[2]);
const result = {};
const hmac = (text) => createHmac('sha256', 'app-secret').update(text).digest('hex');
const json = (text) => { try { return JSON.parse(text); } catch { return text; } };

const ids = new Map();
// Replaces the random socket IDs, and reads the JSON in JSON.
function clean(text) {
    for (const [id, name] of ids) text = text.replaceAll(id, name);
    const value = json(text);
    if (typeof value?.data === 'string') value.data = json(value.data);
    return value;
}

class Client {
    constructor(name, key = 'app-key') {
        this.frames = [];
        this.waiting = [];
        this.socket = new WebSocket(`ws://${base.host}/app/${key}?protocol=7&client=js&version=8.4.0&flash=false`);
        this.socket.onmessage = ({ data }) => {
            const id = json(json(data)?.data)?.socket_id;
            if (id) { this.id = id; ids.set(id, name); }
            this.frames.push(clean(data));
            this.waiting.splice(0).forEach((wake) => wake());
        };
        this.closed = new Promise((resolve) => { this.socket.onclose = ({ code }) => { this.isClosed = true; this.waiting.splice(0).forEach((wake) => wake()); resolve(code); }; });
    }
    async frame() {
        while (this.frames.length === 0) {
            if (this.isClosed) return 'closed';
            await new Promise((wake) => this.waiting.push(wake));
        }
        return this.frames.shift();
    }
    // All frames up to the answer of a ping, so that a missing answer shows too.
    async drain() {
        this.send({ event: 'pusher:ping', data: {} });
        const frames = [];
        for (;;) {
            const frame = await this.frame();
            if (frame === 'closed' || frame.event === 'pusher:pong') return frames;
            frames.push(frame);
        }
    }
    send(value) { this.socket.send(typeof value === 'string' ? value : JSON.stringify(value)); }
    subscribe(channel, extra = {}) { this.send({ event: 'pusher:subscribe', data: { channel, ...extra } }); }
    subscribePrivate(channel, channel_data) {
        this.subscribe(channel, { auth: 'app-key:' + hmac([this.id, channel, channel_data].filter(Boolean).join(':')), channel_data });
    }
    async say(value) { this.send(value); return this.drain(); }
}

async function api(method, path, body, change = {}) {
    const text = body === undefined ? '' : typeof body === 'string' ? body : JSON.stringify(body);
    const query = { auth_key: 'app-key', auth_timestamp: String(change.time ?? Math.floor(Date.now() / 1000)), auth_version: '1.0', ...change.query };
    if (text) query.body_md5 = createHash('md5').update(text).digest('hex');
    const signed = Object.keys(query).sort().map((name) => `${name}=${query[name]}`).join('&');
    query.auth_signature = change.signature ?? hmac(`${method}\n${path}\n${signed}`);
    const response = await fetch(new URL(`${path}?${new URLSearchParams(query)}`, base), { method, body: (change.body ?? text) || undefined, headers: { 'Content-Type': 'application/json' } });
    const answer = await response.text();
    return { status: response.status, body: response.ok ? json(answer) : undefined };
}
const publish = (body, change) => api('POST', '/apps/app-id/events', body, change);

const a = new Client('A');
const b = new Client('B');
result.established = [await a.frame(), await b.frame()];

result.formats = {};
for (const text of ['{', '"text"', 'null', '[]', '{}', '{"event":5}', '{"event":""}', '{"event":"pusher:unknown"}', '{"event":"pusher:subscribe"}', '{"event":"pusher:subscribe","data":{}}',
    '{"event":"pusher:subscribe","data":"text"}', '{"event":"pusher:subscribe","data":{"channel":["x"]}}', '{"event":"pusher:subscribe","data":{"channel":"private-x","auth":["x"]}}',
    '{"event":"pusher:subscribe","data":{"channel":"x","channel_data":"{"}}', '{"event":"pusher:pong"}', '{"event":"other"}', '{"event":"other","channel":"x"}', '{"event":"client-x","channel":"x","data":"text"}']) {
    result.formats[text] = await a.say(text);
}

result.auth = {};
for (const [name, auth] of Object.entries({ missing: undefined, empty: '', wrong: 'app-key:' + 'a'.repeat(64), otherSocket: 'app-key:' + hmac(`${b.id}:private-team.1`), otherChannel: 'app-key:' + hmac(`${a.id}:private-team.2`), publicKeyOnly: 'app-key' })) {
    a.subscribe('private-team.1', { auth });
    result.auth[name] = await a.drain();
}
a.subscribe('private-team.1', { auth: 'app-key:' + hmac(`${a.id}:private-team.1`), channel_data: '{"user_id":"7"}' });
result.auth.unsignedData = await a.drain();
result.notSubscribed = (await publish({ name: 'Secret', channel: 'private-team.1', data: '{}' })).status + ' ' + JSON.stringify(await a.drain());

a.subscribePrivate('private-team.1');
a.subscribePrivate('private-team.1');
b.subscribePrivate('private-team.1', '{"user_id":"7","user_info":{"name":"B"}}');
a.send({ event: 'pusher:subscribe', data: JSON.stringify({ channel: 'open' }) });
result.subscribed = [await a.drain(), await b.drain()];
a.subscribe('x'.repeat(165));
a.subscribe('é'.repeat(164));
result.longNames = await a.drain();

result.published = {};
const data = JSON.stringify({ teamId: 1, text: 'é </script> \u{1F600} "quoted" a/b\n' });
for (const [name, body] of Object.entries({
    channel: { name: 'App\\Events\\ServiceChecked', channel: 'private-team.1', data },
    channels: { name: 'Two', channels: ['private-team.1', 'open', 'nobody'], data },
    exceptA: { name: 'Except', channel: 'private-team.1', data, socket_id: a.id },
    unknownSocket: { name: 'Unknown', channel: 'private-team.1', data, socket_id: '1.1' },
    info: { name: 'Info', channels: ['private-team.1', 'nobody'], data, info: 'subscription_count,user_count' },
    noName: { channel: 'private-team.1', data }, noData: { name: 'X', channel: 'private-team.1' }, noChannel: { name: 'X', data },
    dataObject: { name: 'X', channel: 'private-team.1', data: {} },
})) {
    result.published[name] = [await publish(body), await a.drain(), await b.drain()];
}
const event = { name: 'X', channel: 'private-team.1', data: '{}' };
const now = Math.floor(Date.now() / 1000);
result.refused = {
    signature: (await publish(event, { signature: 'a'.repeat(64) })).status, noSignature: (await publish(event, { signature: '' })).status,
    body: (await publish(event, { body: JSON.stringify({ ...event, name: 'Y' }) })).status,
    old: (await publish(event, { time: now - 700 })).status, future: (await publish(event, { time: now + 700 })).status, noTime: (await publish(event, { time: 'x' })).status,
    recent: (await publish(event, { time: now - 500 })).status, app: (await api('POST', '/apps/other/events', event)).status, large: (await publish({ ...event, data: 'x'.repeat(70_000) })).status,
    path: (await fetch(new URL('/unknown', base))).status, method: (await fetch(new URL('/apps/app-id/events', base))).status,
    frames: [await a.drain(), await b.drain()],
};
const batch = (body) => api('POST', '/apps/app-id/batch_events', body);
result.batch = [
    await batch({ batch: [{ ...event, name: 'One' }, { ...event, name: 'Two', socket_id: a.id }] }), await batch({ batch: [{ ...event, info: 'subscription_count' }, { ...event, channel: 'nobody' }] }),
    await batch({ batch: [] }), await a.drain(), await b.drain(),
];

const get = (path, query) => api('GET', '/apps/app-id' + path, undefined, { query });
result.api = {
    connections: await get('/connections'), channels: await get('/channels', { filter_by_prefix: 'private-', info: 'subscription_count' }), noChannels: await get('/channels', { filter_by_prefix: 'none' }),
    channel: await get('/channels/private-team.1', { info: 'subscription_count' }), noChannel: await get('/channels/nobody'), users: (await get('/channels/private-team.1/users')).status, noUsers: (await get('/channels/nobody/users')).status,
    health: await (await fetch(new URL('/up', base))).json(),
};

result.client = {
    notMember: await b.say({ event: 'client-typing', channel: 'open', data: { a: 1 } }), other: await b.say({ event: 'typing', channel: 'private-team.1', data: { a: 1 } }),
    member: await b.say({ event: 'client-typing', channel: 'private-team.1', data: { a: [1, 'é/'] }, extra: 'x' }), textData: await b.say({ event: 'client-text', channel: 'private-team.1', data: '{"a":1}' }),
    noData: await b.say({ event: 'client-none', channel: 'private-team.1' }), received: await a.drain(),
};

b.send({ event: 'pusher:unsubscribe', data: { channel: 'private-team.1' } });
await b.drain();
result.unsubscribed = [(await publish(event)).status, await a.drain(), await b.drain()];
b.subscribePrivate('private-team.1', '{"user_id":7}');
await b.drain();
result.terminated = [await api('POST', '/apps/app-id/users/8/terminate_connections'), await b.drain(), await api('POST', '/apps/app-id/users/7/terminate_connections'), await b.closed, await a.drain()];

const limit = new Client('L');
await limit.frame();
limit.send({ event: 'other', channel: 'x', padding: 'x'.repeat(9_900) });
result.largeMessage = [await limit.drain()];
limit.send({ event: 'other', channel: 'x', padding: 'x'.repeat(10_000) });
result.largeMessage.push(await limit.closed);
const wrongKey = new Client('W', 'other');
result.wrongKey = [await wrongKey.frame(), await wrongKey.closed];
const many = new Client('M');
await many.frame();
for (let i = 0; i < 1001; i++) many.subscribe('channel-' + i);
const answers = await many.drain();
result.quota = [answers.length, answers.at(-2), answers.at(-1)];
many.socket.close();
a.socket.close(1000);
result.closeCode = await a.closed;

// The options of resources/js/inertia/lib/echo.ts.
const states = [];
const echo = new Echo({
    broadcaster: 'reverb', Pusher, key: 'app-key', wsHost: base.hostname, wsPort: base.port, wssPort: base.port, forceTLS: false, encrypted: true, enableStats: false, disableStats: true,
    enabledTransports: ['ws', 'wss'],
    authorizer: (channel) => ({ authorize: (id, done) => (channel.name.endsWith('.2') ? done(new Error('403'), null) : done(null, { auth: 'app-key:' + hmac(`${id}:${channel.name}`) })) }),
});
echo.connector.pusher.connection.bind('state_change', ({ current }) => states.push(current));
const failed = new Promise((resolve) => echo.private('team.2').error((error) => resolve(String(error.message ?? error.type ?? error))));
let whispered;
const received = [];
await new Promise((resolve) => {
    const channel = echo.private('team.1').listen('ServiceChecked', (e) => { received.push(e); resolve(); }).listen('.Custom', (e) => received.push(e));
    channel.subscribed(async () => {
        await publish({ name: 'Custom', channel: 'private-team.1', data: '{"n":1}', socket_id: echo.socketId() });
        await publish({ name: 'Custom', channel: 'private-team.1', data: '{"n":2}' });
        await publish({ name: 'App\\Events\\ServiceChecked', channel: 'private-team.1', data });
    });
});
const peer = new Client('P');
await peer.frame();
peer.subscribePrivate('private-team.1');
await peer.frame();
echo.private('team.1').whisper('typing', { by: 'echo' });
whispered = await peer.frame();
echo.leave('team.1');
result.echo = { states, received, whispered, failed: await failed };
echo.disconnect();
result.echo.last = echo.connector.pusher.connection.state;
peer.socket.close();
const sorted = (value) => (value && typeof value === 'object' && !Array.isArray(value) ? Object.fromEntries(Object.keys(value).sort().map((key) => [key, value[key]])) : value);
console.log(JSON.stringify(result, (_, value) => sorted(value), 1));
process.exit(0);
