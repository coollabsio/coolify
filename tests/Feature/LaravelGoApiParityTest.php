<?php

use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Notifications\ApiTokenFailingNotification;
use Illuminate\Cache\RateLimiter as CacheRateLimiter;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Redis;
use Illuminate\Support\Once;
use Illuminate\Testing\TestResponse;

it('serves the same health, version and team-scoped project responses through PHP and Go', function () {
    // A second process cannot see the uncommitted fixtures of RefreshDatabase.
    // Use a private schema and never reset the database shared with other tests.
    $db = DB::connection()->getConfig();
    expect($db['driver'])->toBe('pgsql')
        ->and($db['database'])->toBe('coolify_testing');

    $schema = 'laravel_go_'.bin2hex(random_bytes(8));
    DB::statement("CREATE SCHEMA $schema");
    $this->beforeApplicationDestroyed(fn () => DB::statement("DROP SCHEMA $schema CASCADE"));
    config([
        'database.connections.pgsql.search_path' => $schema,
        'app.maintenance.store' => 'array',
        'app.debug' => false,
        'constants.coolify.self_hosted' => true,
        'constants.migration.is_migration_enabled' => true,
    ]);
    DB::purge('pgsql');
    expect(DB::scalar('SELECT current_schema()'))->toBe($schema);
    $this->artisan('migrate', ['--force' => true])->assertSuccessful();

    $dsn = sprintf('postgres://%s:%s@%s:%s/%s?search_path=%s',
        rawurlencode($db['username']), rawurlencode($db['password']),
        $db['host'], $db['port'], $db['database'], $schema,
    );

    $redis = getenv('TEST_REDIS_URL');
    if ($redis) {
        expect($redis)->toBe('redis://127.0.0.1:'.config('database.redis.cache.port').'/1');
        config([
            'database.redis.cache.url' => $redis,
            'database.redis.default.url' => 'redis://127.0.0.1:'.config('database.redis.cache.port').'/0',
            'cache.default' => 'redis',
            'cache.prefix' => $schema.':',
        ]);
        // PHPUnit boots the named API limiter with the array store.
        $limiter = new CacheRateLimiter(Cache::store('redis'));
        $limiter->for('api', RateLimiter::limiter('api'));
        RateLimiter::swap($limiter);
    }

    $headers = function (?string $token): array {
        $headers = ['Accept' => 'application/json', 'User-Agent' => 'CoolifyParity/1'];
        if ($token !== null) {
            $headers['Authorization'] = 'Bearer '.$token;
        }

        return $headers;
    };

    $phpRequest = function (string $path, ?string $token) use ($headers): TestResponse {
        app('auth')->forgetGuards();
        app()->forgetScopedInstances();
        Once::flush();

        return $this->getJson($path, $headers($token));
    };

    $goRequest = function (string $path, ?string $token) use ($headers, $dsn, $redis, $schema): array {
        $result = Process::timeout(15)->env([
            'APP_ENV' => 'testing',
            'LARAVEL_GO_TEST_SCHEMA' => $schema,
            'DB_CONNECTION' => 'pgsql',
            'DB_READ_HOST' => '',
            'QUEUE_CONNECTION' => 'redis',
            'MAIL_MAILER' => 'array',
            'REDIS_URL' => '',
            'REDIS_DB' => '0',
            'COOLIFY_API_EFFECTS' => $redis ? 'true' : 'false',
            'COOLIFY_CACHE_URL' => $redis,
            'REDIS_PREFIX' => config('database.redis.options.prefix'),
            'CACHE_DRIVER' => config('cache.default'),
            'CACHE_PREFIX' => config('cache.prefix'),
            'API_RATE_LIMIT' => (string) config('api.rate_limit'),
            'API_FAILED_REQUEST_RATE_LIMIT' => (string) config('api.failed_request_rate_limit'),
            'DATABASE_URL' => $dsn,
            'COOLIFY_ROOT' => base_path(),
            'COOLIFY_VERSION' => config('constants.coolify.version'),
            'COOLIFY_CLOUD' => isCloud() ? 'true' : 'false',
            'MIGRATION_ENABLED' => config('constants.migration.is_migration_enabled') ? 'true' : 'false',
        ])->input(json_encode(['method' => 'GET', 'path' => $path, 'headers' => $headers($token)], JSON_THROW_ON_ERROR))
            ->run([getenv('LARAVEL_GO_BINARY'), '--request']);

        $this->assertTrue($result->successful(), "Go request failed for $path");
        $this->assertSame('', $result->errorOutput(), "Go reported a side effect error for $path");
        $go = json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
        $go['headers'] = array_change_key_case($go['headers']);

        return $go;
    };

    $compare = function (string $path, int $status, ?string $token = null) use ($phpRequest, $goRequest): TestResponse {
        $php = $phpRequest($path, $token)->assertStatus($status);
        $go = $goRequest($path, $token);
        $this->assertSame($status, $go['status'], $path);
        $type = $php->headers->get('Content-Type');
        foreach (['content-type', 'cache-control', 'x-ratelimit-limit'] as $header) {
            $this->assertSame($php->headers->get($header), $go['headers'][$header] ?? null, "$path $status $header");
        }
        if (str_starts_with($type, 'application/json')) {
            $this->assertJsonStringEqualsJsonString($php->getContent(), $go['body'], $path);
        } else {
            $this->assertSame($php->getContent(), $go['body'], $path);
        }

        return $php;
    };

    $settings = InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $root = Team::factory()->create(['id' => 0]);
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $user->teams()->attach($root, ['role' => 'owner']);
    $user->teams()->attach($team, ['role' => 'admin']);
    $rootProject = Project::factory()->create(['team_id' => 0, 'name' => 'Root']);
    // Imported IDs can differ from insertion order.
    $other = Project::factory()->create(['id' => 1000, 'team_id' => $team->id, 'name' => 'Blog']);
    $project = Project::factory()->create(['team_id' => $team->id, 'name' => 'Store', 'description' => null, 'canvas_position' => ['x' => 42, 'y' => 0]]);
    Environment::factory()->create(['id' => 1000, 'project_id' => $project->id, 'name' => 'preview']);
    $staging = Environment::factory()->create(['project_id' => $project->id, 'name' => 'staging']);
    $destination = Server::factory()->create(['team_id' => $team->id])->standaloneDockers()->firstOrFail();
    $app = Application::factory()->create([
        'environment_id' => $staging->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $rootToken = $user->createToken('root', ['root'], teamId: 0)->plainTextToken;
    $read = $user->createToken('read', ['read'], teamId: $team->id);
    $deploy = $user->createToken('deploy', ['deploy'], teamId: $team->id);
    $version = '/api/v1/version';
    $projects = '/api/v1/projects';

    $compare('/api/health', 200)->assertContent('OK');
    $compare('/api/v1/health', 200)->assertContent('OK');
    $compare($version, 401);
    if ($redis) {
        // PHP recorded the anonymous failure first. Go must suppress its duplicate.
        expect(AuditEvent::where('event', 'api.auth.unauthenticated')->count())->toBe(1);

        // Reverse the order for an authenticated request.
        expect($goRequest($version, $deploy->plainTextToken)['status'])->toBe(403)
            ->and($deploy->accessToken->fresh()->last_used_at)->not->toBeNull();
        $denied = AuditEvent::where('event', 'api.auth.ability_denied')->sole();
        expect($denied->actor_token_id)->toBe($deploy->accessToken->id)
            ->and($denied->actor_id)->toBe($user->id)
            ->and($denied->team_id)->toBe($team->id)
            ->and($denied->metadata['required_abilities'])->toBe(['read'])
            ->and($denied->ip_address)->toBe('127.0.0.1')
            ->and($denied->user_agent)->toBe('CoolifyParity/1');
    }
    $compare($version, 403, $deploy->plainTextToken);
    if ($redis) {
        expect(AuditEvent::where('event', 'api.auth.ability_denied')->count())->toBe(1);
    }
    $compare($version, 200, $read->plainTextToken)->assertContent(config('constants.coolify.version'));
    $compare($projects, 200, $rootToken)->assertJsonCount(1)->assertJsonPath('0.uuid', $rootProject->uuid);
    $compare($projects, 200, $read->plainTextToken)->assertJsonCount(2)->assertJsonPath('0.uuid', $project->uuid);
    $compare("$projects/$rootProject->uuid", 404, $read->plainTextToken);
    $compare("$projects/unknown", 404, $read->plainTextToken);
    $compare("$projects/$project->uuid", 200, $read->plainTextToken)->assertJsonCount(3, 'environments')->assertJsonPath('environments.1.uuid', $staging->uuid);

    $member = User::factory()->create();
    $scope = ['scope' => 'project', 'uuid' => $project->uuid];
    $member->teams()->attach($team, ['role' => 'member', 'access' => json_encode([$scope + ['levels' => ['read']]])]);
    $limited = $member->createToken('staging', ['read'], teamId: $team->id);
    $limited->accessToken->update(['scopes' => [['scope' => 'environment', 'uuid' => $staging->uuid]]]);
    $compare($projects, 200, $limited->plainTextToken)->assertJsonCount(1)->assertJsonPath('0.uuid', $project->uuid);
    $compare("$projects/$project->uuid", 200, $limited->plainTextToken)
        ->assertJsonCount(1, 'environments')->assertJsonPath('environments.0.uuid', $staging->uuid);
    $compare("$projects/$other->uuid", 404, $limited->plainTextToken);
    $limited->accessToken->update(['scopes' => null]);
    $compare($projects, 403, $limited->plainTextToken);
    if ($redis) {
        // PHP records every access mismatch, even on repeated requests.
        $events = AuditEvent::where('event', 'api.auth.token_exceeds_access')->orderBy('id')->get();
        expect($events)->toHaveCount(2)
            ->and($events[1]->actor_token_id)->toBe($limited->accessToken->id)
            ->and($events[1]->except(['id', 'created_at']))->toEqual($events[0]->except(['id', 'created_at']));
    }
    $member->teams()->detach($team);
    $compare($projects, 401, $limited->plainTextToken);

    $child = $user->createToken('one app', ['read'], teamId: $team->id);
    $child->accessToken->update(['scopes' => [['scope' => 'resource', 'uuid' => $app->uuid]]]);
    $compare("$projects/$project->uuid", 200, $child->plainTextToken)
        ->assertJsonCount(1, 'environments')->assertJsonPath('environments.0.uuid', $staging->uuid);
    $app->deleteQuietly();
    $compare($projects, 200, $child->plainTextToken)->assertJsonCount(0);

    $settings->update(['is_api_enabled' => false]);
    $compare($version, 403, $read->plainTextToken);
    config(['constants.coolify.self_hosted' => false]);
    $compare($version, 200, $read->plainTextToken);
    config(['constants.coolify.self_hosted' => true]);
    $settings->update(['is_api_enabled' => true, 'allowed_ips' => '192.0.2.1']);
    $compare($version, 403, $read->plainTextToken);
    $settings->update(['allowed_ips' => null]);

    $read->accessToken->refresh()->forceFill(['paused_at' => now(), 'last_used_at' => null])->save();
    $compare($version, 401, $read->plainTextToken);
    $read->accessToken->update(['paused_at' => null, 'expires_at' => now()->subDay()]);
    $compare($version, 401, $read->plainTextToken);
    expect($read->accessToken->fresh()->last_used_at)->toBeNull();
    $read->accessToken->update(['expires_at' => null]);
    $rolled = $read->accessToken->roll();
    $compare($version, 401, $read->plainTextToken);
    $compare($version, 200, $rolled);
    $read->accessToken->delete();
    $compare($version, 401, $rolled);

    if ($redis) {
        $originalLimits = config('api');
        config(['api.failed_request_rate_limit' => 2]);
        $invalid = 'unknown-parity-token';
        expect($goRequest($version, $invalid)['status'])->toBe(401);
        $phpRequest($version, $invalid)->assertUnauthorized();
        $blocked = $goRequest($version, $invalid);
        expect($blocked['status'])->toBe(429)
            ->and((int) $blocked['headers']['retry-after'])->toBeBetween(1, 60);
        $phpRequest($version, $invalid)->assertTooManyRequests()->assertHeader('Retry-After');

        // Let Go reach the failure limit and call PHP. Only the disposable Redis
        // queue receives the notification. No worker runs against this instance.
        $team->webhookNotificationSettings->update(['webhook_enabled' => true]);
        $failing = $user->createToken('failing', ['deploy'], teamId: $team->id);
        $marker = 'api-token-failing-notified:'.$failing->accessToken->id;
        $queue = Redis::connection('default');
        $queued = $queue->llen('queues:high');
        $phpRequest($version, $failing->plainTextToken)->assertForbidden();
        expect(Cache::has($marker))->toBeFalse();
        expect($goRequest($version, $failing->plainTextToken)['status'])->toBe(403);
        $phpRequest($version, $failing->plainTextToken)->assertTooManyRequests();
        expect(Cache::get($marker))->toBeTrue()
            ->and(Redis::connection('cache')->ttl(config('cache.prefix').$marker))->toBeBetween(86340, 86400)
            ->and($queue->llen('queues:high'))->toBe($queued + 1);
        $job = json_decode($queue->lindex('queues:high', -1), true, flags: JSON_THROW_ON_ERROR);
        expect($job['displayName'])->toBe(ApiTokenFailingNotification::class);

        // A new user has the full two-request budget. Each runtime consumes one.
        $client = User::factory()->create();
        $client->teams()->attach($team, ['role' => 'admin']);
        $token = $client->createToken('metered', ['read'], teamId: $team->id)->plainTextToken;
        config(['api.rate_limit' => 2]);
        $phpRequest($version, $token)->assertOk()->assertHeader('X-RateLimit-Remaining', '1');
        $last = $goRequest($version, $token);
        expect($last['status'])->toBe(200)
            ->and($last['headers']['x-ratelimit-remaining'])->toBe('0');
        $compare($version, 429, $token)->assertHeader('Retry-After');
        config(['api' => $originalLimits]);
    }

    DB::table('migrations')->delete();
    $compare('/api/health', 503);
    DB::statement('ALTER TABLE migrations RENAME TO old_migrations');
    $compare('/api/v1/health', 503);
    config(['constants.migration.is_migration_enabled' => false]);
    $compare('/api/health', 200);
})->skip(! getenv('LARAVEL_GO_BINARY'), 'Requires the Go pilot binary and phpunit.pgsql.xml.');
