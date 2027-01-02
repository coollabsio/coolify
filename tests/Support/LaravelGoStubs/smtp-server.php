<?php

/**
 * An SMTP server without TLS for one test: smtp-server.php <port file> <transcript> <password>. It accepts the login
 * only with the password, and any login when the password is empty. The transcript has one JSON object for each
 * message, and one for each refused login. Texts are decoded, because two mail libraries encode them differently.
 */
[, $portFile, $transcript, $password] = $argv;
$server = stream_socket_server('tcp://127.0.0.1:0') ?: exit(1);
file_put_contents("$portFile.new", substr(strrchr(stream_socket_get_name($server, false), ':'), 1));
rename("$portFile.new", $portFile);
$record = fn (array $entry) => file_put_contents($transcript, json_encode($entry, JSON_THROW_ON_ERROR)."\n", FILE_APPEND);

while ($client = stream_socket_accept($server, -1)) {
    // Symfony keeps its connection open, and this server has one client at a time.
    stream_set_timeout($client, 1);
    $say = fn (string $line) => fwrite($client, "$line\r\n");
    $read = fn (): string => rtrim((string) fgets($client), "\r\n");
    $envelope = [];
    $say('220 test');
    while (($line = $read()) !== '') {
        $command = strtoupper(strtok($line, ' :') ?: '');
        if ($command === 'EHLO') {
            $envelope = ['hello' => substr($line, 5)];
            $say('250-test');
            $say('250 AUTH LOGIN PLAIN');
        } elseif ($command === 'AUTH') {
            if (str_contains($line, 'LOGIN')) {
                $say('334 VXNlcm5hbWU6');
                $user = base64_decode($read());
                $say('334 UGFzc3dvcmQ6');
                $given = base64_decode($read());
            } else {
                [, $user, $given] = explode("\0", base64_decode(explode(' ', $line)[2]));
            }
            $accepted = $password === '' || $given === $password;
            $accepted ? $envelope['login'] = [$user, $given] : $record(['refused login' => [$user, $given]]);
            $say($accepted ? '235 ok' : '535 wrong password');
        } elseif ($command === 'MAIL' || $command === 'RCPT') {
            $envelope[strtolower($command)][] = $line;
            $say('250 ok');
        } elseif ($command === 'DATA') {
            $say('354 go');
            $data = '';
            while (($part = fgets($client)) !== false && $part !== ".\r\n") {
                $data .= str_starts_with($part, '..') ? substr($part, 1) : $part;
            }
            [$head, $body] = explode("\r\n\r\n", $data, 2);
            $headers = iconv_mime_decode_headers($head, 0, 'UTF-8');
            $random = array_map(fn (string $name): bool => isset($headers[$name]), ['Date' => 'Date', 'Message-ID' => 'Message-ID']);
            unset($headers['Date'], $headers['Message-ID']);
            $record($envelope + ['random headers' => $random, 'headers' => $headers, 'body' => quoted_printable_decode($body)]);
            $say('250 queued');
        } elseif ($command === 'QUIT') {
            $say('221 bye');
            break;
        } else {
            $say('250 ok');
        }
    }
    fclose($client);
}
