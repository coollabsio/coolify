<?php

/**
 * The decoder and normalizer paths that the database and application fixtures do not reach: stdin writes,
 * scp uploads, quoted paths, local processes, writes into a container, salted hashes and generated ids.
 */

use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;

it('decodes each transport into calls and files', function () {
    $ssh = "timeout 30 ssh -i /key -o ControlPath='/mux sock' -- 'ubuntu'@'10.0.0.1'";
    $batchShell = escapeshellarg('sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"');
    $script = "mkdir -p /data\necho '".base64_encode("a: 1\n")."' | sudo base64 -d | sudo tee '/data/it'\\''s.yml' > /dev/null\necho 'line one\nit'\\''s two' | tee -a /data/notes.txt";

    $transcript = GoldenDecoder::decode([
        ['command' => "{$ssh} {$batchShell}", 'input' => $script."\n"],
        ['command' => "{$ssh} ".escapeshellarg("sudo tee '/etc/app.conf' > /dev/null"), 'input' => "key=value\n"],
        ['command' => "{$ssh} ".escapeshellarg('docker load'), 'input' => 'binary'],
        ['command' => "timeout 30 scp -o X=1 -- '/tmp/coolify-upload-abc' 'ubuntu'@'10.0.0.1':'/data/page.html'", 'uploads' => ['/tmp/coolify-upload-abc' => '<h1>hi</h1>']],
        ['command' => 'git ls-remote https://example.com/repo.git'],
    ], ['10.0.0.1' => 'golden-server']);

    expect($transcript)->toBe([
        'calls' => [
            ['via' => 'batch', 'host' => 'golden-server', 'script' => "mkdir -p /data\necho '<file /data/it's.yml>' | sudo base64 -d | sudo tee '/data/it'\\''s.yml' > /dev/null\necho '<file /data/notes.txt>' | tee -a /data/notes.txt"],
            ['via' => 'stdin', 'host' => 'golden-server', 'command' => "sudo tee '/etc/app.conf' > /dev/null", 'input' => '<file /etc/app.conf>'],
            ['via' => 'stdin', 'host' => 'golden-server', 'command' => 'docker load', 'input' => 'binary'],
            ['via' => 'scp', 'host' => 'golden-server', 'upload' => '/data/page.html'],
            ['via' => 'local', 'command' => 'git ls-remote https://example.com/repo.git'],
        ],
        'files' => [
            "golden-server:/data/it's.yml" => "a: 1\n",
            'golden-server:/data/notes.txt' => "line one\nit's two\n",
            'golden-server:/etc/app.conf' => "key=value\n",
            'golden-server:/data/page.html' => '<h1>hi</h1>',
        ],
    ]);
});

it('decodes writes into the deployment helper container as helper files', function () {
    $ssh = "timeout 30 ssh -i /key -- 'ubuntu'@'10.0.0.1'";
    $batchShell = escapeshellarg('sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"');
    $script = "sudo docker exec dep1 bash -c 'rm -f /artifacts/dep1/.env && echo '\\''".base64_encode("PORT=80\n")."'\\'' | base64 -d | tee /artifacts/dep1/.env > /dev/null'";

    $transcript = GoldenDecoder::decode([
        ['command' => "{$ssh} {$batchShell}", 'input' => $script],
        ['command' => "{$ssh} ".escapeshellarg('sudo docker exec -i dep1 tee /artifacts/dep1/docker-compose.yaml > /dev/null'), 'input' => "services: {}\n"],
    ], ['10.0.0.1' => 'golden-server']);

    expect($transcript)->toBe([
        'calls' => [
            ['via' => 'batch', 'host' => 'golden-server', 'script' => "sudo docker exec dep1 bash -c 'rm -f /artifacts/dep1/.env && echo '\\''<file /artifacts/dep1/.env>'\\'' | base64 -d | tee /artifacts/dep1/.env > /dev/null'"],
            ['via' => 'stdin', 'host' => 'golden-server', 'command' => 'sudo docker exec -i dep1 tee /artifacts/dep1/docker-compose.yaml > /dev/null', 'input' => '<file /artifacts/dep1/docker-compose.yaml>'],
        ],
        'files' => [
            'helper:/artifacts/dep1/.env' => "PORT=80\n",
            'helper:/artifacts/dep1/docker-compose.yaml' => "services: {}\n",
        ],
    ]);
});

it('replaces generated ids, certificates and salted hashes by first appearance', function () {
    $pem = fn (string $body) => "-----BEGIN CERTIFICATE-----\n{$body}\n-----END CERTIFICATE-----";
    $bcrypt = '$2y$10$'.str_repeat('a', 53);

    $normalized = GoldenNormalizer::normalize([
        'calls' => [['via' => 'batch', 'host' => 'h', 'script' => 'docker network create net-zzz && echo net-yyy']],
        'files' => [
            'h:/data/zzz/b.crt' => $pem('second'),
            'h:/data/a.crt' => $pem('first')."\n".$pem('second'),
            'h:/data/auth' => "user:{$bcrypt}",
            'h:/artifacts/build.sh' => "docker build --build-arg 'COOLIFY_BUILD_SECRETS_HASH=".str_repeat('0f', 32)."' .",
        ],
    ], ['yyy', 'zzz']);

    expect($normalized)->toBe([
        'calls' => [['via' => 'batch', 'host' => 'h', 'script' => 'docker network create net-<cuid:1> && echo net-<cuid:2>']],
        'files' => [
            'h:/artifacts/build.sh' => "docker build --build-arg 'COOLIFY_BUILD_SECRETS_HASH=<hash>' .",
            'h:/data/<cuid:1>/b.crt' => '<pem:CERTIFICATE:1>',
            'h:/data/a.crt' => "<pem:CERTIFICATE:2>\n<pem:CERTIFICATE:1>",
            'h:/data/auth' => 'user:<bcrypt>',
        ],
    ]);
});
