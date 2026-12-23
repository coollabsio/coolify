<?php

use App\Actions\ApiToken\NotifyFailingApiToken;
use App\Jobs\SendWebhookJob;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use App\Notifications\ApiTokenFailingNotification;
use App\Notifications\Channels\WebhookChannel;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

it('captures the same token failure webhook and suppresses duplicate alerts across runtimes', function () {
    $redis = getenv('TEST_REDIS_URL');
    expect($redis)->toBe('redis://127.0.0.1:'.config('database.redis.cache.port').'/1');
    config([
        'database.redis.cache.url' => $redis,
        'cache.default' => 'redis',
        'cache.prefix' => 'alert:'.bin2hex(random_bytes(8)).':',
        'api.failed_request_rate_limit' => 17,
    ]);
    Cache::forgetDriver('redis');
    Notification::fake();
    Queue::fake();
    InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.invalid']);
    $team = Team::factory()->create();
    $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://capture.invalid/']);
    $user = User::factory()->create();
    $user->teams()->attach($team, ['role' => 'owner']);
    $name = "Deploy 'A' & 🚀";
    $last = 'PATCH /api/v1/projects/store → 403';
    $php = $user->createToken($name, ['read'], teamId: $team->id)->accessToken;
    $go = $user->createToken($name, ['read'], teamId: $team->id)->accessToken;

    NotifyFailingApiToken::run($php, $last);
    $notice = Notification::sent($team, ApiTokenFailingNotification::class)->sole();
    (new WebhookChannel)->send($team, $notice);
    $job = Queue::pushed(SendWebhookJob::class)->sole();
    expect($job->payload['event'])->toBe('api_token_failing')
        ->and($job->settings->team_id)->toBe($team->id);

    $result = Process::path(base_path('backend'))->timeout(120)->env([
        'LARAVEL_GO_TOKEN_ALERT' => json_encode([
            'prefix' => config('database.redis.options.prefix').config('cache.prefix'),
            'phpTokenID' => $php->id,
            'alert' => [
                'tokenID' => $go->id, 'teamID' => $team->id, 'name' => $name,
                'failedRequests' => 17, 'lastRequest' => $last, 'baseURL' => 'https://coolify.invalid',
            ],
            'payload' => $job->payload,
        ], JSON_THROW_ON_ERROR),
    ])->run(['go', 'test', '-count=1', '-run', '^TestPHPTokenWebhook$', './internal/notifications']);
    $this->assertTrue($result->successful(), $result->output().$result->errorOutput());
    expect(Cache::get('api-token-failing-notified:'.$go->id))->toBeTrue();
    NotifyFailingApiToken::run($go, $last);
    expect(Notification::sent($team, ApiTokenFailingNotification::class))->toHaveCount(1);
})->skip(! getenv('TEST_REDIS_URL'), 'Requires scripts/test-laravel-go.');
