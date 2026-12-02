<?php

use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Rules\SafeWebhookUrl;
use GuzzleHttp\Promise\Create;
use GuzzleHttp\Psr7\Request;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::create(['id' => 0]);
    SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => $host === 'storage.example.com' ? ['93.184.216.34'] : ['10.0.1.1']);
});

afterEach(function () {
    SafeWebhookUrl::resolveHostsUsing(null);
});

it('checks the host of each S3 request, not only the endpoint', function () {
    $storage = new S3Storage;
    $storage->setRawAttributes([
        'region' => 'us-east-1',
        'bucket' => 'backups',
        'endpoint' => 'http://storage.example.com:9000',
        'use_path_style_endpoint' => false,
    ]);

    $messages = [];
    try {
        $storage->filesystem()->files();
    } catch (Throwable $exception) {
        for ($current = $exception; $current !== null; $current = $current->getPrevious()) {
            $messages[] = $current->getMessage();
        }
    }

    expect(implode("\n", $messages))->toContain('Refused the request to http://backups.storage.example.com:9000');
});

it('pins the host of each request and turns off redirects', function () {
    $sent = null;
    $handler = SafeWebhookUrl::pinEachRequestMiddleware()(function ($request, array $options) use (&$sent) {
        $sent = $options;

        return Create::promiseFor(null);
    });

    SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => ['93.184.216.34']);
    $handler(new Request('GET', 'https://backups.storage.example.com/?list-type=2'), ['allow_redirects' => true])->wait();

    expect($sent['allow_redirects'])->toBeFalse()
        ->and($sent['curl'][CURLOPT_RESOLVE])->toBe(['backups.storage.example.com:443:93.184.216.34']);
});
