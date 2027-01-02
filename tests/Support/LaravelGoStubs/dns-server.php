<?php

/**
 * Answers A and AAAA questions over UDP and TCP. A name without an entry has no address.
 */
$answers = [
    'server.test' => ['203.0.113.10', '2001:db8:5::10'],
    'round.test' => ['198.51.100.7', '203.0.113.10'],
    'elsewhere.test' => ['198.51.100.7', '2001:db8:9::1'],
    'proxied.example.com' => ['104.16.1.1', '2606:4700::1'],
    'proxied.test' => ['104.16.1.1'],
    'truncated.test' => ['203.0.113.10'],
];
$reply = function (string $question, bool $udp) use ($answers): string {
    $labels = [];
    for ($at = 12; ($size = ord($question[$at] ?? "\0")) > 0; $at += 1 + $size) {
        $labels[] = substr($question, $at + 1, $size);
    }
    $name = implode('.', $labels);
    $type = unpack('n', substr($question, $at + 1, 2))[1];
    $records = [];
    foreach ($answers[strtolower($name)] ?? [] as $address) {
        $data = inet_pton($address);
        if (strlen($data) === ($type === 28 ? 16 : 4)) {
            $records[] = "\xC0\x0C".pack('nnNn', $type, 1, 60, strlen($data)).$data;
        }
    }
    if ($udp && $name === 'truncated.test') {
        return substr($question, 0, 2).pack('nnnnn', 0x8380, 1, 0, 0, 0).substr($question, 12);
    }

    return substr($question, 0, 2).pack('nnnnn', 0x8180, 1, count($records), 0, 0).substr($question, 12).implode('', $records);
};

$udp = stream_socket_server("udp://$argv[1]:53", $code, $error, STREAM_SERVER_BIND) ?: exit(1);
$tcp = stream_socket_server("tcp://$argv[1]:53") ?: exit(1);
while (true) {
    $ready = [$udp, $tcp];
    $none = null;
    stream_select($ready, $none, $none, null);
    foreach ($ready as $socket) {
        if ($socket === $udp) {
            $question = stream_socket_recvfrom($udp, 4096, 0, $peer);
            stream_socket_sendto($udp, $reply($question, true), 0, $peer);

            continue;
        }
        $client = stream_socket_accept($tcp);
        $answer = $reply(substr((string) fread($client, 4096), 2), false);
        fwrite($client, pack('n', strlen($answer)).$answer);
        fclose($client);
    }
}
