<?php

use App\Models\InstanceSettings;
use App\Models\User;
use App\Notifications\TransactionalEmails\ResetPassword;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Queue\CallQueuedClosure;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Password;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');

    InstanceSettings::query()->forceCreate([
        'id' => 0,
        'smtp_enabled' => true,
        'smtp_from_address' => 'coolify@example.com',
        'smtp_host' => '127.0.0.1',
        'smtp_port' => 1025,
    ]);
    Once::flush();
    Notification::fake();

    $this->user = User::factory()->create(['email' => 'known@example.com']);
});

it('answers a reset link request the same for known, repeated and unknown addresses', function () {
    $answers = [];
    foreach (['known@example.com', 'known@example.com', 'unknown@example.com'] as $index => $email) {
        $response = $this->withServerVariables(['REMOTE_ADDR' => '203.0.113.'.($index + 1)])
            ->postJson('/forgot-password', ['email' => $email]);
        $answers[] = [$response->getStatusCode(), $response->getContent()];
    }

    expect($answers[0][0])->toBe(200)
        ->and($answers[1])->toBe($answers[0])
        ->and($answers[2])->toBe($answers[0]);

    Notification::assertSentToTimes($this->user, ResetPassword::class, 1);
    Notification::assertCount(1);
});

it('shows the reset link request of an unknown address as sent in the browser form', function () {
    $this->from('/forgot-password')
        ->post('/forgot-password', ['email' => 'unknown@example.com'])
        ->assertRedirect('/forgot-password')
        ->assertSessionHasNoErrors()
        ->assertSessionHas('status', __('passwords.sent'));

    Notification::assertNothingSent();
});

it('answers a reset link request before it sends the mail, so a mail error does not show', function () {
    Queue::fake();
    Password::shouldReceive('broker')->never();

    $this->postJson('/forgot-password', ['email' => 'known@example.com'])
        ->assertOk()
        ->assertExactJson(['message' => __('passwords.sent')]);

    Queue::assertPushed(CallQueuedClosure::class, 1);
});
