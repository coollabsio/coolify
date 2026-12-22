<?php

use App\Events\ServerReachabilityChanged;
use App\Jobs\ServerConnectionCheckJob;
use App\Models\NotificationThrottle;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Notifications\Channels\EmailChannel;
use App\Notifications\Server\Reachable;
use App\Notifications\Server\Unreachable;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->team = Team::factory()->create();
    $this->team->emailNotificationSettings()->update([
        'use_instance_email_settings' => true,
        'server_unreachable_email_notifications' => true,
        'server_reachable_email_notifications' => true,
    ]);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);

    Notification::fake();
});

it('sends Unreachable notification when threshold reached and not yet notified', function () {
    $this->server->settings()->update(['is_reachable' => false]);
    $this->server->forceFill([
        'unreachable_count' => 2,
    ])->save();

    ServerReachabilityChanged::dispatch($this->server->fresh());

    Notification::assertSentTo($this->team, Unreachable::class);
    expect($this->server->fresh()->unreachable_notification_sent)->toBeTrue();
});

it('does not send Unreachable on first transient failure (count=1)', function () {
    $this->server->settings()->update(['is_reachable' => false]);
    $this->server->forceFill([
        'unreachable_count' => 1,
    ])->save();

    ServerReachabilityChanged::dispatch($this->server->fresh());

    Notification::assertNothingSent();
});

it('does not send Unreachable when already notified', function () {
    $this->server->settings()->update(['is_reachable' => false]);
    $this->server->forceFill([
        'unreachable_count' => 5,
    ])->save();
    NotificationThrottle::record($this->server, Unreachable::class);

    ServerReachabilityChanged::dispatch($this->server->fresh());

    Notification::assertNothingSent();
});

it('sends Reachable notification on recovery when previously notified', function () {
    $this->server->settings()->update(['is_reachable' => true]);
    $this->server->forceFill([
        'unreachable_count' => 0,
    ])->save();
    NotificationThrottle::record($this->server, Unreachable::class);

    $fresh = $this->server->fresh();
    expect($fresh->unreachable_notification_sent)->toBeTrue();
    expect((bool) $fresh->settings->is_reachable)->toBeTrue();

    ServerReachabilityChanged::dispatch($fresh);

    Notification::assertSentTo($this->team, Reachable::class);
    expect($this->server->fresh()->unreachable_notification_sent)->toBeFalse();
});

it('does not send Reachable when never notified', function () {
    $this->server->settings()->update(['is_reachable' => true]);
    $this->server->forceFill([
        'unreachable_count' => 0,
    ])->save();

    ServerReachabilityChanged::dispatch($this->server->fresh());

    Notification::assertNothingSent();
});

it('routes Unreachable notification through EmailChannel when email toggle is on', function () {
    $this->server->settings()->update(['is_reachable' => false]);
    $this->server->forceFill([
        'unreachable_count' => 2,
    ])->save();

    ServerReachabilityChanged::dispatch($this->server->fresh());

    Notification::assertSentTo($this->team, Unreachable::class, function ($notification, $channels) {
        return in_array(EmailChannel::class, $channels);
    });
});

it('starts the failure count again after a successful validation, so one failed check does not mark the server unreachable', function () {
    Sleep::fake();
    $privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server->update(['private_key_id' => $privateKey->id]);
    $this->server->settings()->update(['is_reachable' => false, 'is_usable' => false]);
    $this->server->forceFill(['unreachable_count' => 13])->save();

    Process::fake(['*' => Process::result(output: 'ok')]);
    $result = $this->server->fresh()->validateConnection();

    expect($result['error'])->toBeNull()
        ->and($this->server->fresh()->unreachable_count)->toBe(0);

    Notification::fake();
    Process::fake(['*' => Process::result(errorOutput: 'Connection timed out', exitCode: 255)]);
    (new ServerConnectionCheckJob($this->server->fresh()))->handle();

    $server = $this->server->fresh();
    expect($server->unreachable_count)->toBe(1)
        ->and((bool) $server->settings->is_reachable)->toBeTrue()
        ->and($server->unreachable_notification_sent)->toBeFalse();
    Notification::assertNotSentTo($this->team, Unreachable::class);
});

it('does not save other unsaved changes when a key probe resets the failure count', function () {
    $oldKey = PrivateKey::factory()->create(['team_id' => $this->team->id, 'private_key' => generateSSHKey('ed25519')['private']]);
    $newKey = PrivateKey::factory()->create(['team_id' => $this->team->id, 'private_key' => generateSSHKey('ed25519')['private']]);
    $this->server->update(['private_key_id' => $oldKey->id]);
    $this->server->forceFill(['unreachable_count' => 1])->save();

    Process::fake(['*' => Process::result(output: 'ok')]);
    $probe = clone $this->server->fresh();
    $probe->private_key_id = $newKey->id;
    $probe->setRelation('privateKey', $newKey);
    $result = $probe->validateConnection(justCheckingNewKey: true);

    $server = $this->server->fresh();
    expect($result['error'])->toBeNull()
        ->and($server->unreachable_count)->toBe(0)
        ->and($server->private_key_id)->toBe($oldKey->id);
});
