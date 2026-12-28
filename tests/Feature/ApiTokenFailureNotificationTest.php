<?php

use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use App\Notifications\ApiTokenFailingNotification;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['api.failed_request_rate_limit' => 1, 'app.maintenance.store' => 'array']);
    Notification::fake();
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $this->team = Team::factory()->create();
    $this->team->webhookNotificationSettings->update(['webhook_enabled' => true]);
    $user = User::factory()->create();
    $user->teams()->attach($this->team, ['role' => 'owner']);
    $this->token = $user->createToken('deploy only', ['deploy'], teamId: $this->team->id)->plainTextToken;
});

it('alerts the team of a failing token once a day', function () {
    $this->travelTo('2026-03-04 00:00:00');
    $this->withToken($this->token)->getJson('/api/v1/projects/project-1')->assertForbidden();

    $payload = Notification::sent($this->team, ApiTokenFailingNotification::class)->sole()->toWebhook();
    expect($payload['last_request'])->toBe('GET /api/v1/projects/project-1 → 403')
        ->and($payload['token_name'])->toBe('deploy only')
        ->and($payload['failed_requests'])->toBe(1);

    $this->travelTo('2026-03-04 23:00:00');
    $this->withToken($this->token)->getJson('/api/v1/version')->assertForbidden();
    Notification::assertSentToTimes($this->team, ApiTokenFailingNotification::class, 1);

    $this->travelTo('2026-03-05 01:00:00');
    $this->withToken($this->token)->getJson('/api/v1/version')->assertForbidden();
    Notification::assertSentToTimes($this->team, ApiTokenFailingNotification::class, 2);
});

it('alerts nobody about an unknown token', function () {
    $this->withToken('999999|unknown')->getJson('/api/v1/version')->assertUnauthorized();

    Notification::assertNothingSent();
});
