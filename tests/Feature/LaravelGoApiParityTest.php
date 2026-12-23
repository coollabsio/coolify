<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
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

    $compare = function (string $path, int $status, ?string $token = null) use ($dsn): TestResponse {
        app('auth')->forgetGuards();
        app()->forgetScopedInstances();
        Once::flush();
        $headers = ['Accept' => 'application/json'];
        if ($token !== null) {
            $headers['Authorization'] = 'Bearer '.$token;
        }
        $php = $this->getJson($path, $headers)->assertStatus($status);

        $result = Process::timeout(15)->env([
            'DATABASE_URL' => $dsn,
            'COOLIFY_ROOT' => base_path(),
            'COOLIFY_VERSION' => config('constants.coolify.version'),
            'COOLIFY_CLOUD' => isCloud() ? 'true' : 'false',
            'MIGRATION_ENABLED' => config('constants.migration.is_migration_enabled') ? 'true' : 'false',
        ])->input(json_encode(['method' => 'GET', 'path' => $path, 'headers' => $headers], JSON_THROW_ON_ERROR))
            ->run([getenv('LARAVEL_GO_BINARY'), '--request']);

        $this->assertTrue($result->successful(), "Go request failed for $path");
        $go = json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
        $this->assertSame($status, $go['status'], $path);
        $type = $php->headers->get('Content-Type');
        $goHeaders = array_change_key_case($go['headers']);
        foreach (['content-type', 'cache-control', 'x-ratelimit-limit'] as $header) {
            $this->assertSame($php->headers->get($header), $goHeaders[$header] ?? null, "$path $status $header");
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
    $project = Project::factory()->create(['team_id' => $team->id, 'name' => 'Store', 'description' => null, 'canvas_position' => ['x' => 42, 'y' => 0]]);
    $other = Project::factory()->create(['team_id' => $team->id, 'name' => 'Blog']);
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
    $compare($version, 403, $deploy->plainTextToken);
    $compare($version, 200, $read->plainTextToken)->assertContent(config('constants.coolify.version'));
    $compare($projects, 200, $rootToken)->assertJsonCount(1)->assertJsonPath('0.uuid', $rootProject->uuid);
    $compare($projects, 200, $read->plainTextToken)->assertJsonCount(2);
    $compare("$projects/$rootProject->uuid", 404, $read->plainTextToken);
    $compare("$projects/unknown", 404, $read->plainTextToken);
    $compare("$projects/$project->uuid", 200, $read->plainTextToken)->assertJsonCount(2, 'environments');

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

    $read->accessToken->update(['paused_at' => now()]);
    $compare($version, 401, $read->plainTextToken);
    $read->accessToken->update(['paused_at' => null, 'expires_at' => now()->subDay()]);
    $compare($version, 401, $read->plainTextToken);
    $read->accessToken->update(['expires_at' => null]);
    $rolled = $read->accessToken->roll();
    $compare($version, 401, $read->plainTextToken);
    $compare($version, 200, $rolled);
    $read->accessToken->delete();
    $compare($version, 401, $rolled);

    DB::table('migrations')->delete();
    $compare('/api/health', 503);
    DB::statement('ALTER TABLE migrations RENAME TO old_migrations');
    $compare('/api/v1/health', 503);
    config(['constants.migration.is_migration_enabled' => false]);
    $compare('/api/health', 200);
})->skip(! getenv('LARAVEL_GO_BINARY'), 'Requires the Go pilot binary and phpunit.pgsql.xml.');
