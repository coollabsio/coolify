<?php

/**
 * Checks the access rules of the Go API and the Go web server, without PHP. Run it with scripts/test-laravel-go-access.
 */
use App\Jobs\CleanupInstanceStuffsJob;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Tests\Support\LaravelGoAccess\Instance;
use Tests\Support\LaravelGoAccess\Records;

require_once __DIR__.'/../Support/AuthorizationMatrix.php';

beforeEach(function () {
    if (! getenv('LARAVEL_GO_WEB_BINARY') || ! getenv('LARAVEL_GO_BINARY')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-access.');
    }
});

/** Cells in which Go on an installation without PHP answers other than PHP on purpose: operation => [actor or * => result]. */
const GO_ACCESS_DIFFERENCES = [
    // There is no other interface to choose.
    'POST /profile/appearance/interface' => ['*' => '404'],
    // An environment that the user cannot read is not found.
    'GET /project/{project}/environment/{production}/edit' => ['grant_staging_root' => '404'],
    // Only a user who can see the Compose files can store them.
    'POST /project/{project}/environment/{production}/service/{service}/template/seed' => ['member' => '403'],
];

it('gives the results of the authorization matrix', function () {
    $matrix = authzMatrix();
    $instance = new Instance(function () use ($matrix): array {
        $queue = Queue::getFacadeRoot();
        Queue::fake();
        InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
        $world = authzMatrixBuildFixture($matrix['fixture']);
        $actors = [];
        foreach ($matrix['actors'] as $name => $definition) {
            $actors[$name] = authzMatrixActor($name, $world);
            $actors[$name]['user']?->forceFill(['current_team_id' => $actors[$name]['team']->id])->saveQuietly();
        }
        Queue::swap($queue);
        $job = new CleanupInstanceStuffsJob;
        DB::table('failed_jobs')->update(['payload' => json_encode(['uuid' => DB::table('failed_jobs')->value('uuid'), 'displayName' => $job::class, 'job' => 'Illuminate\\Queue\\CallQueuedHandler@call', 'data' => ['commandName' => $job::class, 'command' => serialize($job)]])]);

        return [$world, $actors];
    });
    [$world, $actors] = $instance->fixtures;
    $instance->ready(array_map(fn (array $actor): string => $actor['user']->email, array_filter($actors, fn (array $actor): bool => $actor['user'] !== null)));

    $smtp = $instance->world->smtp('');
    $failures = [];
    $only = (string) getenv('LARAVEL_GO_ACCESS_ONLY');
    foreach ($matrix['operations'] as $operation) {
        [$method, $path] = explode(' ', $operation['operation'], 2);
        if ($method === 'ui' || ($only !== '' && ! str_contains($operation['operation'], $only))) {
            continue; // The Svelte pages have a route for each action.
        }
        $differences = GO_ACCESS_DIFFERENCES[$operation['operation']] ?? [];
        foreach ($operation['expect'] as $name => $expected) {
            $expected = $expected === 'login' ? $expected : $differences[$name] ?? $differences['*'] ?? $expected;
            if ($operation['instance']['transactional_email'] ?? false) {
                InstanceSettings::findOrFail(0)->forceFill(['smtp_enabled' => true, 'smtp_host' => '127.0.0.1', 'smtp_port' => $smtp, 'smtp_encryption' => 'none', 'smtp_from_address' => 'coolify@matrix.invalid', 'smtp_from_name' => 'Coolify'])->saveQuietly();
                Cache::flush();
            }
            $instance->world->rules([], [['match' => 'api.doppler.com', 'body' => ['TOKEN' => 'secret']]]);
            [$actor, $target, $isApi] = [$actors[$name], authzMatrixPath($path, $world), str_starts_with($path, '/api/')];
            $body = authzMatrixBody($operation['body'] ?? [], $actor);
            $reply = $isApi ? $instance->api($actor['token'], $method, $target, $body) : $instance->web($actor['user'] === null ? null : $name, $method, $target, $body);
            $actual = authzMatrixOutcome($reply->getStatusCode(), $reply->getHeaderLine('Location') ?: null, (string) $reply->getBody(), $operation, $isApi ? 'api' : 'page');
            if ($actual !== (string) $expected) {
                $failures[] = "{$operation['operation']} | $name: $actual, not $expected";
            }
            if ($method !== 'GET') {
                $instance->reset();
            }
        }
    }
    expect($failures)->toBe([], implode("\n", $failures).$instance->errors());
});

/** The records of the team "store", of "sibling" in another project of the same team, and of the team "other". */
function goAccessTeams(): Instance
{
    $instance = new Instance(function (): object {
        $queue = Queue::getFacadeRoot();
        Queue::fake();
        InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'is_mcp_server_enabled' => true]);
        Team::factory()->create(['id' => 0, 'name' => 'Root', 'show_boarding' => false]);
        $user = function (string $name, Team $team, string $role, ?array $access = null): User {
            $user = User::factory()->create(['name' => $name, 'email' => "$name@example.com", 'current_team_id' => $team->id]);
            $user->teams()->attach($team, ['role' => $role, 'access' => $access === null ? null : json_encode($access)]);

            return $user;
        };
        [$store, $other] = [Team::factory()->create(['name' => 'Store', 'show_boarding' => false, 'is_mcp_server_enabled' => true]), Team::factory()->create(['name' => 'Other', 'show_boarding' => false])];
        $users = ['owner' => $user('owner', $store, 'owner'), 'member' => $user('member', $store, 'member'), 'stranger' => $user('stranger', $other, 'owner')];
        $users['admin'] = $user('admin', Team::findOrFail(0), 'admin');
        $sides = [];
        foreach (['other' => 700_000, 'sibling' => 800_000, 'store' => 5_000] as $side => $id) {
            Instance::countFrom($id);
            $sides[$side] = $side === 'other' ? new Records($side, $other, $users['stranger']) : new Records($side, $store, $users['owner']);
        }
        $grant = [['scope' => 'project', 'uuid' => 'store-project', 'levels' => ['read', 'write', 'deploy', 'delete']]];
        $users['granted'] = $user('granted', $store, 'member', $grant);
        $all = ['read', 'write', 'deploy', 'delete'];
        $tokens = [
            'guest' => null,
            'owner' => $users['owner']->createToken('owner', ['root'], teamId: $store->id)->plainTextToken,
            'member' => $users['member']->createToken('member', $all, teamId: $store->id)->plainTextToken,
            'granted' => $users['granted']->createToken('granted', $all, teamId: $store->id)->plainTextToken,
            'read' => $users['owner']->createToken('read', ['read'], teamId: $store->id)->plainTextToken,
        ];
        $users['granted']->tokens()->where('name', 'granted')->firstOrFail()->update(['scopes' => [['scope' => 'project', 'uuid' => 'store-project']]]);
        Queue::swap($queue);

        return (object) compact('users', 'sides', 'tokens');
    });
    $instance->ready(array_map(fn (User $user): string => $user->email, $instance->fixtures->users));

    return $instance;
}

/** @return list<array{method: string, uri: string, api: bool, parameters: list<string>}> each route of the API and the web server */
function goAccessRoutes(): array
{
    $routes = [];
    foreach (json_decode(file_get_contents(base_path('backend/cmd/web/generated.json')), true)['routes'] as $route) {
        $routes[] = [explode('|', $route['methods'])[0], $route['uri'], false];
    }
    foreach (array_slice(file(base_path('docs/laravel-go-api.csv')), 1) as $line) {
        [$method, $uri] = str_getcsv($line, escape: '');
        $routes[] = [$method, ltrim($uri, '/'), true];
    }
    $only = (string) getenv('LARAVEL_GO_ACCESS_ONLY');

    return array_values(array_map(function (array $route): array {
        preg_match_all('/\{(\w+)\??\}/', $route[1], $match);

        return ['method' => $route[0], 'uri' => $route[1], 'api' => $route[2], 'parameters' => $match[1]];
    }, array_filter($routes, fn (array $route): bool => ! str_starts_with($route[1], 'horizon') && ($only === '' || preg_match("#$only#", "$route[0] $route[1]")))));
}

/** A path of the route. The parameters in $keys replace the ones of the team "store". @param array<string, string|int> $keys */
function goAccessPath(Records $own, array $route, array $keys = []): string
{
    $texts = ['type' => match (true) {
        str_contains($route['uri'], 'servers/new') => 'hetzner', str_contains($route['uri'], 'create-form') => 'project', default => 'application',
    }, 'resource_type' => $route['api'] ? 'applications' : 'application', 'kind' => 'database', 'scope' => 'project', 'scope_type' => 'team', 'provider' => 'github', 'channel' => 'email', 'format' => 'json',
        'page' => 'projects', 'section' => 'general', 'owner' => 'store', 'repo' => 'shop', 'hostname' => 'store.example.com', 'registry' => 'ghcr.io', 'action' => str_contains($route['uri'], 'onboarding') ? 'skip' : 'restart', 'change' => 'cancel'];

    return '/'.preg_replace_callback('/\{(\w+)\??\}/', fn (array $match): string => rawurlencode((string) ($keys[$match[1]] ?? $own->key($route['uri'], $route['method'], $match[1]) ?? $texts[$match[1]] ?? 'none')), $route['uri']);
}

/** @return array{status: int, location: string, body: string, effects: list<string>, written: array<string, string>} */
function goAccessSend(Instance $instance, string $actor, array $route, string $path, array $body = [], bool $written = false): array
{
    $reply = $route['api'] ? $instance->api($instance->fixtures->tokens[$actor], $route['method'], $path, $body)
        : $instance->web($actor === 'guest' ? null : $actor, $route['method'], $path, $body, ['Accept' => $route['method'] === 'GET' && ! str_starts_with($route['uri'], 'canvas/') ? 'text/html' : 'application/json', 'X-Canvas-Team' => (string) $instance->fixtures->sides['store']->team->id]);
    $effects = $instance->effects();
    $texts = $written && $effects !== [] ? $instance->written() : [];
    if ($effects !== []) {
        $instance->reset();
    }

    return ['status' => $reply->getStatusCode(), 'location' => $reply->getHeaderLine('Location'), 'body' => (string) $reply->getBody(), 'effects' => $effects, 'written' => $texts];
}

function goAccessNote(string $file, array $lines): void
{
    if ($directory = getenv('LARAVEL_GO_ACCESS_NOTES')) {
        file_put_contents("$directory/$file", implode("\n", $lines)."\n");
    }
}

it('answers for a record that the user cannot see as for a missing record', function (string $actor, string $side) {
    $instance = goAccessTeams();
    ['store' => $own, $side => $foreign] = $instance->fixtures->sides;
    [$failures, $unclear] = [[], []];
    foreach (goAccessRoutes() as $route) {
        foreach ($route['parameters'] as $parameter) {
            $key = $foreign->key($route['uri'], $route['method'], $parameter);
            if ($key === null) {
                continue;
            }
            $missing = is_int($key) ? 987654 : ($parameter === 'link_id' ? 'application:987654|postgresql:987654' : 'missing-record');
            $answers = [];
            foreach (['foreign' => $key, 'missing' => $missing, 'own' => null] as $name => $value) {
                $answers[$name] = $answer = goAccessSend($instance, $actor, $route, goAccessPath($own, $route, $value === null ? [] : [$parameter => $value]), ['name' => 'changed.txt', 'password' => 'password']);
                $answers[$name]['text'] = str_starts_with(ltrim($answer['body']), '{') ? str_replace([(string) $value, rawurlencode((string) $value)], '<key>', $answer['body']) : '';
                $answers[$name]['location'] = str_replace([(string) $value, rawurlencode((string) $value)], '<key>', $answer['location']);
            }
            $name = "{$route['method']} {$route['uri']} | $parameter";
            ['foreign' => $a, 'missing' => $b, 'own' => $c] = $answers;
            $short = fn (array $answer): string => "{$answer['status']} {$answer['location']} ".implode(',', $answer['effects']).' '.mb_substr($answer['text'], 0, 160);
            $leak = str_contains(str_replace((string) $key, '', $a['body']), "$side-") || str_contains($a['body'], "hush-$side");
            if (! $leak && ($name === 'POST invitations/{uuid} | uuid' || $side === 'sibling' && in_array($a['status'], [403, 404, 422], true) && $b['status'] >= 400)) {
                continue; // The uuid of an invitation is its secret, and a user may learn that the own team has a record.
            }
            if ($leak || [$a['status'], $a['location'], $a['text'], $a['effects']] !== [$b['status'], $b['location'], $b['text'], $b['effects']]) {
                $failures[] = "$name: ".($leak ? 'shows the record '.mb_substr(strstr(str_replace((string) $key, '', $a['body']), "$side-") ?: '', 0, 200).', ' : '').$short($a).' | missing: '.$short($b);
            } elseif ($c['status'] === $b['status']) {
                $unclear[] = "$name: own answers like missing: ".$short($c);
            }
        }
    }
    goAccessNote("unclear-$side.txt", $unclear);
    expect($failures)->toBe([], implode("\n", $failures).$instance->errors());
})->with(['another team' => ['owner', 'other'], 'a project without a grant' => ['granted', 'sibling']]);

it('gives no access without a login', function () {
    $instance = goAccessTeams();
    $failures = [];
    // Pages and calls that work without a login, or check a signature or a token of their own.
    $public = '#^(login|register|forgot-password|reset-password|two-factor-challenge|passkeys/login|auth/|reicons\.svg|broadcasting/auth|terminal/session/end|resend/|webhooks/|mcp$|livewire/|sanctum/|api/feedback|api(/v1)?/health|api/v1/auth/oidc/token)#';
    foreach (goAccessRoutes() as $route) {
        $answer = goAccessSend($instance, 'guest', $route, goAccessPath($instance->fixtures->sides['store'], $route));
        $refused = $answer['status'] === 401 || $answer['status'] === 302 && str_ends_with($answer['location'], '/login');
        if (! $refused && ! preg_match($public, $route['uri']) || str_contains($answer['body'], 'hush-') || array_diff($answer['effects'], ['INSERT audit_events']) !== []) {
            $failures[] = "{$route['method']} {$route['uri']}: {$answer['status']} ".implode(',', $answer['effects']);
        }
    }
    expect($failures)->toBe([], implode("\n", $failures));
});

it('lets a member without write access change nothing and read no secret', function (string $actor) {
    $instance = goAccessTeams();
    $failures = [];
    // The own account, reads that ask the server, and the last seen state of the server.
    $own = '#^(logout|shell/|resources/layout/\{type\}/\{uuid\}/star|servers/layout/\{uuid\}/star|dashboard/|profile|user/)#';
    $harmless = ['INSERT audit_events', 'ssh', 'UPDATE server_settings', 'UPDATE servers'];
    $reads = '#(/internal-hostname|/rollback/images|/targets|/read|/copy|/download|/timestamps|/unmanaged|/dynamic/list|/images/list|/sysbox|logs(/\w+)?|/poll|/status|/check)$#';
    foreach (goAccessRoutes() as $route) {
        if (! $route['api'] && $actor === 'read') {
            continue;
        }
        $answer = goAccessSend($instance, $actor, $route, goAccessPath($instance->fixtures->sides['store'], $route), ['name' => 'new', 'password' => 'password']);
        // The first page view of a resource saves the hash of its settings.
        $effects = array_diff($answer['effects'], $harmless, $route['method'] === 'GET' ? ['UPDATE services', 'UPDATE standalone_postgresqls'] : []);
        $asks = in_array('ssh', $answer['effects'], true) && $route['method'] !== 'GET' && ! preg_match($reads, $route['uri']);
        if (str_contains($answer['body'], 'hush-') || ($effects !== [] || $asks) && ! preg_match($own, $route['uri'])) {
            preg_match('/hush-[\w-]+/', $answer['body'], $secret);
            $failures[] = "{$route['method']} {$route['uri']}: {$answer['status']} ".implode(',', $answer['effects']).' '.($secret[0] ?? '');
        }
    }
    expect($failures)->toBe([], implode("\n", $failures));
})->with(['a member of the team' => 'member', 'a token that can only read' => 'read']);

it('opens nothing in a team that requires two-factor authentication for a user without it', function (string $actor) {
    $instance = goAccessTeams();
    $store = $instance->fixtures->sides['store'];
    foreach (['public', 'snapshot'] as $schema) {
        DB::table("$schema.teams")->where('name', 'Store')->update(['is_two_factor_required' => true]);
        // The session of this user has the other team open.
        DB::table("$schema.team_user")->insert(['id' => 900_000, 'team_id' => $store->team->id, 'user_id' => $instance->fixtures->users['stranger']->id, 'role' => 'owner']);
    }
    Cache::flush();
    $instance->reset();
    $failures = [];
    // Without a login, the setup itself, the change to another team, and the check of an open terminal, which uses the team of its server.
    $open = '#^(select-team|terminal/session/check|login|register|logout|forgot-password|reset-password|two-factor|passkeys/|user/|auth/|reicons\.svg|webhooks/|resend/|mcp$|livewire/|sanctum/|terminal/session/end|force-password-reset|api/)#';
    foreach (goAccessRoutes() as $route) {
        $isOfTeam = array_filter($route['parameters'], fn (string $parameter): bool => $store->key($route['uri'], $route['method'], $parameter) !== null) !== [];
        if (preg_match($open, $route['uri']) || $actor === 'stranger' && ! $isOfTeam) {
            continue;
        }
        if ($actor === 'stranger') {
            $instance->reset();
        }
        $answer = goAccessSend($instance, $actor, $route, goAccessPath($store, $route), ['name' => 'new', 'password' => 'password']);
        $refused = in_array($answer['status'], [403, 404], true) || $answer['status'] === 302 && str_contains($answer['location'], 'two-factor');
        // Some actions check the form first, or tell in a message that they found nothing.
        $shown = str_replace(array_map(fn (string $parameter): string => (string) $store->key($route['uri'], $route['method'], $parameter), $route['parameters']), '', $answer['body']);
        $refused = $refused || $actor === 'stranger' && ! preg_match('/hush-store|(?<![\w-])store[- ]\w+/', $shown);
        // A direct link opens the team of its record first, and the user keeps this choice.
        if (! $refused || array_diff($answer['effects'], ['INSERT audit_events', ...$route['method'] === 'GET' ? ['UPDATE users'] : []]) !== []) {
            $failures[] = "{$route['method']} {$route['uri']}: {$answer['status']} {$answer['location']} ".implode(',', $answer['effects']).' '.mb_substr($answer['body'], 0, 200);
        }
    }
    expect($failures)->toBe([], implode("\n", $failures));
})->with(['the team is open' => 'owner', 'another team is open' => 'stranger']);

it('opens the areas of the instance only for an instance admin', function () {
    $instance = goAccessTeams();
    [$failures, $pages, $answers] = [[], 0, []];
    foreach (goAccessRoutes() as $route) {
        if ($route['api'] || ! preg_match('#^(settings|admin|horizon|team/admin-view|shell/upgrade)(/|$)#', $route['uri'])) {
            continue;
        }
        $path = goAccessPath($instance->fixtures->sides['store'], $route);
        $body = ['name' => 'new', 'password' => 'password', 'search' => 'o', 'email' => 'new@example.com', 'is_registration_enabled' => true, 'enabled' => true];
        $opens = fn (array $answer): bool => $answer['status'] === 200 && $answer['body'] !== '[]';
        $answer = goAccessSend($instance, 'owner', $route, $path, $body);
        if ($route['method'] === 'GET' && $opens($answer) || array_diff($answer['effects'], ['INSERT audit_events']) !== []) {
            $failures[] = "{$route['method']} {$route['uri']}: {$answer['status']} ".implode(',', $answer['effects']).' '.mb_substr($answer['body'], 0, 300);
        }
        $admin = $route['method'] === 'GET' ? goAccessSend($instance, 'admin', $route, $path) : null;
        $pages += $admin !== null && $opens($admin);
        $answers[] = "{$route['method']} {$route['uri']}: {$answer['status']} {$answer['location']} ".mb_substr($answer['body'], 0, 120).' | admin: '.($admin['status'] ?? '');
    }
    goAccessNote('instance.txt', $answers);
    expect($failures)->toBe([], implode("\n", $failures))->and($pages)->toBeGreaterThan(6);
});

it('shows and changes only records that the user can see through the MCP server', function (string $actor, string $side) {
    $instance = goAccessTeams();
    ['store' => $own, $side => $foreign] = $instance->fixtures->sides;
    $call = fn (string $method, array $parameters) => json_decode((string) $instance->api($instance->fixtures->tokens[$actor], 'POST', '/mcp', ['jsonrpc' => '2.0', 'id' => 1, 'method' => $method, 'params' => (object) $parameters], ['Accept' => 'application/json, text/event-stream'])->getBody(), true);
    [$tools, $cursor] = [[], null];
    do {
        $page = $call('tools/list', array_filter(['cursor' => $cursor]))['result'];
        [$tools, $cursor] = [[...$tools, ...$page['tools']], $page['nextCursor'] ?? null];
    } while ($cursor !== null);
    [$failures, $answered, $checks] = [[], [], 0];
    $kinds = ['server', 'project', 'environment', 'application', 'database', 'service', 'service_application', 'service_database', 'task', 'backup', 'deployment', 's3', 'key', 'cloud_token', 'integration', 'script', 'github', 'gitlab', 'tag', 'destination', 'revision', 'config_link', 'volume', 'file'];
    foreach ($tools as $tool) {
        $properties = $tool['inputSchema']['properties'] ?? [];
        $actions = $properties['action']['enum'] ?? [null];
        foreach ($actions as $action) {
            foreach (isset($properties['resource']) ? ['application', 'database', 'service', 'server'] : [null] as $resource) {
                $base = array_filter(['action' => $action, 'resource' => $resource, 'confirm' => isset($properties['confirm']) ?: null], fn (mixed $value): bool => $value !== null);
                foreach ($properties as $name => $property) {
                    if (! str_ends_with($name, 'uuid')) {
                        continue;
                    }
                    foreach ($kinds as $kind) {
                        if ($name !== 'uuid' && ! str_starts_with(str_replace(['github_app', 'scheduled_backup', 'storage'], ['github', 'backup', 's3'], $name), $kind.'_uuid')) {
                            continue;
                        }
                        $key = $foreign->of[$kind]->{$kind === 'deployment' ? 'deployment_uuid' : 'uuid'};
                        $reply = $call('tools/call', ['name' => $tool['name'], 'arguments' => (object) ([$name => $key] + $base)]);
                        $text = str_replace($key, '', json_encode($reply));
                        $effects = array_diff($instance->effects(), ['INSERT audit_events']);
                        if (preg_match("/hush-$side|(?<![\w-]){$side}[- ]\w+/", $text, $match) || $effects !== []) {
                            $failures[] = "{$tool['name']} $action $resource $name=$kind: ".($match[0] ?? '').' '.implode(',', $effects);
                        }
                        $answered[] = "{$tool['name']} $action $resource $name=$kind: ".mb_substr($text, 0, 200);
                        $checks++;
                        if ($effects !== []) {
                            $instance->reset();
                        }
                    }
                }
            }
        }
    }
    goAccessNote("mcp-$side.txt", $answered);
    expect($failures)->toBe([], implode("\n", $failures).$instance->errors())->and($checks)->toBeGreaterThan(100);
})->with(['another team' => ['owner', 'other'], 'a project without a grant' => ['granted', 'sibling']]);

/** A value for a field that a request refused with $error. */
function goAccessGuess(string $field, string $error, int $try, mixed $own): mixed
{
    $choices = ['type' => ['persistent', 'application', 'file'], 'provider' => ['github', 'hetzner', 'cloudflare'], 'mode' => ['git', '0644', 'api'], 'build_pack' => ['static', 'dockerfile'], 'role' => ['member'], 'level' => ['read'],
        'source' => ['server', 's3'], 'source_type' => ['service', 'template'], 'git_type' => ['github'], 'frequency' => ['daily'], 'git_repository' => ['https://github.com/coollabsio/coolify'], 'git_branch' => ['main'], 'ports_exposes' => ['80']];

    return match (true) {
        isset($choices[$field]) => $choices[$field][$try % count($choices[$field])],
        str_contains($error, 'must be a string') && $own !== null => is_array($own) ? 'new' : (string) $own,
        $own !== null => $own,
        str_contains($error, 'integer') || str_contains($error, 'number') => 5,
        str_contains($error, 'true or false') => true,
        str_contains($error, 'array') => [],
        str_contains($error, 'base64') => base64_encode("FROM nginx\n"),
        str_contains($error, 'UUID') => '00000000-0000-4000-8000-000000000000',
        (bool) preg_match('/email/i', $field) => 'new@example.com',
        (bool) preg_match('/url|domain|fqdn|endpoint/i', $field) => 'https://new.example.com',
        (bool) preg_match('/path|directory/i', $field) => '/new',
        default => 'new',
    };
}

it('refuses a record that the user cannot see in the body of a request', function (string $actor, string $side, string $mark) {
    if (! getenv('LARAVEL_GO_ACCESS_BODIES')) {
        $this->markTestSkipped('It takes half an hour for each actor. Set LARAVEL_GO_ACCESS_BODIES=1.');
    }
    $instance = goAccessTeams();
    ['store' => $own, $side => $foreign] = $instance->fixtures->sides;
    [$failures, $answers] = [[], []];
    foreach (goAccessRoutes() as $route) {
        if ($route['method'] === 'GET') {
            continue;
        }
        $path = goAccessPath($own, $route);
        $ids = array_merge(...array_values($own->fields($route['uri'])));
        $body = array_diff_key($ids, array_flip($route['parameters'])) + ['name' => 'new', 'password' => 'password', 'key' => 'TOKEN'];
        for ($try = 0; $try < 7; $try++) { // Give each required field, and leave out each unknown field.
            $answer = goAccessSend($instance, $actor, $route, $path, $body);
            $errors = json_decode($answer['body'], true)['errors'] ?? [];
            if ($answer['status'] !== 422 || ! is_array($errors) || $errors === []) {
                break;
            }
            foreach ($errors as $field => $messages) {
                if (is_int($field)) { // A list of the fields that the route does not know.
                    is_string($messages) && array_key_exists($messages, $body) && $body = array_diff_key($body, [$messages => 0]);

                    continue;
                }
                [$field, $text] = [explode('.', $field)[0], json_encode($messages)];
                if (preg_match('/not allowed|not both|only one|prohibited/', $text)) {
                    unset($body[$field]);
                } else {
                    $body[$field] = goAccessGuess($field, $text, $try, $ids[$field] ?? null);
                }
            }
        }
        $answers[] = "{$answer['status']} {$route['method']} {$route['uri']} [".implode(',', $answer['effects']).'] '.mb_substr(preg_replace('/\s+/', ' ', $answer['body']), 0, 200);
        if (in_array($answer['status'], [401, 403, 404, 405], true)) {
            continue;
        }
        foreach ($foreign->fields($route['uri']) as $kind => $fields) {
            unset($fields['pull_request_id'], $fields['pullRequestId']); // A number, which each application has.
            $fields = array_intersect_key($fields, $body + array_flip($route['parameters']));
            if ($fields === []) {
                continue;
            }
            $answer = goAccessSend($instance, $actor, $route, $path, $fields + $body, written: true);
            $texts = ['answer' => str_replace(array_map(fn (mixed $value): string => trim(json_encode($value), '[]'), array_values($fields)), '', $answer['body'])] + $answer['written'];
            // The backup form has the names of the S3 storages of the team.
            $texts['answer'] = preg_replace('/"s3Storages":\[.*?\]/', '', $texts['answer']);
            if (str_ends_with($route['uri'], '/tags/attach') && $actor === 'granted') {
                unset($texts['taggables']); // The tags belong to the whole team.
            }
            foreach ($texts as $place => $text) {
                if (preg_match("/hush-$side|(?<!\d)$mark\d{4}(?!\d)|(?<![\w-])$side-\w+/", $text, $match, PREG_OFFSET_CAPTURE)) {
                    $failures[] = "{$route['method']} {$route['uri']} | $kind: {$answer['status']} $place: ".mb_substr(str_replace("\n", ' ', substr($text, max(0, $match[0][1] - 80), 220)), 0, 220);
                }
            }
        }
    }
    goAccessNote("bodies-$actor.txt", $answers);
    goAccessNote("log-$actor.txt", [$instance->errors()]);
    goAccessNote("bodies-$actor-failures.txt", $failures);
    expect($failures)->toBe([], implode("\n", $failures).$instance->errors());
})->with(['another team' => ['owner', 'other', '70'], 'a project without a grant' => ['granted', 'sibling', '80']]);
