#!/usr/bin/env -S php -n
<?php

/**
 * A stand-in for ssh and scp. OutsideWorld copies it under both names to a directory on PATH, next to a `timeout`
 * that passes its limit on in FAKE_SSH_TIMEOUT. PHP and Go run it with their real arguments. It connects to nothing and runs no remote command: it
 * appends the call to ssh.jsonl and prints the reply of the first matching rule in ssh-rules.json.
 */
$directory = __DIR__;
$program = basename(__FILE__);
$arguments = array_slice($argv, 1);

$value = static function (string $name) use ($arguments): ?string {
    foreach ($arguments as $argument) {
        if (str_starts_with($argument, "$name=")) {
            return substr($argument, strlen($name) + 1);
        }
    }

    return null;
};
$after = static function (string $flag) use ($arguments): ?string {
    $index = array_search($flag, $arguments, true);

    return $index === false ? null : ($arguments[$index + 1] ?? null);
};

if ($program === 'ssh' && in_array('-s', $arguments, true) && end($arguments) === 'sftp') {
    require "$directory/fake-sftp.php";
}

$end = array_search('--', $arguments, true);
$operands = $end === false ? [] : array_slice($arguments, $end + 1);
$command = $program === 'ssh' ? ($operands[1] ?? '') : implode(' ', $operands);
$socket = $value('ControlPath');
$master = $socket === null ? null : "$directory/master-".sha1($socket);
$scan = $value('StrictHostKeyChecking') === 'accept-new';

$kind = match (true) {
    $program === 'scp' => 'scp',
    $after('-O') !== null => 'mux '.$after('-O'),
    $scan => 'host key scan',
    $command === 'echo "health_check_ok"' => 'mux health',
    $command === 'true' && $value('ControlMaster') === 'auto' => 'mux open',
    str_contains($command, 'exec sh -se') => 'batch',
    default => 'command',
};
$stdin = in_array($kind, ['batch', 'command'], true) ? (string) stream_get_contents(STDIN) : '';
$host = $program === 'ssh' ? ($operands[0] ?? '') : (preg_match('/(?:^| )(\S+@[^:\s]+|\S+@\[[^\]]+\]):/', $command, $match) ? $match[1] : '');

$normalize = static fn (string $text): string => preg_replace([
    '~[^\s\'"=]*/app/ssh/(keys|mux|known_hosts)/~',
    '~[^\s\'"=]*/ssh_key@~',
    '~(scan_[A-Za-z0-9-]+)_[A-Za-z0-9]{8}~',
    '~(-clones/|clone/hostpath-)(?!data)[A-Za-z0-9-]+~',
    '~/tmp/coolify-upload-[0-9a-f]{16}~',
    '~\S*/coolify-proxy-file-\w+~',
], ['<ssh>/$1/', '<ssh>/keys/ssh_key@', '$1_<random>', '$1<random>', '/tmp/coolify-upload-<random>', '<tmp>/coolify-proxy-file'], $text);

$lock = fopen("$directory/ssh.lock", 'c');
flock($lock, LOCK_EX);
$state = json_decode((string) @file_get_contents("$directory/ssh-state.json"), true) ?: [];
$reply = null;
foreach (json_decode((string) file_get_contents("$directory/ssh-rules.json"), true) as $index => $rule) {
    $text = $kind === 'batch' ? $stdin : "$kind\n$command\n$stdin";
    if (! str_contains($text, $rule['match']) || (isset($rule['host']) && ! str_ends_with($host, $rule['host']))) {
        continue;
    }
    $reply = $rule;
    if (isset($rule['sequence'])) {
        $step = min($state[$index] ?? 0, count($rule['sequence']) - 1);
        $state[$index] = ($state[$index] ?? 0) + 1;
        $reply = $rule['sequence'][$step];
    }
    break;
}
$timeout = getenv('FAKE_SSH_TIMEOUT');
file_put_contents("$directory/ssh.jsonl", json_encode([
    'program' => $program,
    'kind' => $kind,
    'host' => $host,
    'timeout' => $timeout === false ? null : (int) $timeout,
    'argv' => array_map($normalize, $arguments),
    'stdin' => preg_replace(['~(clone/hostpath-)(?!data)[A-Za-z0-9-]+~', '~/tmp/coolify-upload-[0-9a-f]{16}~'], ['$1<random>', '/tmp/coolify-upload-<random>'], $stdin),
    // A file of the proxy or of an import, with its content and its mode, which scp gives to the remote file.
    ...($program === 'scp' && preg_match('~/coolify-proxy-file-|/coolify-acme-|/app/upload/~', $operands[0] ?? '') === 1 ? ['file' => [decoct(fileperms($operands[0]) & 0777), file_get_contents($operands[0])]] : []),
], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_INVALID_UTF8_SUBSTITUTE | JSON_THROW_ON_ERROR)."\n", FILE_APPEND);
file_put_contents("$directory/ssh-state.json", json_encode($state));

if ($reply === null) {
    $reply = match ($kind) {
        'mux check' => is_file($master) ? ['stderr' => "Master running (pid=999999999)\r\n"] : ['stderr' => "Control socket connect($socket): No such file or directory\r\n", 'exit_code' => 255],
        'mux stop' => is_file($master) ? ['stderr' => "Stop listening request sent.\r\n"] : ['exit_code' => 255],
        'mux health' => ['stdout' => "health_check_ok\n"],
        'host key scan' => ['stderr' => "$host: Permission denied (publickey).\r\n", 'exit_code' => 255],
        default => [],
    };
}
$code = $reply['exit_code'] ?? 0;
if ($kind === 'mux open' && $code === 0) {
    touch($master);
} elseif ($kind === 'mux stop' && is_file($master)) {
    unlink($master);
}
// The host key of the fake servers. A rule with "match": "host key scan" and "host_key": null gives none.
$hostKey = array_key_exists('host_key', $reply) ? $reply['host_key'] : 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f';
if ($scan && $hostKey !== null) {
    file_put_contents($value('UserKnownHostsFile'), $value('HostKeyAlias')." $hostKey\n");
}
flock($lock, LOCK_UN);

// An scp download creates its local file, so that the caller can read it.
if ($program === 'scp' && isset($reply['file']) && $code === 0) {
    file_put_contents(end($operands), $reply['file']);
}
usleep(($reply['delay_ms'] ?? 0) * 1000);
fwrite(STDERR, $reply['stderr'] ?? '');
fwrite(STDOUT, $reply['stdout'] ?? '');
exit($code);
