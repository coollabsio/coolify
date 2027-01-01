<?php

use App\Actions\Search\BuildSearchIndex;
use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Cache\RateLimiter as CacheRateLimiter;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Once;

it('updates project metadata through PHP and Go with matching permissions, cache and audit history', function () {
    $db = DB::connection()->getConfig();
    $redis = getenv('TEST_REDIS_URL');
    expect($db['driver'])->toBe('pgsql')
        ->and($db['database'])->toBe('coolify_testing')
        ->and($redis)->toBe('redis://127.0.0.1:'.config('database.redis.cache.port').'/1');

    $resetRequest = static function () {
        app('auth')->forgetGuards();
        app()->forgetScopedInstances();
        Once::flush();
    };

    // Each run owns a migrated schema and a Redis prefix. Do not replay a write
    // against the same project in both runtimes.
    $reference = [];
    foreach (['php', 'go'] as $runtime) {
        $resetRequest();
        $schema = 'laravel_go_'.bin2hex(random_bytes(8));
        DB::statement("CREATE SCHEMA $schema");
        $this->beforeApplicationDestroyed(fn () => DB::statement("DROP SCHEMA $schema CASCADE"));
        config([
            'database.connections.pgsql.search_path' => $schema,
            'database.redis.cache.url' => $redis,
            'app.maintenance.store' => 'array',
            'app.debug' => false,
            'constants.coolify.self_hosted' => true,
            'cache.default' => 'redis',
            'cache.prefix' => $schema.':',
        ]);
        DB::purge('pgsql');
        Cache::forgetDriver('redis');
        $limiter = new CacheRateLimiter(Cache::store('redis'));
        $limiter->for('api', RateLimiter::limiter('api'));
        RateLimiter::swap($limiter);
        expect(DB::scalar('SELECT current_schema()'))->toBe($schema);
        $this->artisan('migrate', ['--force' => true])->assertSuccessful();

        InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
        $team = Team::factory()->create(['name' => 'Store']);
        $root = Team::factory()->create(['id' => 0]);
        $admin = User::factory()->create(['name' => 'Ada', 'email' => 'ada@example.test']);
        $admin->teams()->attach($team, ['role' => 'admin']);
        $member = User::factory()->create(['name' => 'Alex', 'email' => 'alex@example.test']);
        $member->teams()->attach($root, ['role' => 'owner']);
        $scope = ['scope' => 'project', 'uuid' => 'store'];
        $member->teams()->attach($team, ['role' => 'member', 'access' => json_encode([$scope + ['levels' => ['read', 'write']]])]);
        $project = Project::factory()->create(['team_id' => $team->id, 'uuid' => 'store', 'name' => 'https://user@example.test', 'description' => 'Read https://user:pass@example.test and SSH://user@host/path']);
        Project::factory()->create(['team_id' => $team->id, 'uuid' => 'other', 'name' => 'Other']);
        Project::factory()->create(['team_id' => 0, 'uuid' => 'root', 'name' => 'Root']);
        $write = $admin->createToken('writer', ['write'], teamId: $team->id)->plainTextToken;
        $read = $admin->createToken('reader', ['read'], teamId: $team->id)->plainTextToken;
        $excess = $member->createToken('excess', ['write'], teamId: $team->id)->plainTextToken;
        $scoped = $member->createToken('scoped', ['write'], teamId: $team->id);
        $scoped->accessToken->update(['scopes' => [$scope]]);
        $child = $admin->createToken('child', ['write'], teamId: $team->id);
        $child->accessToken->update(['scopes' => [['scope' => 'environment', 'uuid' => $project->environments()->sole()->uuid]]]);

        $go = function ($path, $headers, $body) use ($db, $schema, $redis) {
            return Process::timeout(15)->env([
                'APP_ENV' => 'testing',
                'APP_KEY' => config('app.key'),
                'LARAVEL_GO_TEST_SCHEMA' => $schema,
                'DB_CONNECTION' => 'pgsql',
                'DB_READ_HOST' => '',
                'QUEUE_CONNECTION' => 'redis',
                'MAIL_MAILER' => 'array',
                'REDIS_URL' => '',
                'REDIS_DB' => '0',
                'COOLIFY_API_EFFECTS' => 'true',
                'COOLIFY_PROJECT_WRITES' => 'true',
                'COOLIFY_CACHE_URL' => $redis,
                'REDIS_PREFIX' => config('database.redis.options.prefix'),
                'CACHE_DRIVER' => 'redis',
                'CACHE_PREFIX' => config('cache.prefix'),
                'DATABASE_URL' => sprintf('postgres://%s:%s@%s:%s/%s?search_path=%s',
                    rawurlencode($db['username']), rawurlencode($db['password']),
                    $db['host'], $db['port'], $db['database'], $schema),
                'COOLIFY_ROOT' => base_path(),
                'COOLIFY_CLOUD' => 'false',
            ])->input(json_encode(['method' => 'PATCH', 'path' => $path, 'headers' => $headers, 'body' => $body], JSON_THROW_ON_ERROR))
                ->start([getenv('LARAVEL_GO_COOLIFY'), 'api', '--request']);
        };

        $headers = ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'User-Agent' => 'CoolifyParity/1'];
        $path = '/api/v1/projects/store';
        $cache = BuildSearchIndex::cacheKey($team->id);
        $otherCache = BuildSearchIndex::cacheKey(0);
        Cache::put($otherCache, 'root', 300);
        $cases = [
            [null, 'store', ['name' => 'Denied'], 401],
            [$read, 'store', ['name' => 'Denied'], 403],
            [$excess, 'store', ['name' => 'Denied'], 403],
            [$child->plainTextToken, 'store', ['name' => 'Denied'], 403],
            [$scoped->plainTextToken, 'other', ['name' => 'Denied'], 404],
            [$write, 'root', ['name' => 'Denied'], 404],
            [$write, 'missing', ['name' => 'Denied'], 404],
            [$write, 'store', ['name' => 'xy', 'team_id' => 0], 422],
            [$write, 'store', ['name' => '<tag>', 'description' => str_repeat('a', 256)], 422],
            [$write, 'store', ['name' => ['invalid'], 'description' => false], 422],
            [$write, 'store', ['name' => '  Store 2  '], 201],
            [$write, 'store', ['name' => 'Store 2'], 201],
            [$scoped->plainTextToken, 'store', ['description' => null], 201],
            [$write, 'store', ['name' => 'HTTPS://one:two@example.test', 'description' => str_repeat('界', 255)], 201],
            [$write, 'store', ['name' => null], 422],
            [$write, 'store', ['description' => 'Available', 'name' => 'Updated'], 201],
        ];
        foreach ($cases as $index => [$token, $uuid, $body, $status]) {
            $resetRequest();
            $url = "/api/v1/projects/$uuid";
            $requestHeaders = $token ? $headers + ['Authorization' => 'Bearer '.$token] : $headers;
            Cache::put($cache, 'cached', 300);
            $old = '2020-01-01 00:00:00';
            DB::table('projects')->update(['updated_at' => $old]);
            $before = DB::table('projects')->orderBy('id')->get()->all();
            $count = AuditEvent::where('event', 'api.project.updated')->count();
            if ($runtime === 'php') {
                $response = $this->patchJson($url, $body, $requestHeaders)->assertStatus($status);
                $json = $response->json();
            } else {
                $result = $go($url, $requestHeaders, $body)->wait();
                $this->assertTrue($result->successful(), "Go failed on case $index");
                $this->assertSame('', $result->errorOutput(), "Go side effect failure on case $index");
                $response = json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
                $this->assertSame($status, $response['status'], "Go case $index");
                $json = json_decode($response['body'], true, flags: JSON_THROW_ON_ERROR);
            }
            $rows = DB::table('projects')->orderBy('id')->get()->all();
            $events = AuditEvent::where('event', 'api.project.updated')->orderBy('id')->get();
            $changed = $status === 201 && $body !== ['name' => 'Store 2']; // Repeating the rename is a no-op.
            expect($rows[1])->toEqual($before[1])
                ->and($rows[2])->toEqual($before[2])
                ->and(Cache::has($cache))->toBe(! $changed)
                ->and(Cache::get($otherCache))->toBe('root')
                ->and($events)->toHaveCount($count + (int) $changed);
            if (! $changed) {
                expect($rows)->toEqual($before);
            } else {
                expect($rows[0]->updated_at)->toBeGreaterThan($old)
                    ->and($rows[0]->team_id)->toBe($team->id)
                    ->and($rows[0]->created_at)->toBe($before[0]->created_at)
                    ->and($json)->toEqual(['name' => $rows[0]->name, 'uuid' => 'store', 'description' => $rows[0]->description]);
            }
            $outcome = [$json, $rows[0]->name, $rows[0]->description];
            if ($runtime === 'php') {
                $reference[$index] = $outcome;
            } else {
                $this->assertEquals($reference[$index], $outcome, "PATCH case $index");
            }
        }
        expect($events->first()->changes['name']['old'])->toBe('https://example.test')
            ->and(AuditEvent::where('event', 'api.auth.policy_denied')->sole()->actor_token_id)->toBe($child->accessToken->id);
        // Compare decrypted changes and actor details, including denial records.
        $history = AuditEvent::where('source', 'api')->orderBy('id')->get()
            ->map(fn (AuditEvent $event) => $event->except(['id', 'created_at']))->all();
        if ($runtime === 'php') {
            $phpHistory = $history;
        } else {
            $this->assertEquals($phpHistory, $history);
        }
    }

    // Two independent Go writers must not overwrite an omitted field.
    $headers['Authorization'] = 'Bearer '.$write;
    $rename = $go($path, $headers, ['name' => 'Concurrent']);
    $describe = $go($path, $headers, ['description' => 'Still here']);
    foreach ([$rename, $describe] as $pending) {
        $result = $pending->wait();
        expect($result->successful())->toBeTrue()
            ->and(json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR)['status'])->toBe(201);
    }

    // Switching the route back to PHP preserves both committed edits.
    $resetRequest();
    $this->withToken($read)->getJson($path)->assertOk()
        ->assertJsonPath('name', 'Concurrent')->assertJsonPath('description', 'Still here');
    $resetRequest();
    $this->withToken($write)->patchJson($path, ['name' => 'Back on PHP'])->assertCreated()
        ->assertJsonPath('name', 'Back on PHP')->assertJsonPath('description', 'Still here');

    // Disconnect only the disposable writer during COMMIT. A retry in either
    // runtime would also fire this deferred trigger and advance the sequence.
    DB::unprepared(<<<'SQL'
        CREATE SEQUENCE commit_attempts;
        CREATE FUNCTION disconnect_writer() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN
            PERFORM nextval('commit_attempts');
            PERFORM pg_terminate_backend(pg_backend_pid());
            RETURN NEW;
        END;
        $$;
        CREATE CONSTRAINT TRIGGER fail_commit AFTER UPDATE ON projects
        DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION disconnect_writer();
        SQL);
    $count = AuditEvent::where('event', 'api.project.updated')->count();
    Cache::put($cache, 'stale', 300);
    $result = $go($path, $headers, ['name' => 'Interrupted'])->wait();
    $response = json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
    expect($response['status'])->toBe(503)
        ->and(DB::scalar('SELECT last_value FROM commit_attempts WHERE is_called'))->toBe(1)
        ->and(Cache::has($cache))->toBeFalse()
        ->and(AuditEvent::where('event', 'api.project.updated')->count())->toBe($count);
    $resetRequest();
    $this->withToken($read)->getJson($path)->assertOk()->assertJsonPath('name', 'Back on PHP');
})->skip(! getenv('LARAVEL_GO_COOLIFY') || ! getenv('TEST_REDIS_URL'), 'Requires scripts/test-laravel-go.');
