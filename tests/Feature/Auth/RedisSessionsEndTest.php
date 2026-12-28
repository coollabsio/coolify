<?php

use App\Actions\Team\DeleteTeam;
use App\Jobs\EndRedisSessionsJob;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Redis;
use Illuminate\Support\Facades\Session;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    $url = getenv('TEST_REDIS_URL');
    if (! $url || ! extension_loaded('redis')) {
        $this->markTestSkipped('Set TEST_REDIS_URL to a disposable Redis.');
    }
    // The [ is a wildcard of the Redis key search.
    $this->redisPrefix = 'sessions_['.Str::random(12).']_';
    config([
        'database.redis.client' => 'phpredis',
        'database.redis.options.prefix' => $this->redisPrefix,
        'database.redis.default' => ['url' => $url],
        'database.redis.unreachable' => ['host' => '127.0.0.1', 'port' => 1],
        'cache.prefix' => 'cache_',
        'session.driver' => 'redis',
        'session.connection' => null,
    ]);
    app()->forgetInstance('redis');
    Redis::clearResolvedInstances();
    app('session')->forgetDrivers();

    InstanceSettings::forceCreate(['id' => 0]);
});

/**
 * Signs in on a new device and returns the id of its session.
 */
function redisSessionOf(User $user): string
{
    $session = app('session')->driver();
    $session->flush();
    $session->setId(Str::random(40));
    $session->put(Auth::guard('web')->getName(), $user->id);
    $session->put('currentTeam', $user->teams()->first());
    $session->save();
    $id = $session->getId();

    // The change of the test comes from another device, which is not signed in.
    $session->flush();
    $session->setId(Str::random(40));
    Auth::forgetGuards();

    return $id;
}

function redisSessionExists(string $id): bool
{
    return Session::getHandler()->read($id) !== '';
}

it('signs the user out on all devices when the password changes, and nobody else', function () {
    $user = User::factory()->create();
    $devices = [redisSessionOf($user), redisSessionOf($user)];
    $otherUser = redisSessionOf(User::factory()->create());
    Redis::connection()->set('cache_'.Str::random(40), 'not a session');
    expect(array_map(redisSessionExists(...), [...$devices, $otherUser]))->toBe([true, true, true]);

    $user->update(['password' => Hash::make('New-Password-123!')]);

    expect(array_map(redisSessionExists(...), [...$devices, $otherUser]))->toBe([false, false, true]);
});

it('signs the other members out when their team is deleted, after the database commits', function () {
    $owner = User::factory()->create();
    $member = User::factory()->create();
    $team = Team::factory()->create(['personal_team' => false]);
    $team->members()->attach($owner, ['role' => 'owner']);
    $team->members()->attach($member, ['role' => 'member']);
    $ownerSession = redisSessionOf($owner);
    $memberSession = redisSessionOf($member);

    DB::beginTransaction();
    app(DeleteTeam::class)->handle($team, $owner);
    expect(redisSessionExists($memberSession))->toBeTrue();
    DB::commit();

    expect(redisSessionExists($memberSession))->toBeFalse()
        ->and(redisSessionExists($ownerSession))->toBeTrue();
});

it('deletes the team while Redis is unreachable, and signs each member out with a queued retry', function () {
    $owner = User::factory()->create();
    $members = User::factory()->count(2)->create();
    $team = Team::factory()->create(['personal_team' => false]);
    $team->members()->attach($owner, ['role' => 'owner']);
    $team->members()->attach($members, ['role' => 'member']);
    $memberSessions = $members->map(redisSessionOf(...))->all();
    Queue::fake([EndRedisSessionsJob::class]);

    $store = Session::getHandler()->getCache()->getStore();
    $store->setConnection('unreachable');
    app(DeleteTeam::class)->handle($team, $owner);
    $store->setConnection('default');

    expect(Team::find($team->id))->toBeNull()
        ->and(array_map(redisSessionExists(...), $memberSessions))->toBe([true, true]);

    Queue::pushed(EndRedisSessionsJob::class)->each(fn (EndRedisSessionsJob $job) => $job->handle());

    expect(array_map(redisSessionExists(...), $memberSessions))->toBe([false, false]);
});

it('saves the new password while Redis and the queue are both unreachable', function () {
    $user = User::factory()->create();
    // The sync queue of the tests runs the retry at once, so the push fails too.
    Session::getHandler()->getCache()->getStore()->setConnection('unreachable');

    $user->update(['password' => Hash::make('New-Password-123!')]);

    expect(Hash::check('New-Password-123!', $user->fresh()->password))->toBeTrue();
});
