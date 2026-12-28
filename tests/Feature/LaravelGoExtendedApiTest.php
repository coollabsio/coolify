<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Http\Response;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Once;
use Illuminate\Support\Str;
use Illuminate\Testing\TestResponse;
use PHPUnit\Framework\AssertionFailedError;

it('reads PHP fixtures through the extended Go API with the same access and JSON', function () {
    // Committed fixtures must be visible to the second process. Use a private
    // schema instead of RefreshDatabase and keep all PHP and Go writes out of public.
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
        'api.rate_limit' => 10000,
        'api.failed_request_rate_limit' => 0,
    ]);
    DB::purge('pgsql');
    expect(DB::scalar('SELECT current_schema()'))->toBe($schema);
    $this->artisan('migrate', ['--force' => true])->assertSuccessful();
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $root = Team::factory()->create(['id' => 0]);
    $instance = User::factory()->create();
    $instance->teams()->attach($root, ['role' => 'admin']);

    $go = [
        'APP_ENV' => 'testing',
        'APP_KEY' => config('app.key'),
        'LARAVEL_GO_TEST_SCHEMA' => $schema,
        'COOLIFY_ROOT' => base_path(),
        'COOLIFY_EXTENDED_API' => 'true',
        'COOLIFY_API_EFFECTS' => 'false',
        'COOLIFY_PROJECT_WRITES' => 'false',
        'COOLIFY_CLOUD' => 'false',
        'API_RATE_LIMIT' => (string) config('api.rate_limit'),
        'API_FAILED_REQUEST_RATE_LIMIT' => (string) config('api.failed_request_rate_limit'),
        'DATABASE_URL' => sprintf('postgres://%s:%s@%s:%s/%s?search_path=%s',
            rawurlencode($db['username']), rawurlencode($db['password']),
            $db['host'], $db['port'], $db['database'], $schema),
    ];

    $seed = static function (string $prefix): object {
        $team = Team::factory()->create();
        $user = User::factory()->create();
        $user->teams()->attach($team, ['role' => 'admin']);
        $member = User::factory()->create();
        $member->teams()->attach($team, ['role' => 'member']);
        $project = Project::factory()->create(['team_id' => $team->id, 'name' => "$prefix project"]);
        $environment = $project->environments()->sole();
        $server = Server::factory()->create(['team_id' => $team->id, 'name' => "$prefix server"]);
        $destination = $server->standaloneDockers()->firstOrFail();
        $location = [
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ];
        $application = Application::factory()->create($location + ['name' => "$prefix-app"]);
        $service = Service::factory()->create($location + ['name' => "$prefix-service", 'server_id' => $server->id]);
        $database = StandalonePostgresql::forceCreate($location + [
            'name' => "$prefix-db", 'postgres_password' => Str::random(32), 'postgres_user' => 'postgres', 'postgres_db' => 'store', 'status' => 'exited',
        ]);
        $tag = Tag::create(['name' => "$prefix-tag", 'team_id' => $team->id]);

        return (object) compact('team', 'user', 'member', 'project', 'environment', 'server', 'destination', 'application', 'database', 'service', 'tag');
    };

    // Preserve list order and JSON types, including [] versus {}. A failing
    // sensitive read must identify the mismatched field without logging values.
    $compare = function (mixed $php, mixed $actual, string $where) use (&$compare): void {
        $this->assertSame(get_debug_type($php), get_debug_type($actual), "$where PHP ".get_debug_type($php).' Go '.get_debug_type($actual));
        if (! is_object($php) && ! is_array($php)) {
            $this->assertTrue($php === $actual, "Different values at $where");

            return;
        }

        $expected = (array) $php;
        $actual = (array) $actual;
        $missing = array_diff_key($expected, $actual);
        $extra = array_diff_key($actual, $expected);
        $this->assertTrue($missing === [], "Missing field at $where.".array_key_first($missing));
        $this->assertTrue($extra === [], "Extra field at $where.".array_key_first($extra));
        foreach ($expected as $key => $value) {
            $compare($value, $actual[$key], "$where.$key");
        }
    };

    // Each case file gets its own two teams. To run a subset set
    // LARAVEL_GO_CASES to comma-separated file names without the suffix.
    $files = glob(base_path('tests/Support/LaravelGoExtended/*.php'));
    $requested = getenv('LARAVEL_GO_CASES');
    if ($requested) {
        $names = array_map('trim', explode(',', $requested));
        $files = array_filter($files, fn ($file) => in_array(basename($file, '.php'), $names, true));
        $this->assertCount(count(array_unique($names)), $files, 'Unknown Laravel Go case');
    }
    $this->assertNotEmpty($files);
    // Sanctum can authenticate the previous request again when the next
    // fixture queries an Eloquent relation. Clear the request as well as guards.
    $guard = config('auth.defaults.guard');
    $reset = static function () use ($guard): void {
        request()->headers->remove('Authorization');
        app('auth')->shouldUse($guard);
        app('auth')->forgetGuards();
        app()->forgetScopedInstances();
        Once::flush();
        Server::flushIdentityMap();
    };

    $failures = [];
    foreach ($files as $file) {
        $case = basename($file, '.php');
        $reset();
        $f = $seed('store');
        $f->other = $seed('other');
        $tokens = ['anonymous' => null];
        foreach (['read', 'write', 'deploy', 'root', 'sensitive', 'member', 'foreign'] as $role) {
            $actor = $role === 'foreign' ? $f->other : $f;
            $user = $role === 'member' ? $actor->member : $actor->user;
            $abilities = match ($role) {
                'sensitive' => ['read', 'read:sensitive'],
                'member', 'foreign' => ['read'],
                default => [$role],
            };
            $tokens[$role] = $user->createToken($role, $abilities, teamId: $actor->team->id)->plainTextToken;
        }
        $tokens['instance'] = $instance->createToken('instance', ['read'], teamId: 0)->plainTextToken;
        $tokens['instanceSensitive'] = $instance->createToken('instance sensitive', ['read', 'read:sensitive'], teamId: 0)->plainTextToken;
        foreach (['project' => 'project', 'application' => 'resource', 'server' => 'server'] as $role => $scope) {
            $token = $f->user->createToken($role, ['read'], teamId: $f->team->id);
            $token->accessToken->update(['scopes' => [['scope' => $scope, 'uuid' => $f->{$role}->uuid]]]);
            $tokens[$role] = $token->plainTextToken;
        }
        // A role that contains "|" is a plain text token. Extra variables apply to the Go process only.
        // Ordered also compares the order of object keys. Without $php, only Go has the route.
        $get = function (string $path, int $status, string $role = 'read', array $env = [], bool $ordered = false, bool $php = true) use ($tokens, $case, $go, $compare, $reset): TestResponse {
            $plain = str_contains($role, '|') ? $role : null;
            $label = $case.' '.($plain === null ? $role : 'token').' GET '.strtok($path, '?');
            if ($plain === null) {
                $this->assertArrayHasKey($role, $tokens);
            }
            $token = $plain ?? $tokens[$role];
            $headers = ['Accept' => 'application/json', 'User-Agent' => 'CoolifyParity/1'];
            if ($token !== null) {
                $headers['Authorization'] = 'Bearer '.$token;
            }
            $reset();
            if ($php) {
                $php = $this->getJson($path, $headers);
                $reset();
                $this->assertSame($status, $php->status(), "PHP $label expected $status, received ".$php->status());
            }
            $input = json_encode(['method' => 'GET', 'path' => $path, 'headers' => $headers], JSON_THROW_ON_ERROR);
            $result = Process::timeout(15)->env($env + $go)->input($input)->run([getenv('LARAVEL_GO_COOLIFY'), 'api', '--request']);
            // PHP logs a warning about these secrets too.
            $log = preg_replace('/^.* cannot read the remote secrets of .*\n/m', '', $result->errorOutput());
            $this->assertTrue($result->successful() && $log === '', "Go failed on $label: ".strtok($result->errorOutput(), "\n"));
            $response = json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
            $this->assertSame($status, $response['status'], "Go $label expected $status, received ".$response['status']);
            $headers = array_change_key_case($response['headers']);
            if (! $php) {
                return TestResponse::fromBaseResponse(new Response($response['body'], $response['status'], $headers));
            }
            foreach (['content-type', 'cache-control', 'x-ratelimit-limit', 'x-total-count', 'allow'] as $name) {
                $this->assertSame($php->headers->get($name), $headers[$name] ?? null, "$label $name");
            }
            if (str_starts_with($php->headers->get('content-type', ''), 'application/json')) {
                $compare(json_decode($php->getContent(), flags: JSON_THROW_ON_ERROR), json_decode($response['body'], flags: JSON_THROW_ON_ERROR), $label);
                $this->assertTrue(! $ordered || json_encode(json_decode($php->getContent())) === json_encode(json_decode($response['body'])), "Different key order at $label");
            } else {
                $this->assertTrue($php->getContent() === $response['body'], "Different bodies at $label");
            }

            return $php;
        };
        try {
            (require $file)($f, $get);
        } catch (AssertionFailedError $error) {
            // Continue with the next team. Omit response bodies from diagnostic output.
            $failures[] = $case.': '.strtok($error->getMessage(), "\n");
        }
    }
    if ($failures !== []) {
        $this->fail(implode("\n", $failures));
    }
})->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Requires scripts/test-laravel-go.');
