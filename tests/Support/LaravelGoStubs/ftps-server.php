<?php

/**
 * An FTP server with explicit TLS for one test: ftps-server.php <port file> <certificate with key> <directory>. It
 * appends each command to ssh.jsonl of the directory, and an upload as "data". It keeps a few names in memory.
 *
 * ftps.json in the directory gives the directories and the files (name => size) that exist, contents (name => text) and refuse (["MKD db" => "550 no"]).
 */
[, $portFile, $certificate, $directory] = $argv;
$context = stream_context_create(['ssl' => ['local_cert' => $certificate, 'verify_peer' => false]]);
$listen = fn () => stream_socket_server('tcp://127.0.0.1:0', $code, $message, STREAM_SERVER_BIND | STREAM_SERVER_LISTEN, $context);
$port = fn ($server): string => substr(strrchr(stream_socket_get_name($server, false), ':'), 1);
$record = fn (string $line) => file_put_contents("$directory/ssh.jsonl", json_encode(['program' => 'ftps', 'command' => $line], JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR)."\n", FILE_APPEND | LOCK_EX);

$server = $listen();
file_put_contents("$portFile.new", $port($server));
rename("$portFile.new", $portFile);

while ($control = stream_socket_accept($server, -1)) {
    stream_set_timeout($control, 10);
    $say = fn (string $line) => fwrite($control, "$line\r\n");
    $rules = json_decode((string) @file_get_contents("$directory/ftps.json"), true) ?: [];
    $existing = array_fill_keys(['/', ...($rules['directories'] ?? [])], true);
    $current = '';
    $data = null;
    $say('220 Fixture');
    while (($line = fgets($control)) !== false && ($line = rtrim($line, "\r\n")) !== 'QUIT') {
        [$command, $operand] = explode(' ', $line, 2) + [1 => ''];
        $record($line);
        $refused = $rules['refuse'][preg_replace('/\.coolify-write-test-[a-z0-9]{12}/', '<file>', $line)] ?? null;
        $target = str_starts_with($operand, '/') || $current === '' ? $operand : rtrim($current, '/')."/$operand";
        if ($refused !== null) {
            $say($refused);

            continue;
        }
        if ($command === 'AUTH') {
            $say('234 TLS');
            if (! @stream_socket_enable_crypto($control, true, STREAM_CRYPTO_METHOD_TLS_SERVER)) {
                break;
            }

            continue;
        }
        if ($command === 'EPSV') {
            $data = $listen();
            $say("229 Extended passive mode (|||{$port($data)}|)");

            continue;
        }
        $content = $rules['contents'][$target] ?? null;
        if ($command === 'NLST' || $command === 'STOR' || $command === 'RETR' && $content !== null) {
            $say('150 Opening');
            $connection = stream_socket_accept($data, 10);
            stream_socket_enable_crypto($connection, true, STREAM_CRYPTO_METHOD_TLS_SERVER);
            match ($command) {
                'NLST' => fwrite($connection, "backup.dmp\r\n"),
                'RETR' => fwrite($connection, $content),
                'STOR' => $record('data '.stream_get_contents($connection)),
            };
            fclose($connection);
            $say('226 Done');

            continue;
        }
        if ($command === 'MKD') {
            $existing[$target] = true;
        } elseif ($command === 'CWD' && isset($existing[$target])) {
            $current = $target;
        }
        $size = $rules['files'][$target] ?? ($content === null ? null : strlen($content));
        $say(match ($command) {
            'USER' => '331 Password',
            'PASS' => '230 Logged in',
            'PWD' => '257 "/"',
            'CWD' => $current === $target ? '250 OK' : '550 No such directory',
            'MKD' => '257 Created',
            'DELE', 'RMD' => '250 Deleted',
            'SIZE' => $size === null ? '550 No such file' : "213 $size",
            'MDTM' => $size === null ? '550 No such file' : '213 20260102030405',
            'RETR' => '550 No such file',
            'REST' => '350 Restarting',
            'PBSZ', 'PROT', 'TYPE' => '200 OK',
            default => '502 Not implemented',
        });
    }
    fclose($control);
}
