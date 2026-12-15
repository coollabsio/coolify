<?php

use App\Jobs\SendMessageToDiscordJob;
use App\Jobs\SendMessageToSlackJob;
use App\Jobs\SendWebhookJob;
use App\Models\InstanceSettings;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\SlackMessage;
use App\Rules\SafeWebhookUrl;
use App\Services\InfisicalService;
use App\Services\VaultService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;

uses(RefreshDatabase::class);

const HTTP_RESPONSE_BODY_LIMIT_BYTES = 10 * 1024 * 1024;

afterEach(function () {
    SafeWebhookUrl::resolveHostsUsing(null);
});

/**
 * Each request to a host that a user chose gets a response body sink that takes at most 10 MiB, also after decoding.
 * cURL stops the transfer when the sink takes fewer bytes than it was given.
 */
it('limits the response body of a request to a host that a user chose', function (Closure $send) {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->firstOrCreate(['id' => 0]));
    SafeWebhookUrl::resolveHostsUsing(fn (): array => ['93.184.216.34']);
    $sinks = [];
    Http::fake(function ($request, array $options) use (&$sinks) {
        $sinks[] = $options['sink'] ?? null;

        return Http::response(['accessToken' => 'token']);
    });

    $send('https://93.184.216.34');

    expect($sinks)->not->toBeEmpty();
    foreach ($sinks as $sink) {
        expect($sink)->not->toBeNull();
        $sink->write(str_repeat('x', HTTP_RESPONSE_BODY_LIMIT_BYTES));

        expect($sink->write('x'))->toBe(0)
            ->and($sink->getSize())->toBe(HTTP_RESPONSE_BODY_LIMIT_BYTES);
    }
    // Every request has its own sink, so a retry or the Infisical fallback starts empty.
    expect(array_unique(array_map(spl_object_id(...), $sinks)))->toHaveCount(count($sinks));
})->with([
    'Vault token check' => [fn (string $url) => (new VaultService($url, 'token'))->validate()],
    'Vault secrets' => [fn (string $url) => (new VaultService($url, 'token'))->fetchSecrets('secret', 'app')],
    'Infisical token check' => [fn (string $url) => (new InfisicalService($url, 'id', 'secret'))->validate()],
    'Infisical secrets' => [fn (string $url) => (new InfisicalService($url, 'id', 'secret'))->fetchSecrets('project', 'dev')],
    'webhook notification' => [fn (string $url) => (new SendWebhookJob(['event' => 'test'], $url))->handle()],
    'Discord notification' => [fn (string $url) => (new SendMessageToDiscordJob(new DiscordMessage('Title', 'Description', DiscordMessage::infoColor()), $url))->handle()],
    'Slack notification' => [fn () => (new SendMessageToSlackJob(new SlackMessage('Title', 'Description'), 'https://hooks.slack.com/services/test'))->handle()],
    'Mattermost notification' => [fn (string $url) => (new SendMessageToSlackJob(new SlackMessage('Title', 'Description'), $url))->handle()],
]);
