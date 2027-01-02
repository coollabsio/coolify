<?php

use App\Actions\Search\BuildSearchIndex;
use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Cache\RateLimiter as CacheRateLimiter;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Once;

it('creates projects and changes environments through both APIs with the same audit and permission rules', function () {
    $db = DB::connection()->getConfig();
    $redis = getenv('TEST_REDIS_URL');
    expect($db['driver'])->toBe('pgsql')
        ->and($db['database'])->toBe('coolify_testing')
        ->and($db['host'])->toBe('127.0.0.1')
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

        $admin->teams()->attach($root, ['role' => 'owner']);
        $token = $admin->createToken('owner', ['root'], teamId: $team->id)->plainTextToken;
        $reader = $admin->createToken('reader', ['read'], teamId: $team->id)->plainTextToken;
        $foreign = $admin->createToken('other team', ['root'], teamId: 0)->plainTextToken;
        $scoped = $admin->createToken('scoped', ['write'], teamId: $team->id);
        $pinned = Project::factory()->create(['uuid' => 'pinned', 'team_id' => $team->id]);
        $occupied = $pinned->environments()->create(['name' => 'occupied']);
        $server = Server::factory()->create(['team_id' => $team->id]);
        $destination = $server->standaloneDockers()->firstOrFail();
        Application::factory()->create([
            'environment_id' => $occupied->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ]);
        $scoped->accessToken->update(['scopes' => [['scope' => 'project', 'uuid' => $pinned->uuid]]]);
        $headers = ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'User-Agent' => 'CoolifyParity/1'];
        $call = function ($method, $path, $body, $status, $bearer) use ($db, $schema, $redis, $headers, $runtime, $resetRequest) {
            $resetRequest();
            if ($bearer) {
                $headers['Authorization'] = 'Bearer '.$bearer;
            }
            if ($runtime === 'php') {
                return $this->json($method, $path, $body, $headers)->assertStatus($status)->json();
            }
            $result = Process::timeout(15)->env([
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
                'COOLIFY_EXTENDED_API' => 'true',
                'COOLIFY_CACHE_URL' => $redis,
                'REDIS_PREFIX' => config('database.redis.options.prefix'),
                'CACHE_DRIVER' => 'redis',
                'CACHE_PREFIX' => config('cache.prefix'),
                'DATABASE_URL' => sprintf('postgres://%s:%s@%s:%s/%s?search_path=%s',
                    rawurlencode($db['username']), rawurlencode($db['password']),
                    $db['host'], $db['port'], $db['database'], $schema),
                'COOLIFY_ROOT' => base_path(),
                'COOLIFY_CLOUD' => 'false',
            ])->input(json_encode(['method' => $method, 'path' => $path, 'headers' => $headers, 'body' => $body], JSON_THROW_ON_ERROR))
                ->run([getenv('LARAVEL_GO_COOLIFY'), 'api', '--request']);
            $this->assertTrue($result->successful());
            $response = json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
            $this->assertSame($status, $response['status'], "$method $path");

            return json_decode($response['body'], true, flags: JSON_THROW_ON_ERROR);
        };

        $base = '/api/v1/projects';
        $name = ['name' => '  Example  '];
        $results = [];
        $results[] = $call('POST', $base, $name, 401, null);
        $results[] = $call('POST', $base, $name, 403, $reader);
        $results[] = $call('POST', $base, $name, 403, $scoped->plainTextToken);
        $results[] = $call('POST', $base, ['team_id' => 0], 422, $token);
        $results[] = $call('POST', $base, ['name' => null], 422, $token);
        $results[] = $call('DELETE', "$base/pinned/environments/occupied", [], 400, $token);
        $results[] = $call('DELETE', "$base/pinned", [], 400, $token);
        expect($pinned->environments()->count())->toBe(2);

        $cache = BuildSearchIndex::cacheKey($team->id);
        Cache::put($cache, 'stale', 300);
        $project = $call('POST', $base, $name + ['description' => 'Details'], 201, $token)['uuid'];
        expect($project)->toMatch('/^[a-z0-9]{24}$/')
            ->and(Cache::has($cache))->toBeFalse();
        $row = Project::whereUuid($project)->sole();
        $production = $row->environments()->sole();
        expect($row->team_id)->toBe($team->id)
            ->and($row->name)->toBe('Example')
            ->and($row->settings()->count())->toBe(1)
            ->and($production->name)->toBe('production');

        $url = "$base/$project";
        $envs = "$url/environments";
        $results[] = $call('POST', $envs, $name, 404, $foreign);
        $results[] = $call('POST', $envs, $name, 404, $scoped->plainTextToken);
        $results[] = $call('DELETE', "$envs/$occupied->uuid", [], 404, $token);
        $results[] = $call('POST', $envs, $name + ['description' => 'Details'], 422, $token);
        $results[] = $call('POST', $envs, ['name' => 'production'], 409, $token);
        $results[] = $call('POST', $envs, ['name' => ' Production '], 409, $token);
        $env = $call('POST', $envs, ['name' => 'Staging/West'], 201, $token)['uuid'];
        expect($env)->toMatch('/^[a-z0-9]{24}$/');
        $results[] = $call('PATCH', "$envs/$env", ['name' => 'production'], 409, $token);
        $results[] = $call('PATCH', "$envs/$env", ['name' => 'PRODUCTION'], 409, $token);
        $results[] = $call('PATCH', "$envs/staging-west", ['description' => 'New', 'name' => 'QA2'], 200, $token);
        $results[] = $call('PATCH', "$envs/$env", ['description' => null], 200, $token);
        // Repeating the same patch still records the explicit API event.
        $results[] = $call('PATCH', "$envs/$env", ['description' => null], 200, $token);
        $results[] = $call('DELETE', "$envs/$env", [], 404, $foreign);
        $results[] = $call('DELETE', "$envs/$env", [], 403, $reader);
        $results[] = $call('DELETE', "$envs/$env", [], 200, $token);
        $results[] = $call('DELETE', "$envs/$env", [], 404, $token);
        $results[] = $call('DELETE', $url, [], 404, $foreign);
        $results[] = $call('DELETE', $url, [], 200, $token);
        expect(Project::whereUuid($project)->exists())->toBeFalse()
            ->and($row->environments()->count())->toBe(0)
            ->and($row->settings()->count())->toBe(0)
            ->and(Project::whereUuid('pinned')->exists())->toBeTrue();

        $events = AuditEvent::whereIn('resource_type', ['project', 'environment'])->orderBy('id')->get()
            ->map(fn ($event) => $event->except(['id', 'created_at']))->all();
        expect($events)->not->toBeEmpty();
        $normalized = str_replace([$project, $production->uuid, $env], ['project-id', 'production-id', 'environment-id'], json_encode([$results, $events], JSON_THROW_ON_ERROR));
        if ($runtime === 'php') {
            $reference = json_decode($normalized, true, flags: JSON_THROW_ON_ERROR);
        } else {
            $this->assertEquals($reference, json_decode($normalized, true, flags: JSON_THROW_ON_ERROR));
        }
    }
})->skip(! getenv('LARAVEL_GO_COOLIFY') || ! getenv('TEST_REDIS_URL'), 'Requires scripts/test-laravel-go.');
