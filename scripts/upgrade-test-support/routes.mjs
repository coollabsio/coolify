// Summary of the route log: which requests PHP served while their group belongs to Go. Reads "docker logs" from stdin.
import { createInterface } from 'node:readline';

const total = { go: 0, php: 0, down: 0 }, php = new Map(), errors = new Map();
const add = (map, key) => map.set(key, (map.get(key) ?? 0) + 1);
for await (const line of createInterface({ input: process.stdin })) {
    const found = line.match(/^route (\S+) (\S+) (\d+) via=\[(.*?)\] answers=\[(.*?)\]/);
    if (!found || found[5] === '-') continue;
    const [, method, path, status, via, answers] = found;
    const route = method + ' ' + path.replace(/\/[a-z0-9]{24}(?=\/|$)/g, '/{uuid}').replace(/\/\d+(?=\/|$)/g, '/{id}').replace(/\/[0-9a-f-]{36}(?=\/|$)/g, '/{uuid}').replace(/(reset-password|invitations)\/.*/, '$1/{token}');
    const kind = !via.includes(':808') ? null : via.includes(':8089') && !via.includes('8081') && !via.includes('8082') ? null : answers.includes('502') ? 'down' : answers.startsWith('501') ? 'php' : 'go';
    if (kind) total[kind]++;
    if (kind === 'php') add(php, route);
    if (Number(status) >= 500) add(errors, status + ' ' + route + ' answers=' + answers);
}
console.log(`Go answered ${total.go} requests. PHP answered ${total.php} that Go gave back, and ${total.down} while Go was down.`);
const print = (title, map) => map.size && console.log(title + '\n' + [...map].sort((a, b) => b[1] - a[1]).map(([key, n]) => `  ${n} × ${key}`).join('\n'));
print('Served by PHP:', php);
print('Server errors:', errors);
