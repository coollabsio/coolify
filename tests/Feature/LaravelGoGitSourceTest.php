<?php

use App\Actions\Application\LookupGitAppRepository;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Team;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Sleep;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;

/*
 * Each case runs the same operations with the helpers of bootstrap/helpers/{github,gitlab,gitea}.php and with
 * backend/internal/gitsource, and compares the results, the HTTP requests, and the saved tokens.
 */

beforeEach(function () {
    if (! getenv('LARAVEL_GO_PROBE')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-git-source.');
    }
    $this->travelTo('2026-03-04 05:06:07');
    Sleep::fake();
    LaravelGoWorker::connect();
});

function gitSourceSeed(): void
{
    InstanceSettings::forceCreate(['id' => 0]);
    Team::factory()->create(['id' => 0]);
    $other = Team::factory()->create(['id' => 7]);
    $rsa = fn () => openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem) ? $pem : '';
    $key = PrivateKey::create(['name' => 'app', 'team_id' => 0, 'private_key' => $rsa()]);
    $foreign = PrivateKey::create(['name' => 'foreign', 'team_id' => $other->id, 'private_key' => $rsa()]);
    $github = fn (int $id, array $attributes = []) => GithubApp::forceCreate([
        'id' => $id, 'uuid' => "github-$id", 'name' => "app $id", 'team_id' => 0, 'private_key_id' => $key->id, 'app_id' => 11, 'installation_id' => 22,
        'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'client_id' => 'c', 'client_secret' => 's', 'webhook_secret' => 'w', 'is_public' => false, ...$attributes,
    ]);
    $github(1);
    $github(2, ['private_key_id' => $foreign->id]);
    $github(3, ['is_public' => true, 'private_key_id' => null, 'app_id' => null, 'installation_id' => null]);
    $github(4, ['installation_id' => null]);
    $github(5, ['api_url' => 'http://127.0.0.1/api/v3', 'html_url' => 'http://127.0.0.1']);
    $github(6, ['api_url' => 'https://git.example.com/api/v3/', 'html_url' => 'https://git.example.com']);
    $tokens = ['access_token' => 'old-access', 'refresh_token' => 'old-refresh', 'client_id' => 'client', 'client_secret' => 'secret'];
    foreach ([GitlabApp::class => 'https://gitlab.com', GiteaApp::class => 'https://gitea.example.com/sub'] as $class => $url) {
        $source = fn (int $id, array $attributes = []) => $class::forceCreate([
            'id' => $id, 'uuid' => "source-$id", 'name' => "source $id", 'team_id' => 0, 'html_url' => $url, 'api_url' => $url, 'expires_at' => time() + 3600, ...$tokens, ...$attributes,
        ]);
        $source(1);
        $source(2, ['expires_at' => time() + 60, 'redirect_uri' => 'https://coolify.example.com/x?y=1']);
        $source(3, ['refresh_token' => null]);
        $source(4, ['expires_at' => null, 'html_url' => "$url/", 'api_url' => $url.($class === GiteaApp::class ? '/api/v1/' : '/api/v4/')]);
        $source(5, ['access_token' => null]);
        $source(6, ['organization' => ' Acme, 0 ,,']);
    }
}

function gitSourcePhp(array $o): mixed
{
    if ($o['op'] === 'slug') {
        return gitRepositorySlug($o['repository']);
    }
    $class = ['github' => GithubApp::class, 'gitlab' => GitlabApp::class, 'gitea' => GiteaApp::class][$o['kind']];
    $source = $class::findOrFail($o['id']);
    $path = fn (array $found): array => [$found['repository'], $found['repository_project_id']];

    return match ($o['op'].' '.$o['kind']) {
        'token github' => [generateGithubInstallationToken($source, $o['timeout'] ?? null), generateGithubInstallationToken($source)][1],
        'token gitlab' => generateGitlabCloneToken($source),
        'token gitea' => generateGiteaCloneToken($source),
        'api github' => (function () use ($source, $o) {
            $reply = githubApi($source, $o['endpoint'], $o['method'] ?? 'get', $o['data'] ?? null, ! ($o['quiet'] ?? false), $o['timeout'] ?? null);

            return ['data' => $reply['data']->all(), 'remaining' => $reply['rate_limit_remaining']];
        })(),
        'api gitlab' => gitlabApi($source, $o['endpoint'], $o['method'] ?? 'get', $o['data'] ?? null)['data']->all(),
        'api gitea' => giteaApi($source, $o['endpoint'], $o['method'] ?? 'get', $o['data'] ?? null)['data']->all(),
        'lookup github', 'lookup gitlab', 'lookup gitea' => $path(app(LookupGitAppRepository::class)->{$o['kind']}($source, $o['repository'])),
        default => $path(resolveGitSourceRepository($source, $o['repository'])),
    };
}

function gitSourceTokens(): array
{
    return collect(['gitlab_apps', 'gitea_apps'])->mapWithKeys(fn (string $table) => [$table => DB::table($table)->orderBy('id')->get()
        ->map(fn (object $row) => [
            $row->access_token === null ? null : Crypt::decryptString($row->access_token),
            $row->refresh_token === null ? null : Crypt::decryptString($row->refresh_token),
            // The helpers read time(), which a test cannot fix.
            $row->expires_at === null ? null : intdiv($row->expires_at - time() + 30, 60),
        ])->all()])->all();
}

function gitSourceSorted(mixed $value): mixed
{
    if (is_array($value)) {
        $value = array_map(gitSourceSorted(...), $value);
        array_is_list($value) || ksort($value);
    }

    return $value;
}

/** The order of form fields has no meaning. */
function gitSourceForm(array $request): array
{
    if (is_string($request['body']) && str_contains($request['headers']['content-type'] ?? '', 'form-urlencoded')) {
        parse_str($request['body'], $request['body']);
        ksort($request['body']);
    }

    return $request;
}

it('uses git sources in Go as PHP does', function (array $http, array $operations) {
    $world = OutsideWorld::start(http: $http);
    $world->usePhp();
    $seeded = LaravelGoDatabases::clone(LaravelGoDatabases::template());
    LaravelGoDatabases::use($seeded);
    $databases = [$seeded];
    $this->beforeApplicationDestroyed(function () use (&$databases, $world) {
        $world->stop();
        DB::purge('pgsql');
        array_map(LaravelGoDatabases::drop(...), $databases);
    });
    $this->travelTo('2026-03-01 00:00:00', gitSourceSeed(...));
    $this->travelTo('2026-03-04 05:06:07');

    $runs = [];
    foreach (['php', 'go'] as $runtime) {
        $databases[] = $database = LaravelGoDatabases::clone($seeded);
        LaravelGoDatabases::use($database);
        LaravelGoWorker::connect();
        $world->reset();
        if ($runtime === 'php') {
            $results = array_map(function (array $operation) {
                try {
                    return ['value' => gitSourcePhp($operation)];
                } catch (Throwable $e) {
                    return ['value' => null, 'error' => $e->getMessage()] + ($e->getCode() === 0 ? [] : ['code' => $e->getCode()]);
                }
            }, $operations);
        } else {
            $process = new Process([getenv('LARAVEL_GO_PROBE')], env: $world->goEnvironment() + [
                'APP_KEY' => config('app.key'), 'DATABASE_URL' => LaravelGoDatabases::url($database), 'COOLIFY_ROOT' => base_path(),
                'REDIS_PREFIX' => config('database.redis.options.prefix'), 'CACHE_PREFIX' => config('cache.prefix'), 'HORIZON_PREFIX' => config('horizon.prefix'),
            ] + ($operations[0]['kind'] === 'github' ? ['COOLIFY_TEST_NOW' => now()->toRfc3339String()] : []), input: json_encode($operations, JSON_THROW_ON_ERROR), timeout: 120);
            $process->mustRun();
            expect($process->getErrorOutput())->toBe('');
            $results = json_decode($process->getOutput(), true, flags: JSON_THROW_ON_ERROR);
        }
        $runs[$runtime] = ['results' => gitSourceSorted($results), 'http' => array_map(gitSourceForm(...), $world->transcript()['http']), 'tokens' => gitSourceTokens()];
    }
    foreach ($operations as $index => $operation) {
        expect($runs['go']['results'][$index])->toBe($runs['php']['results'][$index], json_encode($operation));
    }
    expect($runs['go'])->toBe($runs['php'])
        ->and($runs['php']['http'] !== [] || $http === [])->toBeTrue();
})->with(function () {
    $op = fn (string $op, string $kind, int $id = 1, array $more = []): array => ['op' => $op, 'kind' => $kind, 'id' => $id] + $more;
    $token = ['match' => '/access_tokens', 'body' => ['token' => 'installation-secret']];
    $lookup = fn (string $kind, string $repository, int $id = 1): array => $op('lookup', $kind, $id, ['repository' => $repository]);
    $resolve = fn (string $kind, string $repository, int $id = 1): array => $op('resolve', $kind, $id, ['repository' => $repository]);
    $both = fn (string $kind, string $repository, int $id = 1): array => [$lookup($kind, $repository, $id), $resolve($kind, $repository, $id)];

    yield 'slugs' => [[], array_map(fn (string $repository): array => ['op' => 'slug', 'kind' => '', 'repository' => $repository], [
        '', 'acme/app', '/acme/app.git/', 'https://github.com/acme/app.git', 'http://github.com/acme/app', 'github.com/acme/app', 'git@github.com:acme/app.git',
        'git@github.com:2222/acme/app.git', 'ssh://git@github.com:22/acme/app.git', 'ssh://git@github.com', 'https://git.example.com/acme/app', 'git@[::1]:acme/app', 'acme/app.git.git', 'git@host:/', ' acme/app ',
    ])];
    yield 'GitHub tokens' => [
        [['match' => 'POST https://git.example.com', 'sequence' => [['status' => 502], ['error' => 'connect'], ['body' => ['token' => 'later']]]], $token],
        [$op('token', 'github'), $op('token', 'github', 1, ['timeout' => 7]), $op('token', 'github', 2), $op('token', 'github', 3), $op('token', 'github', 5), $op('token', 'github', 6)],
    ];
    foreach ([
        'not found' => ['status' => 404, 'body' => ['message' => 'Not Found']], 'without a message' => ['status' => 401, 'body' => 'no'], 'refused' => ['status' => 422, 'body' => ['message' => 'Bad key']],
        'with a wrong clock' => ['status' => 401, 'body' => ['message' => 'x'], 'headers' => ['Date' => 'Wed, 04 Mar 2026 04:06:07 GMT']],
        'with a server error' => ['status' => 500, 'body' => ['message' => 'broken']],
    ] as $name => $reply) {
        yield "GitHub token $name" => [[['match' => '/access_tokens', 'headers' => ['Date' => 'Wed, 04 Mar 2026 05:06:07 GMT'], ...$reply]], [$op('token', 'github'), $op('token', 'github', 4)]];
    }
    yield 'GitHub API' => [
        [$token, ['match' => 'GET https://api.github.com/good', 'body' => ['id' => 5, 'list' => [1, 2.5, null]], 'headers' => ['X-RateLimit-Remaining' => '42']],
            ['match' => 'GET https://api.github.com/flaky', 'sequence' => [['status' => 503], ['status' => 500], ['body' => ['ok' => true]]]],
            ['match' => 'https://api.github.com/limited', 'status' => 403, 'body' => ['message' => 'slow down'], 'headers' => ['X-RateLimit-Remaining' => '0', 'X-RateLimit-Reset' => '1772600000']],
            ['match' => 'POST https://api.github.com/broken', 'status' => 500, 'body' => 'x'],
            ['match' => 'https://api.github.com/write', 'body' => ['done' => 1]]],
        [$op('api', 'github', 1, ['endpoint' => '/good?a=1']), $op('api', 'github', 3, ['endpoint' => 'good']), $op('api', 'github', 1, ['endpoint' => '/flaky', 'timeout' => 20]),
            $op('api', 'github', 1, ['endpoint' => '/limited']), $op('api', 'github', 1, ['endpoint' => '/limited', 'quiet' => true]), $op('api', 'github', 1, ['endpoint' => '/broken', 'method' => 'post', 'data' => ['a' => 1]]),
            $op('api', 'github', 1, ['endpoint' => '/write', 'method' => 'post', 'data' => ['body' => 'ü <b> / "']]), $op('api', 'github', 1, ['endpoint' => '/write', 'method' => 'patch']), $op('api', 'github', 1, ['endpoint' => '/write', 'method' => 'delete'])],
    ];
    yield 'GitHub repositories' => [
        [$token, ['match' => '/repos/acme/app', 'body' => ['id' => 99]], ['match' => '/repos/acme/text', 'body' => ['id' => '99']], ['match' => '/repos/acme/private', 'status' => 403, 'body' => ['message' => 'Resource not accessible']],
            ['match' => '/repos/acme/limited', 'status' => 429, 'body' => ['message' => 'x'], 'headers' => ['Retry-After' => '90', 'X-GitHub-Request-Id' => 'ABC']],
            ['match' => '/repos/acme/secondary', 'status' => 403, 'body' => ['message' => 'You have exceeded a secondary Rate Limit']],
            ['match' => '/repos/acme/reset', 'status' => 403, 'body' => ['message' => 'x'], 'headers' => ['X-RateLimit-Remaining' => '0', 'X-RateLimit-Reset' => '1772600000']],
            ['match' => '/repos/acme/broken', 'status' => 500, 'body' => ['message' => 'oops']], ['match' => '/repos/acme/empty', 'status' => 418, 'body' => 'x']],
        [...array_merge(...array_map(fn (string $name): array => $both('github', $name), [
            'acme/app', 'https://github.com/acme/app.git', 'git@github.com:acme/app.git', 'acme/text', 'acme/private', 'acme/limited', 'acme/secondary', 'acme/reset', 'acme/broken', 'acme/empty', 'acme/missing',
        ])), ...array_map(fn (string $name): array => $resolve('github', $name), ['https://gitlab.com/acme/app', 'acme', 'acme/../app', 'acme/app/more']), $resolve('github', 'acme/app', 4)],
    ];
    foreach (['gitlab' => ['/oauth/token', '/projects/acme%2Fapp'], 'gitea' => ['/login/oauth/access_token', '/repos/acme/app']] as $kind => [$path, $repository]) {
        $url = $kind === 'gitlab' ? 'https://gitlab.com' : 'https://gitea.example.com/sub';
        yield "$kind tokens" => [
            [['match' => $path, 'body' => ['access_token' => 'new-access', 'refresh_token' => 'new-refresh', 'expires_in' => 100]]],
            [$op('token', $kind), $op('token', $kind, 2), $op('token', $kind, 2), $op('token', $kind, 3), $op('token', $kind, 4)],
        ];
        yield "$kind tokens with the default lifetime" => [[['match' => $path, 'body' => ['access_token' => 'new-access', 'refresh_token' => 'new-refresh']]], [$op('token', $kind, 2)]];
        yield "$kind token refused" => [[['match' => $path, 'status' => 400, 'body' => ['error_description' => 'revoked']]], [$op('token', $kind, 2)]];
        yield "$kind token after a redirect" => [[['match' => $path, 'status' => 302, 'headers' => ['Location' => 'https://evil.example.com/']]], [$op('token', $kind, 2)]];
        yield "$kind token refused without a reason" => [[['match' => $path, 'status' => 500, 'body' => 'broken']], [$op('token', $kind, 2)]];
        yield "$kind API" => [
            [['match' => 'GET '.$url.($kind === 'gitlab' ? '/api/v4' : '/api/v1').'/good', 'body' => ['a' => 1]], ['match' => '/flaky', 'sequence' => [['status' => 404], ['status' => 500], ['body' => ['b' => 2]]]], ['match' => '/broken', 'status' => 400, 'body' => ['message' => 'bad']], ['match' => '/text', 'status' => 400, 'body' => 'plain'], ['match' => '/write', 'body' => ['c' => 3]]],
            [$op('api', $kind, 1, ['endpoint' => '/good']), $op('api', $kind, 1, ['endpoint' => '/flaky']), $op('api', $kind, 1, ['endpoint' => '/broken']), $op('api', $kind, 1, ['endpoint' => '/text']), $op('api', $kind, 1, ['endpoint' => '/write', 'method' => 'post', 'data' => ['x' => 'y']])],
        ];
        yield "$kind repositories" => [
            [['match' => $repository, 'body' => ['id' => 5, 'path_with_namespace' => 'Acme/App', 'owner' => ['login' => 'ACME']]],
                ['match' => str_replace('app', 'forbidden', $repository), 'status' => 403], ['match' => str_replace('app', 'broken', $repository), 'status' => 500, 'body' => ['message' => 'oops']], ['match' => str_replace('acme', 'rival', $repository), 'body' => ['id' => 6, 'owner' => ['login' => 'rival']]],
                ['match' => 'group%2Fsub%2Fapp', 'body' => ['id' => 7]]],
            [...array_merge(...array_map(fn (string $name): array => $both($kind, $name), ['acme/app', "$url/acme/app.git", 'https://other.example.com/acme/app', 'acme/missing', 'acme/forbidden', 'acme/broken', 'rival/app', 'group/sub/app', 'app', 'acme/..'])),
                ...$both($kind, 'rival/app', 6), ...$both($kind, 'acme/app', 6), ...$both($kind, 'acme/app', 3), ...$both($kind, 'acme/app', 5)],
        ];
    }
});
