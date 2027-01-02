<?php

use App\Models\InstanceSettings;
use App\Rules\SafeWebhookUrl;
use App\Support\PostQuantum;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;

uses(RefreshDatabase::class);

afterEach(fn () => SafeWebhookUrl::resolveHostsUsing(null));

it('checks only permitted TLS addresses and keeps the domain for SNI', function (bool $cloud, string $server, ?string $proxy) {
    config(['constants.coolify.self_hosted' => ! $cloud]);
    InstanceSettings::unguarded(fn () => InstanceSettings::create(['id' => 0, 'webhook_allowed_internal_hosts' => ['allowed.example']]));
    SafeWebhookUrl::resolveHostsUsing(fn (string $host) => match ($host) {
        'public.example' => ['2606:4700::1111', '93.184.216.34'],
        'private.example', 'allowed.example' => ['10.0.0.1'],
        'v6.example' => ['2001:4860:4860::8888'],
        default => [],
    });
    $calls = [];
    Process::fake(function ($process) use (&$calls) {
        $calls[] = [$process->command[3], $process->command[5]];

        return "CONNECTED(1)\nNew, TLSv1.3, Cipher is TLS_AES_128_GCM_SHA256\nNegotiated TLS1.3 group: X25519\n-----BEGIN CERTIFICATE-----test-----END CERTIFICATE-----";
    });

    $checked = PostQuantum::checkDomains(['private.example', 'public.example', 'missing.example', 'allowed.example', 'v6.example'], $server);
    foreach (['private.example', 'missing.example'] as $domain) {
        expect($checked[$domain])->toHaveCount(1)
            ->and($checked[$domain][0]['error'])->toStartWith('Not checked')
            ->and($checked[$domain][0]['key_exchange'])->toBeNull();
    }
    $expected = [];
    foreach (['public.example' => '93.184.216.34', 'allowed.example' => '10.0.0.1', 'v6.example' => '[2001:4860:4860::8888]'] as $domain => $address) {
        expect($checked[$domain][0]['key_exchange'])->toBe('X25519');
        foreach (array_filter([$address, $proxy]) as $target) {
            array_push($expected, ...array_fill(0, 3, [$target.':443', $domain]));
        }
    }
    expect($calls)->toEqualCanonicalizing($expected);
})->with([
    'self-hosted private server' => [false, '10.0.0.2', '10.0.0.2'],
    'Cloud private server' => [true, '10.0.0.2', null],
    'Cloud public server' => [true, 'public.example', '93.184.216.34'],
]);
