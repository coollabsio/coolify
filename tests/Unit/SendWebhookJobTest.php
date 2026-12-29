<?php

use App\Jobs\SendWebhookJob;
use Illuminate\Support\Facades\Http;
use Tests\TestCase;

uses(TestCase::class);

it('sends webhook to valid URLs', function () {
    Http::fake(['*' => Http::response('ok', 200)]);

    $job = new SendWebhookJob(
        payload: ['event' => 'test'],
        webhookUrl: 'https://example.com/webhook'
    );

    $job->handle();

    Http::assertSent(function ($request) {
        return $request->url() === 'https://example.com/webhook';
    });
});

it('blocks webhook to loopback address', function () {
    Http::fake();

    $job = new SendWebhookJob(
        payload: ['event' => 'test'],
        webhookUrl: 'http://127.0.0.1/admin'
    );

    $job->handle();

    Http::assertNothingSent();
});

it('blocks webhook to cloud metadata endpoint', function () {
    Http::fake();

    $job = new SendWebhookJob(
        payload: ['event' => 'test'],
        webhookUrl: 'http://169.254.169.254/'
    );

    $job->handle();

    Http::assertNothingSent();
});

it('blocks webhook to IPv4-mapped IPv6 link-local endpoint', function () {
    Http::fake();

    $job = new SendWebhookJob(
        payload: ['event' => 'test'],
        webhookUrl: 'http://[::ffff:169.254.169.254]/'
    );

    $job->handle();

    Http::assertNothingSent();
});

it('blocks webhook to localhost', function () {
    Http::fake();

    $job = new SendWebhookJob(
        payload: ['event' => 'test'],
        webhookUrl: 'http://localhost/internal-api'
    );

    $job->handle();

    Http::assertNothingSent();
});

it('delivers a message that a release without the authorization header queued', function () {
    Http::fake(['*' => Http::response('ok', 200)]);
    $payload = serialize(new SendWebhookJob(['event' => 'test'], 'https://example.com/webhook'));
    // That release had one property less.
    $older = preg_replace('/s:19:"authorizationHeader";N;/', '', $payload, 1);
    $older = preg_replace_callback('/^(O:\d+:"[^"]+":)(\d+):/', fn (array $match) => $match[1].($match[2] - (int) ($older !== $payload)).':', $older);

    unserialize($older)->handle();

    Http::assertSent(fn ($request) => $request->url() === 'https://example.com/webhook'
        && $request['event'] === 'test'
        && ! $request->hasHeader('Authorization'));
});
