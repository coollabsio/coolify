<?php

use App\Jobs\PurgeMovedV4ResourcesJob;
use App\Models\ClusterMove;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\User;
use App\Notifications\Node\ClusterMoveDnsPending;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Queue::fake();
    Notification::fake();
    fakeRemoteProcesses(['*' => Process::result()]);
    $this->travelTo('2026-12-01 12:00:00');
    $owner = User::factory()->create();
    $this->team = $owner->teams()->firstOrFail();
    $this->team->discordNotificationSettings()->update(['discord_enabled' => true, 'discord_webhook_url' => 'https://discord.example/webhook', 'server_unreachable_discord_notifications' => true]);
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id]);
    $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $this->database = StandalonePostgresql::create([
        'name' => 'pg', 'image' => 'postgres:16-alpine', 'postgres_user' => 'postgres', 'postgres_password' => 'password', 'postgres_db' => 'postgres',
        'environment_id' => $environment->id, 'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass(),
    ]);
});

/** A move completed now: the v4 resource is kept 7 days, and the v4 proxy forwards its domains when $forwarding. */
function completedMove(StandalonePostgresql $database, bool $forwarding, array $attributes = []): ClusterMove
{
    return ClusterMove::query()->create([
        'uuid' => (string) str()->uuid(), 'team_id' => $database->team()->id,
        'source_type' => $database->getMorphClass(), 'source_id' => $database->id, 'source_uuid' => $database->uuid, 'source_name' => $database->name,
        'status' => ClusterMove::COMPLETED, 'completed_at' => now(), 'purge_after' => now()->addDays(ClusterMove::KEEP_DAYS),
        'forward_started_at' => now(), 'forward_ended_at' => $forwarding ? null : now(),
        ...$attributes,
    ]);
}

it('deletes the moved v4 resource after 7 days, or waits up to 30 days while the v4 proxy forwards its domains', function (bool $forwarding, array $runAfterDays, array $attributes, string $status, array $notifications) {
    $move = completedMove($this->database, $forwarding, $attributes);
    $start = now();

    foreach ($runAfterDays as $days) {
        $this->travelTo($start->copy()->addDays($days)->addMinute());
        (new PurgeMovedV4ResourcesJob)->handle();
    }

    expect($move->refresh()->status)->toBe($status)
        ->and($this->database->fresh()?->trashed() ?? true)->toBe($status === ClusterMove::PURGED)
        ->and(Notification::sent($this->team, ClusterMoveDnsPending::class)->pluck('kind')->all())->toBe($notifications);
    if ($status === ClusterMove::PURGED) {
        expect($move->hasActiveForward())->toBeFalse();
    }
})->with([
    'no forward, before 7 days' => [false, [6], [], ClusterMove::COMPLETED, []],
    'no forward, after 7 days' => [false, [7], [], ClusterMove::PURGED, []],
    'forward, after 7 days: kept, one notification' => [true, [7, 8], [], ClusterMove::COMPLETED, [ClusterMoveDnsPending::DELETE_POSTPONED]],
    'forward, 2 days before the last day' => [true, [7, 28, 29], [], ClusterMove::COMPLETED, [ClusterMoveDnsPending::DELETE_POSTPONED, ClusterMoveDnsPending::DELETE_SOON]],
    'forward, after 30 days' => [true, [7, 28, 30], [], ClusterMove::PURGED, [ClusterMoveDnsPending::DELETE_POSTPONED, ClusterMoveDnsPending::DELETE_SOON]],
    'forward, copied certificates expire in 14 days' => [true, [2, 3], ['certificates_expire_at' => '2026-12-17 12:00:00'], ClusterMove::COMPLETED, [ClusterMoveDnsPending::CERTIFICATES_EXPIRE]],
    'forward, copied certificates expire later' => [true, [2], ['certificates_expire_at' => '2027-02-01 12:00:00'], ClusterMove::COMPLETED, []],
]);

it('deletes the v4 resource at the next run after the user stops forwarding', function () {
    $move = completedMove($this->database, true);
    $this->travel(10)->days();
    (new PurgeMovedV4ResourcesJob)->handle();
    expect($move->refresh()->status)->toBe(ClusterMove::COMPLETED);

    $move->update(['forward_ended_at' => now()]);
    (new PurgeMovedV4ResourcesJob)->handle();

    expect($move->refresh()->status)->toBe(ClusterMove::PURGED)
        ->and($this->database->fresh()?->trashed() ?? true)->toBeTrue();
});
