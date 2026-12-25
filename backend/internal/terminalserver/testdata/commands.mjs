// Writes what docker/coolify-terminal does with changed SSH commands: node commands.mjs <terminal-utils.js> <count> [seed]
// Each line is [command, hosts, arguments or the message for the page].
const utils = await import(process.argv[2]);
const count = Number(process.argv[3]);
let state = Number(process.argv[4] ?? 1);
const random = (n) => { state = (Math.imul(state, 1664525) + 1013904223) >>> 0; return Math.floor((state / 2 ** 32) * n); };
const pick = (list) => list[random(list.length)];

const base = ['-i', "'/var/www/html/storage/app/ssh/keys/ssh_key@cm123'", '-o', 'StrictHostKeyChecking=no', '-o', 'UserKnownHostsFile=/dev/null', '-o', 'PasswordAuthentication=no', '-o', 'ConnectTimeout=10', '-o', 'ServerAliveInterval=20', '-F', '/dev/null',
    '-o', 'IdentitiesOnly=yes', '-o', 'ClearAllForwardings=yes', '-o', 'ForwardAgent=no', '-o', 'RequestTTY=no', '-o', 'LogLevel=ERROR', '-p', "'22'", '--', "'root'@'10.0.0.5'"];
const shared = ['-o', 'ControlMaster=auto', '-o', "ControlPath='/var/www/html/storage/app/ssh/mux/mux_abc'", '-o', 'ControlPersist=3600'];
const words = [...base, ...shared, "ProxyCommand='cloudflared access ssh --hostname %h'", "ProxyCommand='sh -c id'", 'ProxyCommand=sh', 'proxycommand=sh', 'PROXYCOMMAND=x', 'LocalCommand=id', 'PermitLocalCommand=yes', 'KnownHostsCommand=/bin/sh', 'ProxyJump=a@b',
    'StrictHostKeyChecking=yes', 'StrictHostKeyChecking=accept-new', "UserKnownHostsFile='/var/www/html/storage/app/ssh/known_hosts/known_hosts_abc'", 'UserKnownHostsFile=/etc/passwd', "HostKeyAlias='coolify-abc'", 'HostKeyAlias=x', 'ForwardAgent=yes', 'LogLevel=DEBUG',
    'ConnectTimeout=0', 'ConnectTimeout=-1', 'ConnectTimeout=00', 'ConnectTimeout=99999999999999999999999', 'ConnectTimeout=1e3', 'ControlPersist=no', 'ControlPath=/tmp/x', 'RequestTTY=force', 'RequestTTY=yes', '=x', 'x=', 'x', '', ' ', "''", '""', '"', "'", '-oProxyCommand=id', '-E', '-W', '-L',
    '-v', '-i', '-p', '-F', '-o', '--', '0', '65535', '65536', '022', '2 2', "'2 2'", '+22', '٢٢', '/etc/shadow', '/var/www/html/storage/app/ssh/keys/ssh_key@../x', '/var/www/html/storage/app/ssh/keys/ssh_key@a b',
    "'root'@'10.0.0.6'", 'root@10.0.0.5', "'-oProxyCommand=id'@'10.0.0.5'", "'root'@'-oProxyCommand=id'", "'a b'@'10.0.0.5'", "'root'@'[2001:DB8::1]'", "'root'@' 10.0.0.5'", 'root@"10.0.0.5"', "'root'@'Host.Example'", "root@10.0.0.5@10.0.0.5", '@10.0.0.5', 'root@', 'root@10.0.0.5;id', 'root@10.0.0.5\nid', 'x\r', 'x\0', '$(id)', '`id`', 'é@10.0.0.5', '\u00a0', '\t', '\ufeff10.0.0.5'];
const shells = ["'bash -se'", "'if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi'", 'bash', "''", "'a' 'b'"];
const documents = ['<< \\Q$x/+=\nexec bash\nQ$x/+=', '<< \\$2y$10$abc.def\ndocker attach --sig-proxy=false x\n$2y$10$abc.def', '<< \\a\nb', '<< \\a\na', '<< a\nid\na', '<<', '', '<< \\', "<< \\x\n' << \\y\nid\ny\nx", '<< \\E ssh -o ProxyCommand=id E'];

for (let i = 0; i < count; i++) {
    const args = random(3) ? [...base] : [...base.slice(0, -2), ...shared, ...base.slice(-2)];
    for (let changes = i === 0 ? 0 : random(4); changes > 0; changes--) {
        const at = random(args.length + 1);
        [() => args.splice(at, 1), () => args.splice(at, 0, pick(words)), () => args.splice(at, 1, pick(words)), () => args.splice(at, 0, '-o', pick(words)), () => args.splice(at, 2),
            () => args.push(pick(words)), () => { args[args.length - 1] = pick(words); }, () => { args[at] = (args[at] ?? '') + pick(words); }][random(8)]();
    }
    const command = pick(['', 'timeout 3600 ', '', '']) + pick(['ssh ', 'ssh ', 'ssh ', 'ssh ', 'ssh', '']) + args.join(pick([' ', ' ', ' ', '  '])) + ' ' + (random(4) ? shells[0] : pick(shells)) + ' ' + (random(3) ? documents[random(2)] : pick(documents));
    const hosts = pick([['10.0.0.5'], ['10.0.0.5'], ['10.0.0.5'], ['10.0.0.6', '2001:db8::1', 'host.example'], [], ['', "'10.0.0.5'"]]);
    console.log(JSON.stringify([command, hosts, run(command, hosts)]));
}

// The steps of handleCommand() in terminal-server.js.
function run(text, hosts) {
    const command = text.split('\n').join(' ');
    const args = utils.extractSshArgs(command);
    const target = utils.extractTargetHost(args);
    if (!target) return 'Invalid SSH command: No target host found';
    if (!utils.isAuthorizedTargetHost(target, hosts)) return `Unauthorized: Target host ${target} not in authorized list`;
    if (!utils.validateSshArgs(args, hosts)) return 'Invalid SSH command: Unsupported SSH arguments';
    return utils.sanitizeSshArgs(args).concat([utils.extractHereDocContent(command)]);
}
