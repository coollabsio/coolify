<?php

/**
 * The SFTP subsystem of the stub ssh, for `ssh -s host sftp`. It keeps a few names in memory, so it never touches a
 * file outside the directory of the test. fake-ssh.php includes it.
 *
 * The first rule whose match is in "sftp <user>@<address>:<port>" gives the reply: stderr and exit_code before the
 * login, host_key, version, directories and files that exist, sizes of files, contents of files, part (the most bytes
 * that one read gives), refuse (["mkdir /base" => [status, message]]), and
 * lose (a request that closes the connection). Without a rule the login works and the server is empty.
 *
 * @var string $directory
 * @var list<string> $arguments
 * @var Closure(string): ?string $value
 * @var Closure(string): ?string $after
 */
$input = ['known_hosts' => $value('UserKnownHostsFile'), 'identity' => $value('IdentityFile'), 'askpass' => getenv('SSH_ASKPASS') ?: null];
$place = dirname($input['known_hosts']);
$files = [];
foreach ($input as $name => $file) {
    $files[$name] = $file !== null && is_file($file) ? [decoct(fileperms($file) & 0777), file_get_contents($file)] : null;
}
$address = $after('-l').'@'.$arguments[array_search('--', $arguments, true) + 1].':'.$after('-p');
$reply = [];
foreach (json_decode((string) file_get_contents("$directory/ssh-rules.json"), true) as $index => $rule) {
    if (str_contains("sftp $address", $rule['match'])) {
        $reply = $rule;
        $lock = fopen("$directory/ssh.lock", 'c');
        flock($lock, LOCK_EX);
        $state = json_decode((string) @file_get_contents("$directory/ssh-state.json"), true) ?: [];
        $state[$index] = ($state[$index] ?? 0) + 1;
        file_put_contents("$directory/ssh-state.json", json_encode($state));
        fclose($lock);
        break;
    }
}
$requests = [];
$finish = static function (int $code) use (&$requests, $directory, $arguments, $files, $place): never {
    file_put_contents("$directory/ssh.jsonl", str_replace($place, '<sftp>', json_encode([
        'program' => 'ssh', 'kind' => 'sftp', 'argv' => $arguments, 'files' => $files, 'directory' => getcwd() === $place,
        'password' => getenv('COOLIFY_SFTP_PASSWORD'), 'force askpass' => getenv('SSH_ASKPASS_REQUIRE'), 'requests' => $requests,
    ], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_INVALID_UTF8_SUBSTITUTE | JSON_THROW_ON_ERROR))."\n", FILE_APPEND | LOCK_EX);
    exit($code);
};

if (isset($reply['stderr'])) {
    fwrite(STDERR, $reply['stderr']);
}
if (isset($reply['exit_code'])) {
    $finish($reply['exit_code']);
}
$hostKey = $reply['host_key'] ?? 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f';
$known = $value('HostKeyAlias')." $hostKey\n";
if ($value('StrictHostKeyChecking') === 'accept-new') {
    file_put_contents($input['known_hosts'], $known);
    fwrite(STDERR, "Warning: Permanently added 'sftp-storage' (ED25519) to the list of known hosts.\r\n");
} elseif (($files['known_hosts'][1] ?? '') !== $known) {
    fwrite(STDERR, "Host key verification failed.\r\n");
    $finish(255);
}

$text = static fn (string $value): string => pack('N', strlen($value)).$value;
$read = static function (int $size): ?string {
    $data = '';
    while (strlen($data) < $size) {
        $chunk = fread(STDIN, $size - strlen($data));
        if ($chunk === false || $chunk === '') {
            return null;
        }
        $data .= $chunk;
    }

    return $data;
};
$send = static function (string $packet) use ($text): void {
    fwrite(STDOUT, $text($packet));
    fflush(STDOUT);
};
$contents = $reply['contents'] ?? [];
$reply['sizes'] = ($reply['sizes'] ?? []) + array_map(strlen(...), $contents);
$names = [3 => 'open', 4 => 'close', 5 => 'read', 6 => 'write', 7 => 'lstat', 11 => 'opendir', 12 => 'readdir', 13 => 'remove', 14 => 'mkdir', 15 => 'rmdir', 16 => 'realpath', 17 => 'stat'];
$found = [...array_fill_keys(['.', '/', ...($reply['directories'] ?? [])], 040755), ...array_fill_keys($reply['files'] ?? [], 0100644), ...array_fill_keys(array_keys($reply['sizes']), 0100644)];
$listed = [];
while (($size = $read(4)) !== null && ($packet = $read(unpack('N', $size)[1])) !== null) {
    if (ord($packet[0]) === 1) {
        $send(chr(2).pack('N', $reply['version'] ?? 3));

        continue;
    }
    $id = substr($packet, 1, 4);
    $length = unpack('N', $packet, 5)[1];
    $operand = substr($packet, 9, $length);
    $request = ($names[ord($packet[0])] ?? 'type '.ord($packet[0]))." $operand";
    $requests[] = $request.(strlen($packet) > 9 + $length ? ' '.bin2hex(substr($packet, 9 + $length)) : '');
    $request = preg_replace('/\.coolify-write-test-[a-z0-9]{12}/', '<file>', $request);
    if ($request === ($reply['lose'] ?? null)) {
        fwrite(STDERR, "Connection to server closed by remote host.\r\n");
        $finish(255);
    }
    $status = static fn (int $code, string $message): string => chr(101).$id.pack('N', $code).$text($message).$text('');
    [$name] = explode(' ', $request, 2);
    $data = '';
    if ($name === 'read') {
        ['offset' => $offset, 'length' => $wanted] = unpack('Joffset/Nlength', $packet, 9 + $length);
        $data = substr($contents[substr($operand, strlen('handle '))] ?? '', $offset, min($wanted, $reply['part'] ?? $wanted));
    }
    $send(match (true) {
        isset($reply['refuse'][$request]) => $status(...$reply['refuse'][$request]),
        in_array($name, ['stat', 'lstat'], true) => isset($found[$operand]) ? chr(105).$id.(isset($reply['sizes'][$operand]) ? pack('NJN', 5, $reply['sizes'][$operand], $found[$operand]) : pack('NN', 4, $found[$operand])) : $status(2, 'No such file'),
        $name === 'opendir' && ! isset($found[$operand]) => $status(2, 'No such file'),
        $name === 'opendir', $name === 'open' => chr(102).$id.$text("handle $operand"),
        $name === 'read' => $data === '' ? $status(1, 'End of file') : chr(103).$id.$text($data),
        $name === 'readdir' && ! isset($listed[$operand]) => chr(104).$id.pack('N', 3).implode('', array_map(fn (string $entry): string => $text($entry).$text($entry).pack('NN', 4, 0100644), ['.', '..', 'backup.dmp'])),
        $name === 'readdir' => $status(1, 'End of file'),
        in_array($name, ['close', 'write', 'remove', 'mkdir', 'rmdir'], true) => $status(0, 'Success'),
        default => $status(8, 'Operation unsupported'),
    });
    if ($name === 'readdir') {
        $listed[$operand] = true;
    } elseif ($name === 'mkdir') {
        $found[$operand] ??= 040755;
    }
}
$finish(0);
