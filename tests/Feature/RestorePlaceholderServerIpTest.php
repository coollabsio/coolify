<?php

use App\Jobs\CheckRestoredServerIpJob;
use App\Jobs\ServerConnectionCheckJob;
use App\Livewire\Server\Show;
use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\NotificationThrottle;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Subscription;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Server\Unreachable;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Exceptions;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Bus::fake([CheckRestoredServerIpJob::class]);
    config(['constants.coolify.self_hosted' => false]);
    $this->team = Team::factory()->create();
    $this->subscription = Subscription::factory()->create([
        'team_id' => $this->team->id,
        'stripe_subscription_id' => 'sub_1',
        'stripe_invoice_paid' => true,
    ]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'ip' => '203.0.113.10']);
});

function parkServerAfterSubscriptionEnded(Team $team, Subscription $subscription, Server $server): void
{
    $team->subscriptionEnded($subscription);
    $server->newQuery()->whereKey($server->id)->update(['updated_at' => now()->subDays(8)]);
    test()->artisan('cleanup:unreachable-servers')->assertSuccessful();
    $server->refresh();
}

it('restores the real IP when the subscription is paid again after the cleanup replaced it', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);
    expect($this->server->ip)->toBe(Server::PLACEHOLDER_IP)
        ->and($this->server->ip_previous)->toBe('203.0.113.10');

    $this->subscription->fresh()->update(['stripe_invoice_paid' => true, 'stripe_subscription_id' => 'sub_2']);

    $this->server->refresh();
    expect($this->server->ip)->toBe('203.0.113.10')
        ->and($this->server->ip_previous)->toBe('203.0.113.10')
        ->and($this->server->validation_logs)->toBeNull();
});

it('restores the real IP when the team pays through a new subscription row', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);

    Subscription::factory()->create(['team_id' => $this->team->id, 'stripe_invoice_paid' => true]);

    expect($this->server->fresh()->ip)->toBe('203.0.113.10');
});

it('keeps the placeholder while the subscription does not pay', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);

    $this->subscription->fresh()->update(['stripe_customer_id' => 'cus_other']);

    expect($this->server->fresh()->ip)->toBe(Server::PLACEHOLDER_IP);
    Bus::assertNotDispatched(CheckRestoredServerIpJob::class);
});

it('does not touch a provider server that never had a real IP', function () {
    $provisioning = Server::factory()->create(['team_id' => $this->team->id, 'ip' => Server::PLACEHOLDER_IP]);
    $this->team->subscriptionEnded($this->subscription);

    $this->subscription->fresh()->update(['stripe_invoice_paid' => true]);

    $provisioning->refresh();
    expect($provisioning->ip)->toBe(Server::PLACEHOLDER_IP)
        ->and($provisioning->restorablePreviousIp())->toBeNull();
});

it('does not restore an IP that another server now uses on the same SSH port', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);
    Server::factory()->create(['team_id' => Team::factory()->create()->id, 'ip' => '203.0.113.10', 'port' => $this->server->port]);

    $this->subscription->fresh()->update(['stripe_invoice_paid' => true]);

    expect($this->server->fresh()->ip)->toBe(Server::PLACEHOLDER_IP);
});

it('keeps an IP that was saved after the server was loaded', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);
    $stale = Server::query()->findOrFail($this->server->id);
    Server::query()->whereKey($this->server->id)->update(['ip' => '198.51.100.20', 'validation_logs' => 'new log']);

    expect($stale->restorePreviousIp())->toBeFalse();

    $server = $this->server->fresh();
    expect($server->ip)->toBe('198.51.100.20')
        ->and($server->validation_logs)->toBe('new log');
});

it('tells the user how to fix a skipped placeholder server', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);

    $result = $this->server->validateConnection();

    expect($result['uptime'])->toBeFalse()
        ->and($result['error'])->toContain('placeholder')
        ->and($result['error'])->toContain('Restore previous IP');
});

it('restores the previous IP from the server page', function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));
    config(['cache.default' => 'array', 'session.driver' => 'array']);
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);
    $this->server->forceFill(['ip' => Server::PLACEHOLDER_IP])->save();
    NotificationThrottle::record($this->server, Unreachable::class);

    Livewire::test(Show::class, ['server_uuid' => $this->server->uuid])
        ->assertSee('IP address replaced')
        ->call('restorePreviousIp')
        ->assertSet('ip', '203.0.113.10')
        ->assertDispatched('init')
        ->assertDispatched('server-validation-started');

    expect($this->server->fresh()->ip)->toBe('203.0.113.10')
        ->and(AuditEvent::query()->where('event', 'ui.server.updated')->get()->pluck('changes.ip')->filter()->last())
        ->toBe(['old' => Server::PLACEHOLDER_IP, 'new' => '203.0.113.10']);
});

it('checks the server after an automatic restore', function () {
    Queue::fake();
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);

    $this->subscription->fresh()->update(['stripe_invoice_paid' => true]);

    Bus::assertDispatched(CheckRestoredServerIpJob::class, fn ($job) => $job->server->is($this->server));
});

it('restores the other servers when the restore of one server fails', function () {
    $otherServer = Server::factory()->create(['team_id' => $this->team->id, 'ip' => '203.0.113.11']);
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);
    $otherServer->newQuery()->whereKey($otherServer->id)->update(['ip' => Server::PLACEHOLDER_IP, 'ip_previous' => '203.0.113.11']);
    Exceptions::fake();
    DB::beforeExecuting(function (string $query, array $bindings) {
        if (str_starts_with($query, 'update "servers"') && in_array('203.0.113.10', $bindings)) {
            throw new RuntimeException('restore failed');
        }
    });

    $this->subscription->fresh()->update(['stripe_invoice_paid' => true]);

    expect($this->server->fresh()->ip)->toBe(Server::PLACEHOLDER_IP)
        ->and($otherServer->fresh()->ip)->toBe('203.0.113.11');
    Bus::assertDispatchedTimes(CheckRestoredServerIpJob::class, 1);
    Exceptions::assertReported(fn (RuntimeException $e) => $e->getMessage() === 'restore failed');
});

it('shows a hint when the restored IP does not connect', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);
    $this->server->restorePreviousIp();
    $this->server->settings->update(['is_reachable' => false]);
    $this->server->unreachable_count = 3;
    $this->server->save();
    Bus::fake([ServerConnectionCheckJob::class]);

    (new CheckRestoredServerIpJob($this->server))->handle();

    expect($this->server->fresh()->validation_logs)->toContain('cannot connect to it');
});

it('leaves no hint when the restored IP connects', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);
    $this->server->restorePreviousIp();
    $this->server->settings->update(['is_reachable' => true]);
    $this->server->unreachable_count = 0;
    $this->server->save();
    Bus::fake([ServerConnectionCheckJob::class]);

    (new CheckRestoredServerIpJob($this->server))->handle();

    expect($this->server->fresh()->validation_logs)->toBeNull();
});

it('leaves no hint when the restored server is disabled', function () {
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);
    $this->server->restorePreviousIp();
    $this->server->settings->update(['force_disabled' => true]);

    (new CheckRestoredServerIpJob($this->server))->handle();

    expect($this->server->fresh()->validation_logs)->toBeNull();
});

it('resets the stale unreachable count when the restored IP connects', function () {
    Storage::fake('ssh-keys');
    $this->server->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    parkServerAfterSubscriptionEnded($this->team, $this->subscription, $this->server);
    $this->server->restorePreviousIp();
    $this->server->settings->update(['is_reachable' => false, 'force_disabled' => false]);
    $this->server->unreachable_count = 3;
    $this->server->save();
    fakeRemoteProcesses([
        '*docker version --format json*' => Process::result('{"Server":{"Version":"29.4.3"}}'),
        '*docker compose version --short*' => Process::result('2.32.4'),
    ]);

    (new CheckRestoredServerIpJob($this->server->fresh()))->handle();

    $server = $this->server->fresh();
    expect($server->unreachable_count)->toBe(0)
        ->and((bool) $server->settings->is_reachable)->toBeTrue()
        ->and($server->validation_logs)->toBeNull();
});
