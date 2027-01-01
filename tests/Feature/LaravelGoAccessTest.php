<?php

/**
 * Checks the access rules of the Go API and the Go web server, without PHP. Run it with scripts/test-laravel-go-access.
 */
use App\Jobs\CleanupInstanceStuffsJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Support\DatabaseOperationReservation;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Tests\Support\LaravelGoAccess\Instance;
use Tests\Support\LaravelGoAccess\Records;
use Tests\Support\LaravelGoWorkers;

require_once __DIR__.'/../Support/AuthorizationMatrix.php';

beforeEach(function () {
    if (! getenv('LARAVEL_GO_COOLIFY')) {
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
    $clusterImport = ['import_id' => $world['cluster_import'], 'state' => 'succeeded', 'source' => 's3', 'bytes_done' => 1, 'bytes_total' => 1, 'updated_at' => now()->toIso8601String()];
    $only = (string) getenv('LARAVEL_GO_ACCESS_ONLY');
    foreach ($matrix['operations'] as $operation) {
        [$method, $path] = explode(' ', $operation['operation'], 2);
        if ($method === 'ui' || ($only !== '' && preg_match("#$only#", $operation['operation']) !== 1)) {
            continue; // The Svelte pages have a route for each action.
        }
        $differences = GO_ACCESS_DIFFERENCES[$operation['operation']] ?? [];
        if ($operation['operation'] === 'POST /servers/clusters') {
            $operation['allow'] = 302; // PHP renders the list in the answer, and Go redirects to it.
        }
        foreach ($operation['expect'] as $name => $expected) {
            $expected = $expected === 'login' ? $expected : $differences[$name] ?? $differences['*'] ?? $expected;
            if ($name === 'member_other_session' && (string) $expected === '404' && preg_match('#^/(project/.+/cluster-|cluster-server/[^/]+/(activity/list|logs/events|metrics/data))#', $path) === 1) {
                // A page keeps its record after a team switch in another tab, with the rights in the team of the record.
                $expected = $operation['expect']['member'];
            }
            if ($operation['instance']['transactional_email'] ?? false) {
                InstanceSettings::findOrFail(0)->forceFill(['smtp_enabled' => true, 'smtp_host' => '127.0.0.1', 'smtp_port' => $smtp, 'smtp_encryption' => 'none', 'smtp_from_address' => 'coolify@matrix.invalid', 'smtp_from_name' => 'Coolify'])->saveQuietly();
                Cache::flush();
            }
            $instance->world->rules([], [
                ['match' => 'api.doppler.com', 'body' => ['TOKEN' => 'secret']],
                ['match' => 'registry-1.docker.io', 'status' => 503],
                ['match' => 'auth.docker.io', 'status' => 503],
            ]);
            // reset() empties Redis.
            LaravelGoWorkers::report($matrix['fixture']['records']['worker_host']['value']);
            // A deployment refuses a server whose resource data is older than five minutes, and this loop takes longer.
            $world['node']->update(['metadata' => ['received_at' => now()->toIso8601String()] + $world['node']->metadata]);
            Cache::store('redis')->put('node-database-import:'.$world['cluster_database']->id, $clusterImport, 3600);
            [$actor, $target, $isApi] = [$actors[$name], authzMatrixPath($path, $world), str_starts_with($path, '/api/')];
            $body = authzMatrixBody($operation['body'] ?? [], $actor, $world);
            if ($method === 'GET' && $body !== []) {
                // A browser sends the fields of a GET request in the address. Laravel also reads them from a JSON body.
                [$target, $body] = ["$target?".http_build_query($body), []];
            }
            // A form error is a redirect for a browser, and 422 for the requests of the pages.
            $headers = ($operation['allow'] ?? 200) === 422 && $actor['user'] !== null ? ['Accept' => 'application/json'] : [];
            $reply = $isApi ? $instance->api($actor['token'], $method, $target, $body) : $instance->web($actor['user'] === null ? null : $name, $method, $target, $body, $headers);
            $actual = authzMatrixOutcome($reply->getStatusCode(), $reply->getHeaderLine('Location') ?: null, (string) $reply->getBody(), $operation, $isApi ? 'api' : 'page');
            if ($actual !== (string) $expected) {
                $failures[] = "{$operation['operation']} | $name: $actual, not $expected";
            }
            if ($method !== 'GET' || $name === 'member_other_session') { // A direct link switches the team of the session.
                $instance->reset();
            }
        }
    }
    expect($failures)->toBe([], implode("\n", $failures).$instance->errors());
});

/** The records of the team "store", of "sibling" in another project of the same team, and of the team "other". */
function goAccessTeams(array $settings = []): Instance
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
        $users['writer'] = $user('writer', $store, 'member', [['scope' => 'team', 'levels' => ['read', 'write', 'deploy', 'delete']]]);
        $all = ['read', 'write', 'deploy', 'delete'];
        $tokens = [
            'guest' => null,
            'owner' => $users['owner']->createToken('owner', ['root'], teamId: $store->id)->plainTextToken,
            'member' => $users['member']->createToken('member', $all, teamId: $store->id)->plainTextToken,
            'granted' => $users['granted']->createToken('granted', $all, teamId: $store->id)->plainTextToken,
            'read' => $users['owner']->createToken('read', ['read'], teamId: $store->id)->plainTextToken,
            'change' => $users['owner']->createToken('change', ['read', 'write'], teamId: $store->id)->plainTextToken,
            'writer' => $users['writer']->createToken('writer', $all, teamId: $store->id)->plainTextToken,
        ];
        $users['granted']->tokens()->where('name', 'granted')->firstOrFail()->update(['scopes' => [['scope' => 'project', 'uuid' => 'store-project']]]);
        Queue::swap($queue);

        return (object) compact('users', 'sides', 'tokens');
    }, settings: $settings);
    $instance->ready(array_map(fn (User $user): string => $user->email, $instance->fixtures->users));

    return $instance;
}

/** @return list<array{method: string, uri: string, api: bool, parameters: list<string>}> each route of the API and the web server */
function goAccessRoutes(): array
{
    $routes = [];
    foreach (['generated', 'routes'] as $file) {
        foreach (json_decode(file_get_contents(base_path("backend/bootstrap/web/$file.json")), true)['routes'] as $route) {
            $routes[] = [explode('|', $route['methods'])[0], $route['uri'], false];
        }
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
    $public = '#^(login|register|forgot-password|reset-password|two-factor-challenge|passkeys/login|auth/|reicons\.svg|broadcasting/auth|terminal/session/end|resend/|webhooks/|mcp$|livewire/|sanctum/|api/feedback|api(/v1)?/health|api/v1/auth/oidc/token|api/v1/sentinel/control/assignment)#';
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
    $harmless = ['INSERT audit_events', 'ssh', 'UPDATE server_settings', 'UPDATE servers', 'job App\Actions\Docker\GetContainersStatus'];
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

it('accepts an invitation for an address that nobody verified only with its link', function (bool $verified, string $query, int $status, bool $joins) {
    $instance = goAccessTeams();
    $store = $instance->fixtures->sides['store']->team;
    foreach (['public', 'snapshot'] as $schema) {
        DB::table("$schema.users")->where('name', 'stranger')->update(['email_verified_at' => $verified ? now() : null]);
        DB::table("$schema.team_invitations")->insert(['id' => 900_000, 'uuid' => 'new-invitation', 'team_id' => $store->id, 'email' => 'stranger@example.com', 'role' => 'admin', 'via' => 'link',
            'link' => encrypt('https://coolify.test/invitations/new-invitation?token=right-token', false), 'created_at' => now(), 'updated_at' => now()]);
    }
    expect(str_contains((string) $instance->web('stranger', 'GET', '/')->getBody(), 'new-invitation'))->toBe($verified);
    expect($instance->web('stranger', 'POST', "/invitations/new-invitation$query")->getStatusCode())->toBe($status)
        ->and(DB::table('team_user')->where(['team_id' => $store->id, 'user_id' => $instance->fixtures->users['stranger']->id, 'role' => 'admin'])->exists())->toBe($joins);
})->with(['verified' => [true, '', 302, true], 'not verified' => [false, '', 400, false], 'a wrong link' => [false, '?token=wrong-token', 400, false], 'the link' => [false, '?token=right-token', 302, true]]);

/** The link of the invitation that the owner of the store makes for the address with the form. */
function goAccessInvite(Instance $instance, string $email): object
{
    $reply = $instance->web('owner', 'POST', '/team/members/invitations', ['teamId' => $instance->fixtures->sides['store']->team->id, 'email' => $email, 'role' => 'admin', 'via' => 'link'], ['Accept' => 'application/json']);
    $invitation = DB::table('team_invitations')->where('email', $email)->where('uuid', 'not like', 'store-%')->first();
    expect($invitation)->not->toBeNull($reply->getStatusCode().' '.$reply->getBody().$instance->errors());
    $link = Crypt::decryptString($invitation->link);
    parse_str((string) parse_url($link, PHP_URL_QUERY), $query);

    return (object) ['id' => $invitation->id, 'uuid' => $invitation->uuid, 'path' => parse_url($link, PHP_URL_PATH), 'token' => $query['token'] ?? null];
}

it('lets an invited user without a verified address join with the link of the form', function () {
    $instance = goAccessTeams();
    $stranger = $instance->fixtures->users['stranger']->id;
    $member = ['team_id' => $instance->fixtures->sides['store']->team->id, 'user_id' => $stranger];
    DB::table('users')->where('id', $stranger)->update(['email_verified_at' => null]);
    $invitation = goAccessInvite($instance, 'stranger@example.com');
    foreach (['', '?token=', '?token=wrong-token', '?token[]=wrong-token'] as $query) {
        foreach (['GET', 'POST'] as $method) {
            $reply = $instance->web('stranger', $method, $invitation->path.$query);
            expect($reply->getStatusCode())->toBe(400, "$method $query")->and((string) $reply->getBody())->toContain('Verify your email address, or open the invitation link that you received. If the link does not work, ask the team admin who invited you for a new link.');
        }
    }
    expect(DB::table('team_user')->where($member)->exists())->toBeFalse()->and((string) $instance->web('stranger', 'GET', '/')->getBody())->not->toContain($invitation->uuid);
    // Another user cannot use the link.
    foreach ([now(), null] as $verified) {
        DB::table('users')->where('name', 'admin')->update(['email_verified_at' => $verified]);
        expect($instance->web('admin', 'POST', "$invitation->path?token=$invitation->token")->getStatusCode())->toBe(400);
    }

    expect($invitation->token)->toBeString()->and(strlen($invitation->token))->toBe(64)
        ->and($instance->web('stranger', 'GET', "$invitation->path?token=$invitation->token")->getStatusCode())->toBe(200)
        ->and($instance->web('stranger', 'POST', "$invitation->path?token=$invitation->token")->getStatusCode())->toBe(302)
        ->and(DB::table('team_user')->where($member)->value('role'))->toBe('admin')
        ->and(DB::table('users')->where('id', $stranger)->value('email_verified_at'))->toBeNull()
        ->and(DB::table('team_invitations')->where('id', $invitation->id)->exists())->toBeFalse();
});

it('lists and accepts an invitation without its link after the verification of the address', function () {
    $instance = goAccessTeams();
    DB::table('users')->where('name', 'stranger')->update(['email_verified_at' => null]);
    $invitation = goAccessInvite($instance, 'stranger@example.com');
    DB::table('users')->where('name', 'stranger')->update(['email_verified_at' => now()]);
    expect((string) $instance->web('stranger', 'GET', '/')->getBody())->toContain($invitation->uuid)
        ->and($instance->web('stranger', 'POST', $invitation->path)->getStatusCode())->toBe(302);
});

it('refuses an invitation without a token in its link for an address that nobody verified', function (string $query) {
    $instance = goAccessTeams();
    DB::table('users')->where('name', 'stranger')->update(['email_verified_at' => null]);
    DB::table('team_invitations')->insert(['uuid' => 'older-invitation', 'team_id' => $instance->fixtures->sides['store']->team->id, 'email' => 'stranger@example.com', 'role' => 'admin', 'via' => 'link',
        'link' => encrypt('https://coolify.test/invitations/older-invitation', false), 'created_at' => now(), 'updated_at' => now()]);
    expect($instance->web('stranger', 'POST', "/invitations/older-invitation$query")->getStatusCode())->toBe(400);
})->with(['no token' => '', 'an empty token' => '?token=']);

it('verifies the address of an invited account with a password reset', function (array $account, ?string $verified, int $audits) {
    $instance = goAccessTeams();
    DB::table('users')->where('name', 'stranger')->update($account + ['email_verified_at' => null]);
    DB::table('password_reset_tokens')->insert(['email' => 'stranger@example.com', 'token' => password_hash('known-token', PASSWORD_BCRYPT, ['cost' => 4]), 'created_at' => now()]);
    $instance->world->rules([], [['match' => 'api.pwnedpasswords.com', 'body' => "0018A45C4D1DEF81644B54AB7F969B88D65:3\r\n"]]);
    $instance->browse(function (Closure $send) use ($instance): void {
        $reply = $send('POST', '/reset-password', ['token' => 'known-token', 'email' => 'stranger@example.com', 'password' => 'N3w! password', 'password_confirmation' => 'N3w! password']);
        expect(password_verify('N3w! password', DB::table('users')->where('name', 'stranger')->value('password')))->toBeTrue($reply->getStatusCode().' '.$reply->getBody().$instance->errors());
    });
    $user = DB::table('users')->where('name', 'stranger')->first();
    expect($user->created_by_invitation)->toBeFalse()
        ->and($verified === 'now' ? $user->email_verified_at !== null : $user->email_verified_at === $verified)->toBeTrue("verified at: $user->email_verified_at")
        ->and(DB::table('audit_events')->where(['event' => 'auth.user.email_verified', 'level' => 'info', 'actor_id' => $user->id])->count())->toBe($audits);
})->with([
    'invited' => [['created_by_invitation' => true], 'now', 1], 'invited and verified' => [['created_by_invitation' => true, 'email_verified_at' => '2026-01-01 00:00:00'], '2026-01-01 00:00:00', 0],
    'registered' => [['created_by_invitation' => false], null, 0],
]);

it('keeps the tags of the team from users and tokens with access to one project', function () {
    $instance = goAccessTeams();
    $user = $instance->fixtures->users['granted'];
    // This token has no scopes, so it asks for more than the user has.
    $plain = $user->createToken('plain', ['read', 'write', 'delete'], teamId: $instance->fixtures->sides['store']->team->id)->plainTextToken;
    $tag = DB::table('tags')->where('team_id', $instance->fixtures->sides['store']->team->id)->value('uuid');
    $mcp = fn (string $token): string => (string) $instance->api($token, 'POST', '/mcp', ['jsonrpc' => '2.0', 'id' => 1, 'method' => 'tools/call', 'params' => ['name' => 'list_tags', 'arguments' => (object) []]], ['Accept' => 'application/json, text/event-stream'])->getBody();
    foreach (['more access than you have' => $plain, 'Tool [list_tags] not found.' => $instance->fixtures->tokens['granted']] as $refusal => $token) {
        foreach ([['GET', ''], ['POST', ''], ['PATCH', "/$tag"], ['PATCH', '/unknown'], ['DELETE', "/$tag"], ['DELETE', '/unknown']] as [$method, $path]) {
            expect($instance->api($token, $method, "/api/v1/tags$path", ['name' => 'new-name'])->getStatusCode())->toBe(403, "$method $path");
        }
        expect($mcp($token))->toContain($refusal)->not->toContain($tag);
    }
    expect($mcp($instance->fixtures->tokens['read']))->toContain($tag);
});

it('shows no credentials of a repository address to a member', function () {
    $instance = goAccessTeams();
    $store = $instance->fixtures->sides['store'];
    $app = $store->of['application'];
    $app->forceFill(['git_repository' => 'https://user:hush-old@git.example.com/a/b.git'])->saveQuietly();
    DB::table('application_deployment_queues')->where('application_id', $app->id)->where('status', '!=', 'finished')->delete();
    ApplicationDeploymentQueue::forceCreate(['application_id' => $app->id, 'deployment_uuid' => 'store-finished', 'status' => 'finished', 'pull_request_id' => 0, 'server_id' => $app->destination->server_id,
        'commit' => 'HEAD', 'finished_at' => now(), 'configuration_snapshot' => $app->refresh()->deploymentConfigurationSnapshot()]);
    $app->forceFill(['config_hash' => 'x', 'status' => 'running:healthy', 'git_repository' => 'https://user:hush-new@git.example.com/a/b.git'])->saveQuietly();

    $page = html_entity_decode((string) $instance->web('member', 'GET', '/project/store-project/environment/'.$app->environment->uuid.'/application/store-application')->getBody());
    expect($page)->toContain('git_repository')->not->toContain('hush-old')->not->toContain('hush-new');

    $mcp = fn (string $method, array $parameters): string => (string) $instance->api($instance->fixtures->tokens['read'], 'POST', '/mcp', ['jsonrpc' => '2.0', 'id' => 1, 'method' => $method, 'params' => $parameters], ['Accept' => 'application/json, text/event-stream'])->getBody();
    $search = fn (string $text): string => $mcp('tools/call', ['name' => 'search_resources', 'arguments' => ['query' => $text]]);
    expect($mcp('tools/call', ['name' => 'list_applications', 'arguments' => (object) []]))->toContain('git.example.com')->not->toContain('hush-new')
        ->and($mcp('resources/read', ['uri' => 'coolify://application/store-application']))->toContain('git.example.com')->not->toContain('hush-new')
        ->and($search('git.example.com/a'))->toContain('store-application')
        ->and($search('https://git.example.com/a/b.git'))->toContain('store-application')
        ->and($search('https://git.example.com/other/b.git'))->not->toContain('store-application')
        ->and($search('hush-ne'))->not->toContain('store-application');
});

/** A coolify.json with one new service. */
function goAccessConfigFile(array $service): string
{
    return json_encode(['version' => 1, 'environments' => ['production' => ['branch' => 'main']], 'resources' => ['new-service' => $service + [
        'type' => 'service', 'name' => 'new service', 'server' => 'store server', 'compose' => "services:\n  web:\n    image: nginx\n"]]], JSON_UNESCAPED_SLASHES);
}

it('applies a coolify.json only with shared variables that the user can read', function (array $service) {
    $instance = goAccessTeams();
    foreach (['writer' => 422, 'owner' => 202] as $actor => $status) {
        $reply = $instance->api($instance->fixtures->tokens[$actor], 'POST', '/api/v1/config/links/store-config/apply', ['file' => goAccessConfigFile($service)]);
        expect($reply->getStatusCode())->toBe($status, "$actor: ".$reply->getBody())
            ->and(DB::table('environment_config_revisions')->whereNotIn('uuid', DB::table('snapshot.environment_config_revisions')->select('uuid'))->pluck('status')->all())->toBe([$status === 422 ? 'failed' : 'planned']);
        $status === 422 && expect((string) $reply->getBody())->toContain('You cannot reference the shared variable');
        $instance->reset();
    }
})->with([
    'a reference' => [['env' => ['A' => ['ref' => 'team.STORE_TEAM']]]], 'a value' => [['env' => ['A' => ['value' => 'x {{ server.STORE_SERVER }}']]]],
    'a Compose file' => [['compose' => "services:\n  web:\n    image: nginx\n    environment:\n      - A={{team.STORE_TEAM}}\n"]],
]);

it('keeps the references in the saved values of a resource that a coolify.json adopts', function () {
    $instance = goAccessTeams();
    $compose = "services:\n  web:\n    image: nginx\n    environment:\n      - A={{team.STORE_TEAM}}\n";
    $service = $instance->fixtures->sides['store']->of['service'];
    // A service from a template, whose Compose file is not a value of coolify.json.
    DB::table('services')->where('id', $service->id)->update(['service_type' => 'uptime-kuma', 'docker_compose_raw' => $compose]);
    foreach ([[false, 'prefix {{team.STORE_TEAM}}'], [true, 'prefix {{team.PREVIEW}}']] as [$isPreview, $value]) {
        EnvironmentVariable::create(['key' => 'B', 'value' => $value, 'is_preview' => $isPreview, 'resourceable_type' => $service->getMorphClass(), 'resourceable_id' => $service->id]);
    }
    foreach ([[false, 'x {{'], [true, 'team.SPLIT}}']] as [$isPreview, $value]) {
        EnvironmentVariable::create(['key' => 'D', 'value' => $value, 'is_preview' => $isPreview, 'resourceable_type' => $service->getMorphClass(), 'resourceable_id' => $service->id]);
    }
    // Without a saved preview, the preview follows production.
    EnvironmentVariable::create(['key' => 'E', 'value' => 'saved-secret {{team.STORE_TEAM}}', 'is_preview' => false, 'resourceable_type' => $service->getMorphClass(), 'resourceable_id' => $service->id]);
    $plan = function (array $changes) use ($instance): array {
        $file = json_decode(goAccessConfigFile($changes), true);
        $file['environments']['production']['import'] = [['uuid' => 'store-service', 'to' => 'new-service']];
        $reply = $instance->api($instance->fixtures->tokens['writer'], 'POST', '/api/v1/environments/store-environment/config/plan', ['file' => json_encode($file)]);
        expect($reply->getStatusCode())->toBe(200, $reply->getBody().$instance->errors());

        expect((string) $reply->getBody())->not->toContain('saved-secret');

        return array_column(json_decode((string) $reply->getBody(), true)['errors'], 'path');
    };

    expect($plan(['env' => ['B' => ['value' => 'prefix {{team.STORE_TEAM}}', 'preview' => ['value' => 'prefix {{team.PREVIEW}}']]]]))->toBe([])
        ->and($plan(['compose' => $compose]))->toBe([])
        ->and($plan(['env' => ['B' => ['value' => 'prefix {{team.STORE_TEAM}} {{team.OTHER}}']]]))->toBe(['resources.new-service.env.B'])
        ->and($plan(['env' => ['B' => ['value' => 'x', 'preview' => ['value' => '{{team.OTHER}}']]]]))->toBe(['resources.new-service.env.B.preview'])
        ->and($plan(['env' => ['C' => ['value' => 'prefix {{team.STORE_TEAM}}']]]))->toBe(['resources.new-service.env.C'])
        // A reference of the preview value only is new for production, and the reverse.
        ->and($plan(['env' => ['B' => ['value' => 'prefix {{team.PREVIEW}}']]]))->toBe(['resources.new-service.env.B'])
        ->and($plan(['env' => ['B' => ['value' => 'x', 'preview' => ['value' => 'prefix {{team.STORE_TEAM}}']]]]))->toBe(['resources.new-service.env.B.preview'])
        ->and($plan(['env' => ['E' => ['value' => 'x', 'preview' => ['value' => '{{team.STORE_TEAM}}']]]]))->toBe([])
        ->and($plan(['env' => ['D' => ['value' => '{{team.SPLIT}}']]]))->toBe(['resources.new-service.env.D'])
        ->and($plan(['compose' => str_replace('STORE_TEAM', 'OTHER', $compose)]))->toBe(['resources.new-service.compose']);
});

it('shows the values of a stored coolify.json only with read:sensitive', function () {
    $instance = goAccessTeams();
    $file = goAccessConfigFile([]);
    $changed = str_replace('new service', 'marker-name', $file);
    foreach (['public', 'snapshot'] as $schema) {
        DB::table("$schema.services")->where('uuid', 'store-service')->update(['config_key' => 'new-service']);
        DB::table("$schema.environment_config_revisions")->where('uuid', 'store-revision')->update(['file_contents' => encrypt($changed, false)]);
    }
    foreach (['change' => false, 'owner' => true] as $actor => $shows) {
        $reply = $instance->api($instance->fixtures->tokens[$actor], 'POST', '/api/v1/config/links/store-config/resume');
        expect($reply->getStatusCode())->toBe(200, (string) $reply->getBody())->and(str_contains((string) $reply->getBody(), 'marker-name'))->toBe($shows, "$actor: ".$reply->getBody());
    }
});

it('uses the address of the client that the proxy names for the allowed IPs of the API', function () {
    $instance = goAccessTeams();
    DB::table('instance_settings')->where('id', 0)->update(['allowed_ips' => '198.51.100.7']);
    Cache::flush();
    foreach (['198.51.100.7' => 200, '203.0.113.9' => 403, '198.51.100.7, 203.0.113.9' => 403] as $chain => $status) {
        expect($instance->api($instance->fixtures->tokens['owner'], 'GET', '/api/v1/teams', headers: ['X-Forwarded-For' => $chain])->getStatusCode())->toBe($status, $chain);
    }
    // Some proxies add a line of their own.
    expect($instance->api($instance->fixtures->tokens['owner'], 'GET', '/api/v1/teams', headers: ['X-Forwarded-For' => ['198.51.100.7', '203.0.113.9']])->getStatusCode())->toBe(403);
    DB::table('instance_settings')->where('id', 0)->update(['allowed_ips' => '127.0.0.1']);
    Cache::flush();
    expect($instance->api($instance->fixtures->tokens['owner'], 'GET', '/api/v1/teams', headers: ['X-Forwarded-For' => '203.0.113.9'])->getStatusCode())->toBe(403);
});

it('logs a wrong two-factor code', function () {
    $instance = goAccessTeams();
    $user = $instance->fixtures->users['stranger'];
    $user->forceFill(['two_factor_secret' => encrypt('JBSWY3DPEHPK3PXP'), 'two_factor_recovery_codes' => encrypt('[]'), 'two_factor_confirmed_at' => now()])->saveQuietly();
    // The session of the guest keeps the login that waits for its code.
    $instance->browse(function (Closure $send): void {
        $send('POST', '/login', ['email' => 'stranger@example.com', 'password' => 'password']);
        $send('POST', '/two-factor-challenge', ['code' => 'no-code']);
    });
    expect(DB::table('audit_events')->where('event', 'auth.user.two_factor_failed')->where('level', 'warning')->count())->toBe(1);
});

it('keeps the newest OAuth sign-in valid when an older tab returns first', function () {
    $instance = goAccessTeams();
    DB::table('oauth_settings')->updateOrInsert(['provider' => 'github'], ['enabled' => true, 'client_id' => 'id', 'client_secret' => encrypt('secret', false), 'created_at' => now(), 'updated_at' => now()]);
    $classes = fn (): array => DB::table('audit_events')->where('event', 'auth.oauth.callback_failed')->orderBy('id')->pluck('metadata')->map(fn (string $data): string => class_basename(json_decode($data, true)['exception_class']))->all();
    $instance->browse(function (Closure $send) use ($classes): void {
        parse_str(parse_url($send('GET', '/auth/github/redirect')->getHeaderLine('Location'), PHP_URL_QUERY), $newest);
        $send('GET', '/auth/github/callback?code=x&state=older');
        Cache::flush();
        // GitHub does not answer in this test, so a valid state fails later.
        $send('GET', '/auth/github/callback?code=x&state='.$newest['state']);
        expect($classes())->toHaveCount(2)->sequence(fn ($class) => $class->toBe('InvalidStateException'), fn ($class) => $class->not->toBe('InvalidStateException'));
        Cache::flush();
        $send('GET', '/auth/github/callback?code=x&state='.$newest['state']);
        expect($classes()[2])->toBe('InvalidStateException');
    });
});

it('refuses a deployment on a build server of the team to a user with access to one project', function (Closure $prepare, bool $needsBuildServer) {
    $instance = goAccessTeams();
    foreach (['public', 'snapshot'] as $schema) {
        $builder = (array) DB::table("$schema.servers")->where('uuid', 'store-server')->first();
        DB::table("$schema.servers")->insert(['id' => 990_000, 'uuid' => 'store-builder', 'name' => 'store builder', 'ip' => '10.9.9.9'] + $builder);
        $settings = (array) DB::table("$schema.server_settings")->where('server_id', $builder['id'])->first();
        DB::table("$schema.server_settings")->insert(['id' => 990_000, 'server_id' => 990_000, 'server_role' => 'build'] + $settings);
        // The user is an owner of the team that the browser has open.
        DB::table("$schema.team_user")->insert(['id' => 990_000, 'team_id' => $instance->fixtures->sides['other']->team->id, 'user_id' => $instance->fixtures->users['granted']->id, 'role' => 'owner']);
        DB::table("$schema.applications")->where('uuid', 'store-application')->update(['build_pack' => 'nixpacks', 'docker_registry_image_name' => 'registry.example.com/shop']);
        DB::table("$schema.application_deployment_queues")->whereIn('status', ['queued', 'in_progress'])->delete();
        $prepare($schema, $builder['id'], DB::table("$schema.applications")->where('uuid', 'store-application')->value('id'));
    }
    $reason = 'You need write access on the whole team to deploy it.';
    $queued = fn (): bool => in_array('INSERT application_deployment_queues', $instance->effects(), true);
    foreach (['granted' => ! $needsBuildServer, 'writer' => true, 'owner' => true] as $actor => $allowed) {
        foreach (['start', 'restart', 'deploy'] as $action) {
            $reply = $action === 'deploy'
                ? $instance->api($instance->fixtures->tokens[$actor], 'POST', '/api/v1/deploy', ['uuid' => 'store-application'])
                : $instance->api($instance->fixtures->tokens[$actor], 'POST', "/api/v1/applications/store-application/$action");
            expect($reply->getStatusCode())->toBe($allowed || $action === 'deploy' ? 200 : 403, "$actor $action: ".$reply->getBody())
                ->and($queued())->toBe($allowed, "$actor $action: ".$reply->getBody())
                ->and(str_contains((string) $reply->getBody(), $reason))->toBe(! $allowed);
            $instance->reset();
        }
        $reply = $instance->api($instance->fixtures->tokens[$actor], 'POST', '/mcp', ['jsonrpc' => '2.0', 'id' => 1, 'method' => 'tools/call', 'params' => ['name' => 'deploy', 'arguments' => ['uuid' => 'store-application']]], ['Accept' => 'application/json, text/event-stream']);
        expect($queued())->toBe($allowed, "$actor MCP: ".$reply->getBody())->and(str_contains((string) $reply->getBody(), $reason))->toBe(! $allowed);
        $instance->reset();
    }
    // The role in the team that the browser has open does not count.
    DB::table('users')->where('name', 'granted')->update(['current_team_id' => $instance->fixtures->sides['other']->team->id]);
    DB::table('snapshot.changes')->delete();
    $instance->browse(function (Closure $send) use ($needsBuildServer, $queued, $reason): void {
        $send('POST', '/login', ['email' => 'granted@example.com', 'password' => 'password']);
        foreach (['deploy', 'restart'] as $action) {
            $reply = $send('POST', "/resources/layout/application/store-application/actions/$action");
            expect($queued())->toBe(! $needsBuildServer, "page $action: {$reply->getStatusCode()} ".$reply->getBody())->and(str_contains((string) $reply->getBody(), $reason))->toBe($needsBuildServer);
            DB::table('application_deployment_queues')->whereIn('status', ['queued', 'in_progress'])->delete();
            DB::table('snapshot.changes')->delete();
        }
    });
})->with([
    'the setting of the application' => [fn (string $schema, int $server, int $application) => DB::table("$schema.application_settings")->where('application_id', $application)->update(['is_build_server_enabled' => true]), true],
    'a server for deployments only' => [fn (string $schema, int $server) => DB::table("$schema.server_settings")->where('server_id', $server)->update(['server_role' => 'deployment']), true],
    'no build server' => [fn () => null, false],
]);

it('needs the deploy ability for a coolify.json link that applies changes automatically', function () {
    $instance = goAccessTeams();
    $link = ['project' => 'store project', 'environment' => 'new', 'mode' => 'api'];
    foreach ([['change', [], 403], ['change', ['auto_apply' => true], 403], ['change', ['auto_apply' => false], 201], ['owner', [], 201]] as [$actor, $body, $status]) {
        $reply = $instance->api($instance->fixtures->tokens[$actor], 'POST', '/api/v1/config/links', $link + $body);
        expect($reply->getStatusCode())->toBe($status, "$actor: ".$reply->getBody())->and($instance->effects() === [])->toBe($status === 403);
        $instance->reset();
    }
    foreach (['public', 'snapshot'] as $schema) {
        DB::table("$schema.environment_config_links")->where('uuid', 'store-config')->update(['auto_apply' => false]);
    }
    foreach ([['change', true, 403], ['change', false, 200], ['owner', true, 200]] as [$actor, $value, $status]) {
        $reply = $instance->api($instance->fixtures->tokens[$actor], 'PATCH', '/api/v1/config/links/store-config', ['auto_apply' => $value]);
        expect($reply->getStatusCode())->toBe($status, "$actor: ".$reply->getBody())
            ->and(DB::table('environment_config_links')->where('uuid', 'store-config')->value('auto_apply'))->toBe($status === 200 && $value);
        $instance->reset();
    }
});

it('sends the verification email after a sign-up through a provider on Coolify Cloud', function (string $cloud, bool $joinsRootTeam, bool $sent) {
    $instance = goAccessTeams(['COOLIFY_CLOUD' => $cloud]);
    DB::table('oauth_settings')->updateOrInsert(['provider' => 'github'], ['enabled' => true, 'allow_registration' => true, 'auto_join_root_team' => $joinsRootTeam, 'client_id' => 'id', 'client_secret' => encrypt('secret', false), 'created_at' => now(), 'updated_at' => now()]);
    $instance->browse(function (Closure $send) use ($instance, $sent): void {
        parse_str(parse_url($send('GET', '/auth/github/redirect')->getHeaderLine('Location'), PHP_URL_QUERY), $query);
        $instance->world->rules([], [
            ['match' => 'POST ', 'body' => ['access_token' => 'access', 'token_type' => 'bearer']],
            ['match' => 'GET https://api.github.com/user/emails', 'body' => [['email' => 'new@example.com', 'primary' => true, 'verified' => true]]],
            ['match' => 'GET https://api.github.com/user', 'body' => ['id' => 41, 'node_id' => 'x', 'login' => 'new', 'name' => 'New', 'email' => 'new@example.com', 'avatar_url' => null]],
        ]);
        $reply = $send('GET', '/auth/github/callback?code=x&state='.$query['state']);
        $user = DB::table('users')->where('email', 'new@example.com')->value('id');
        expect($user)->not->toBeNull($reply->getStatusCode().' '.$reply->getHeaderLine('Location').$instance->errors())
            ->and(in_array('job App\Jobs\SendVerificationEmailJob', $instance->effects(), true))->toBe($sent);
    });
})->with(['a new team' => ['true', false, true], 'the root team' => ['true', true, true], 'self-hosted' => ['false', false, false]]);

it('answers with the errors of an invalid stored coolify.json before a link resumes', function () {
    $instance = goAccessTeams();
    DB::table('environment_config_links')->where('uuid', 'store-config')->update(['suspended_at' => now()]);
    $suspended = fn (): bool => DB::table('environment_config_links')->where('uuid', 'store-config')->value('suspended_at') !== null;
    DB::table('environment_config_revisions')->where('uuid', 'store-revision')->update(['file_contents' => encrypt('{', false)]);
    $reply = $instance->api($instance->fixtures->tokens['owner'], 'POST', '/api/v1/config/links/store-config/resume');
    $body = json_decode((string) $reply->getBody(), true);
    expect($reply->getStatusCode())->toBe(422, (string) $reply->getBody())->and($body['message'])->toBe('The file is not valid.')->and($body['errors'])->toHaveCount(1)
        ->and($suspended())->toBeTrue();
    $reply = $instance->api($instance->fixtures->tokens['owner'], 'POST', '/api/v1/config/links/store-config/resume?confirm=1');
    expect($reply->getStatusCode())->toBe(200, (string) $reply->getBody())->and(json_decode((string) $reply->getBody(), true)['revision']['status'])->toBe('failed')
        ->and($suspended())->toBeFalse();
});

/** A second server of the team "store" for builds, or for deployments only. The project "store" has a database on the second kind. */
function goAccessSecondServer(Instance $instance, string $role): void
{
    $server = $instance->fixtures->sides['store']->of['server']->replicate(['proxy'])->setRelations([])->forceFill(['uuid' => "store-$role", 'name' => "store $role", 'ip' => '10.9.9.9']);
    $server->save();
    $server->settings->forceFill(['is_reachable' => true, 'is_usable' => true, 'server_role' => $role])->saveQuietly();
    if ($role === 'deployment') {
        $server->standaloneDockers()->sole()->forceFill(['uuid' => 'store-deployment-network'])->saveQuietly();
        $database = $instance->fixtures->sides['store']->of['database']->replicate()->forceFill(['uuid' => 'store-deployment-database', 'destination_id' => $server->standaloneDockers()->sole()->id]);
        $database->saveQuietly();
    }
}

/** Keeps the rows that the test changed for reset(). */
function goAccessKeep(Instance $instance): void
{
    foreach (['servers', 'server_settings', 'standalone_dockers', 'standalone_postgresqls', 'applications', 'application_settings', 'additional_destinations', 'local_persistent_volumes', 'team_user', 'environment_variables', 'shared_environment_variables', 'application_deployment_queues'] as $table) {
        DB::unprepared("TRUNCATE snapshot.\"$table\"; INSERT INTO snapshot.\"$table\" SELECT * FROM public.\"$table\"");
    }
    $instance->reset();
}

/** ApplicationConfigurationSnapshot::previewBuildHash() of PHP. Both runtimes read the hash from the same column. */
function goAccessPreviewHash(Application $application): string
{
    $hash = fn (mixed $value): string => hash_hmac('sha256', json_encode($value, JSON_THROW_ON_ERROR), (string) config('app.key'));

    return $hash($application->environment_variables_preview()->get()->filter(fn (EnvironmentVariable $variable): bool => $variable->is_buildtime || str_starts_with($variable->key, 'NIXPACKS'))->sortBy('key', SORT_STRING)
        ->map(fn (EnvironmentVariable $variable): array => [$variable->key, $hash(['is_buildtime' => $variable->is_buildtime, 'is_literal' => $variable->is_literal, 'is_multiline' => $variable->is_multiline,
            'is_runtime' => $variable->is_runtime, 'value_hash' => $hash($variable->value)]), $variable->getResolvedValueWithServer()])->values()->all());
}

it('stores the settings that a user deploys on a build server when a member can change only the application', function (bool $limited) {
    $instance = goAccessTeams();
    goAccessSecondServer($instance, 'build');
    $application = $instance->fixtures->sides['store']->of['application']->refresh();
    $application->forceFill(['git_repository' => 'https://github.com/store/shop', 'git_branch' => 'main', 'docker_registry_image_name' => 'registry.example.com/shop'])->save();
    $application->settings->forceFill(['is_build_server_enabled' => true])->save();
    foreach (['SHARED' => '{{project.STORE_PROJECT}}', 'A_QUOTE' => "it's \"é/\" \\", 'EMPTY' => null, 'b' => 'x', 'NIXPACKS_OTHER' => '22'] as $key => $value) {
        $application->environment_variables()->create(['key' => $key, 'is_preview' => true, 'value' => $value, 'is_buildtime' => $key !== 'NIXPACKS_OTHER', 'is_literal' => $key === 'b']);
    }
    DB::table('application_deployment_queues')->where('application_id', $application->id)->delete();
    $limited || DB::table('team_user')->where('user_id', $instance->fixtures->users['granted']->id)->update(['access' => null]);
    goAccessKeep($instance);
    $reply = $instance->api($instance->fixtures->tokens['writer'], 'POST', '/api/v1/applications/store-application/start');
    expect($reply->getStatusCode())->toBe(200, $reply->getBody().$instance->errors());
    $snapshot = ApplicationDeploymentQueue::where('application_id', $application->id)->sole()->configuration_snapshot;
    expect($snapshot['preview_build_hash'] ?? null)->toBe($limited ? goAccessPreviewHash($application->fresh()) : null)
        ->and($snapshot['sections']['build'] ?? null)->toEqual($limited ? $application->fresh()->deploymentConfigurationSnapshot()['sections']['build'] : null);
})->with(['a member with access to one project' => [true], 'no such member' => [false]]);

it('reports the applications that a redeploy of a tag refuses', function (array $levels, bool $tagged, ?string $type) {
    $instance = goAccessTeams();
    goAccessSecondServer($instance, 'build');
    $store = $instance->fixtures->sides['store'];
    $application = $store->of['application']->refresh();
    $application->forceFill(['docker_registry_image_name' => 'registry.example.com/shop', 'name' => 'shop & co'])->saveQuietly();
    $application->settings->forceFill(['is_build_server_enabled' => true])->saveQuietly();
    DB::table('application_deployment_queues')->where('application_id', $application->id)->delete();
    DB::table('team_user')->where('user_id', $instance->fixtures->users['writer']->id)->update(['access' => json_encode([['scope' => 'team', 'levels' => $levels]])]);
    DB::table('taggables')->delete();
    $tagged && $application->tags()->attach($store->of['tag']->id);
    DB::table('snapshot.changes')->delete();
    $reply = $instance->web('writer', 'POST', '/tags/'.$store->of['tag']->name.'/redeploy', [], ['Accept' => 'application/json']);
    $toast = json_decode((string) $reply->getBody(), true)['toast'] ?? null;
    expect($toast['type'] ?? null)->toBe($type, $reply->getStatusCode().' '.$reply->getBody().$instance->errors())
        ->and($toast['description'] ?? '')->toBe($type === 'error' ? 'shop &amp; co: This application builds on a build server of the team. You need write access on the whole team to deploy it.' : '')
        ->and(in_array('INSERT application_deployment_queues', $instance->effects(), true))->toBe($type === 'success');
})->with(['a refused application' => [['read', 'deploy'], true, 'error'], 'a permitted application' => [['read', 'write', 'deploy'], true, 'success'], 'no resource' => [['read', 'write', 'deploy'], false, null]]);

it('deploys a webhook on a build server only with settings that were built there', function (?Closure $change, bool $deploys, string $event = 'push') {
    $instance = goAccessTeams();
    goAccessSecondServer($instance, 'build');
    $application = $instance->fixtures->sides['store']->of['application']->refresh();
    $application->forceFill(['git_repository' => 'https://github.com/store/shop', 'git_branch' => 'main', 'docker_registry_image_name' => 'registry.example.com/shop', 'manual_webhook_secret_gitea' => 'hush-store-manual'])->save();
    $application->settings->forceFill(['is_build_server_enabled' => true, 'is_auto_deploy_enabled' => true, 'is_preview_deployments_enabled' => true])->save();
    DB::table('application_deployment_queues')->where('application_id', $application->id)->delete();
    DB::table('environment_variables')->update(['updated_at' => now()->subDay()]);
    DB::table('shared_environment_variables')->update(['updated_at' => now()->subDay()]);
    $variable = $application->environment_variables()->create(['key' => 'SHARED', 'value' => '{{project.STORE_PROJECT}}', 'is_preview' => true, 'is_buildtime' => true]);
    $variable->forceFill(['updated_at' => now()->subDay()])->saveQuietly();
    $deployed = function (array $values = []) use ($application): void {
        $deployment = ApplicationDeploymentQueue::forceCreate($values + ['application_id' => (string) $application->id, 'deployment_uuid' => 'built-'.ApplicationDeploymentQueue::count(), 'status' => 'finished', 'commit' => 'HEAD', 'pull_request_id' => 0,
            'server_id' => $application->destination->server_id, 'destination_id' => (string) $application->destination_id, 'build_server_id' => Server::where('uuid', 'store-build')->value('id'), 'created_at' => now()->subHour()->addMinutes(ApplicationDeploymentQueue::count())]);
        $application->refresh()->markDeploymentConfigurationApplied($deployment);
        // An intended difference: Go also stores the preview variables that reach the build.
        $deployment->update(['configuration_snapshot' => ['preview_build_hash' => goAccessPreviewHash($application)] + $deployment->configuration_snapshot]);
    };
    $deployed();
    $change && $change($application, $deployed);
    goAccessKeep($instance);

    $commit = str_repeat('c', 40);
    [$provider, $payload] = $event === 'push' ? ['github', ['ref' => 'refs/heads/main', 'after' => $commit, 'repository' => ['full_name' => 'store/shop'], 'commits' => [['id' => $commit, 'message' => 'Change']]]]
        : ['gitea', ['action' => 'opened', 'number' => 7, 'repository' => ['id' => 5, 'full_name' => 'store/shop'], 'pull_request' => ['html_url' => 'https://github.com/store/shop/pulls/7', 'title' => 'Change', 'author_association' => 'OWNER',
            'head' => ['ref' => 'change', 'sha' => $commit, 'repo' => ['id' => 5, 'full_name' => 'store/shop']], 'base' => ['ref' => 'main', 'repo' => ['id' => 5, 'full_name' => 'store/shop']]]]];
    $signature = hash_hmac('sha256', json_encode($payload), 'hush-store-manual');
    $reply = $instance->api(null, 'POST', "/webhooks/source/$provider/events/manual", $payload, ['X-GitHub-Event' => $event, 'X-Gitea-Event' => $event, 'X-Hub-Signature-256' => "sha256=$signature", 'X-Gitea-Signature' => $signature]);
    $row = DB::table('application_deployment_queues')->where('commit', $commit)->first();
    $reason = 'A user with write access on the whole team must deploy it once.';
    expect($row)->not->toBeNull($reply->getBody().$instance->errors())
        ->and($row->status)->toBe($deploys ? 'in_progress' : 'failed')
        ->and(str_contains((string) $row->logs, $reason))->toBe(! $deploys)
        ->and(str_contains((string) $reply->getBody(), $reason))->toBe(! $deploys)
        ->and(in_array('job App\Notifications\Application\DeploymentFailed', $instance->effects(), true))->toBe(! $deploys);
})->with([
    'no change' => [null, true],
    'another start of the container' => [fn (Application $application) => $application->update(['health_check_path' => '/up']), true],
    'another install command' => [fn (Application $application) => $application->update(['install_command' => 'npm ci']), false],
    'another registry image name' => [fn (Application $application) => $application->update(['docker_registry_image_name' => 'registry.example.com/other']), false],
    'another registry image tag' => [fn (Application $application) => $application->update(['docker_registry_image_tag' => 'stable']), false],
    'a build-time variable that is now for the runtime only' => [function (Application $application, Closure $deployed) {
        $variable = $application->environment_variables()->create(['key' => 'FLAGS', 'value' => 'x', 'is_buildtime' => true, 'is_preview' => false]);
        $application->environment_variables_preview()->where('key', 'FLAGS')->delete();
        $deployed();
        $variable->update(['is_buildtime' => false]);
    }, false],
    'another value of a variable for the runtime only' => [function (Application $application, Closure $deployed) {
        $variable = $application->environment_variables()->create(['key' => 'FLAGS', 'value' => 'x', 'is_buildtime' => false, 'is_preview' => false]);
        $deployed();
        $variable->update(['value' => 'y']);
    }, true],
    'a removed build-time variable of previews' => [fn (Application $application) => $application->environment_variables_preview()->where('key', 'SHARED')->sole()->delete(), false],
    'a build-time variable of previews that is now for the runtime only' => [fn (Application $application) => $application->environment_variables_preview()->where('key', 'SHARED')->sole()->update(['is_buildtime' => false]), false],
    'a removed shared variable of previews' => [fn () => DB::table('shared_environment_variables')->where('key', 'STORE_PROJECT')->delete(), false],
    'a deployment that did not store the variables of previews' => [function () {
        $deployment = ApplicationDeploymentQueue::where('deployment_uuid', 'like', 'built-%')->sole();
        $deployment->update(['configuration_snapshot' => Arr::except($deployment->configuration_snapshot, 'preview_build_hash')]);
    }, false],
    'another variable of Nixpacks' => [fn (Application $application) => $application->environment_variables()->create(['key' => 'NIXPACKS_INSTALL_CMD', 'value' => 'npm ci', 'is_buildtime' => false, 'is_preview' => false]), false],
    'another build-time variable of previews' => [fn (Application $application) => $application->environment_variables()->create(['key' => 'FLAGS', 'value' => 'x', 'is_buildtime' => true, 'is_preview' => true]), false],
    'another shared variable of previews' => [fn () => DB::table('shared_environment_variables')->where('key', 'STORE_PROJECT')->update(['updated_at' => now()]), false],
    'a deployment with the change on its own server' => [function (Application $application, Closure $deployed) {
        $application->update(['install_command' => 'npm ci']);
        $deployed(['build_server_id' => null]);
    }, false],
    'a rollback after the change' => [function (Application $application, Closure $deployed) {
        $application->update(['install_command' => 'npm ci']);
        $deployed(['rollback' => true]);
    }, false],
    'a deployment with the change on the build server' => [function (Application $application, Closure $deployed) {
        $application->update(['install_command' => 'npm ci']);
        $deployed();
    }, true],
    'no deployment on a build server' => [fn () => DB::table('application_deployment_queues')->update(['build_server_id' => null]), false],
    'a change in a team where members have no limited access' => [function (Application $application) {
        $application->update(['install_command' => 'npm ci']);
        DB::table('team_user')->where('user_id', DB::table('users')->where('name', 'granted')->value('id'))->update(['access' => null]);
    }, true],
    'a change of an application that builds on its own server' => [function (Application $application) {
        $application->update(['install_command' => 'npm ci']);
        $application->settings->update(['is_build_server_enabled' => false]);
    }, true],
    'a pull request without a change' => [null, true, 'pull_request'],
    'a pull request after a change' => [fn (Application $application) => $application->update(['build_command' => 'npm run build']), false, 'pull_request'],
]);

it('lets only a user with access to the whole team make an application use a build server', function (array $application, Closure $send, bool $allowed = false) {
    $instance = goAccessTeams();
    goAccessSecondServer($instance, 'build');
    goAccessSecondServer($instance, 'deployment');
    $record = $instance->fixtures->sides['store']->of['application']->refresh();
    $record->persistentStorages()->delete();
    $record->settings->forceFill($application['settings'] ?? [])->saveQuietly();
    $record->forceFill(Arr::except($application, ['settings', 'servers']))->saveQuietly();
    foreach ($application['servers'] ?? [] as $server) {
        $record->additional_networks()->attach(Server::where('uuid', $server)->sole()->standaloneDockers()->sole()->id, ['server_id' => Server::where('uuid', $server)->value('id')]);
    }
    goAccessKeep($instance);
    $reason = 'You need write access on the whole team to build on the build servers of the team.';
    $tables = ['applications', 'application_settings', 'additional_destinations'];
    $rows = fn (string $schema): array => array_map(fn (string $table): array => DB::table("$schema.$table")->orderBy('id')->get()->map(fn (object $row): array => Arr::except((array) $row, ['updated_at', 'custom_labels']))->all(), $tables); // Coolify writes the labels when a page opens.
    foreach (['granted' => $allowed, 'writer' => true] as $user => $works) {
        $reply = $send($instance, $user);
        $body = $reply->getStatusCode().' '.$reply->getBody().$instance->errors();
        expect(str_contains((string) $reply->getBody(), $reason))->toBe(! $works, "$user: $body")
            ->and($rows('public') === $rows('snapshot'))->toBe(! $works, "$user: $body");
        $instance->reset();
    }
})->with(function () {
    $page = '/project/store-project/environment/store-environment/application/store-application';
    $api = fn (string $method, string $path, array $body): Closure => fn (Instance $instance, string $user) => $instance->api($instance->fixtures->tokens[$user], $method, "/api/v1$path", $body);
    $form = fn (string $action, array $change): Closure => function (Instance $instance, string $user) use ($page, $action, $change) {
        preg_match('~<script data-page="app" type="application/json">(.*?)</script>~s', (string) $instance->web($user, 'GET', "$page?ui=svelte")->getBody(), $props);
        $form = null;
        $find = function (array $values) use (&$find, &$form): void {
            foreach ($values as $key => $value) {
                $key === 'form' && isset($value['buildPack']) ? $form = $value : (is_array($value) && $find($value));
            }
        };
        $find(json_decode($props[1], true));

        return $instance->web($user, 'POST', "$page/general$action", ['form' => $change + $form], ['Accept' => 'application/json']);
    };
    $on = fn (string $server): array => ['networkId' => Server::where('uuid', $server)->sole()->standaloneDockers()->sole()->id, 'serverId' => Server::where('uuid', $server)->value('id')];
    $scale = fn (string $action): Closure => fn (Instance $instance, string $user) => $instance->web($user, 'POST', "$page/scaling/$action", $on('store-deployment'), ['Accept' => 'application/json']);
    $image = ['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'registry.example.com/shop', 'docker_registry_image_tag' => 'alpine', 'settings' => ['is_build_server_enabled' => true]];
    $built = ['build_pack' => 'nixpacks', 'docker_registry_image_name' => 'registry.example.com/shop'];
    $new = ['project_uuid' => 'store-project', 'environment_name' => 'production', 'server_uuid' => 'store-deployment', 'git_repository' => 'https://github.com/store/shop', 'git_branch' => 'main', 'ports_exposes' => '3000', 'build_pack' => 'nixpacks'];

    return [
        'the build pack through the API' => [$image, $api('PATCH', '/applications/store-application', ['build_pack' => 'nixpacks'])],
        'the build pack of an application that builds there already' => [['settings' => ['is_build_server_enabled' => true]] + $built, $api('PATCH', '/applications/store-application', ['build_pack' => 'railpack']), true],
        'the build pack without the setting' => [['settings' => []] + $image, $api('PATCH', '/applications/store-application', ['build_pack' => 'nixpacks']), true],
        'the build pack on the page' => [$image, $form('/build-pack', ['buildPack' => 'nixpacks'])],
        'the image of an application with a second server' => [$built + ['servers' => ['store-deployment']], $form('', ['dockerRegistryImageName' => ''])],
        'a second server through the API' => [['docker_registry_image_name' => null] + $built, $api('POST', '/applications/store-application/destinations', ['destination_uuid' => 'store-deployment-network'])],
        'a second server that pulls the image' => [$built, $api('POST', '/applications/store-application/destinations', ['destination_uuid' => 'store-deployment-network']), true],
        'a second server on the page' => [['docker_registry_image_name' => null] + $built, $scale('add')],
        'another main server' => [$built + ['servers' => ['store-deployment']], $scale('promote')],
        'a new application' => [$built, $api('POST', '/applications/public', $new)],
        'a copy' => [$built, $api('POST', '/applications/store-application/clone', ['destination_uuid' => 'store-deployment-network'])],
        'a copy on the page' => [$built, fn (Instance $instance, string $user) => $instance->web($user, 'POST', "$page/resource-operations/clone", ['destinationUuid' => 'store-deployment-network'], ['Accept' => 'application/json'])],
    ];
});

it('opens the scan settings of a team and a server only with access to the whole team', function (string $scope) {
    $instance = goAccessTeams();
    $id = ['team' => $instance->fixtures->sides['store']->team->id, 'server' => 'store-server'][$scope];
    foreach (['owner' => 200, 'member' => 200, 'writer' => 200, 'granted' => 404] as $user => $status) {
        $reply = $instance->web($user, 'GET', "/image-scan/settings/$scope?scope_uuid=$id", headers: ['Accept' => 'application/json']);
        expect($reply->getStatusCode())->toBe($status, "$user: ".$reply->getBody());
    }
    $reply = $instance->web('granted', 'GET', '/image-scan/settings/application?scope_uuid=store-application', headers: ['Accept' => 'application/json']);
    expect($reply->getStatusCode())->toBe(200, (string) $reply->getBody());
})->with(['team', 'server']);

it('lists the S3 storages for a database import only to a user of the team credentials', function () {
    $instance = goAccessTeams();
    DB::table('standalone_postgresqls')->where('uuid', 'store-database')->update(['status' => 'running:healthy']);
    foreach (['owner' => true, 'writer' => true, 'granted' => false, 'member' => false] as $user => $listed) {
        $reply = $instance->web($user, 'GET', '/resources/database-import/database/store-database', headers: ['Accept' => 'application/json']);
        $form = json_decode((string) $reply->getBody(), true)['form'] ?? null;
        expect($form)->toBeArray("$user: ".$reply->getBody())->and(array_column($form['storages'], 'name'))->toBe($listed ? ['sibling s3', 'store s3'] : [], $user);
    }
});

it('shows a user with access to one project only the tags of its resources', function () {
    $instance = goAccessTeams();
    [$store, $sibling] = [$instance->fixtures->sides['store'], $instance->fixtures->sides['sibling']];
    foreach (['public', 'snapshot'] as $schema) {
        DB::table("$schema.tags")->insert(['id' => 1, 'uuid' => 'unused-tag', 'name' => 'unused-tag', 'team_id' => $store->team->id]);
        DB::table("$schema.taggables")->where('taggable_type', $store->of['service']->getMorphClass())->where('taggable_id', $store->of['service']->id)->delete();
    }
    $page = '/project/store-project/environment/store-environment/service/store-service/tags';
    foreach (['owner' => ['sibling-tag', 'store-tag', 'unused-tag'], 'writer' => ['sibling-tag', 'store-tag', 'unused-tag'], 'granted' => ['store-tag']] as $user => $names) {
        $reply = $instance->web($user, 'GET', "$page?ui=svelte");
        $section = html_entity_decode((string) $reply->getBody());
        expect(array_values(array_filter(['sibling-tag', 'store-tag', 'unused-tag'], fn (string $name): bool => str_contains($section, "\"name\":\"$name\""))))->toBe($names, "$user: {$reply->getStatusCode()} ".$reply->getBody());
    }
    $attach = fn (int $id): int => $instance->web('granted', 'POST', "$page/attach", ['id' => $id])->getStatusCode();
    $names = fn (): array => DB::table('taggables')->join('tags', 'tags.id', 'taggables.tag_id')->where('taggable_type', $store->of['service']->getMorphClass())->where('taggable_id', $store->of['service']->id)->pluck('name')->all();
    expect([$attach($sibling->of['tag']->id), $attach(1), $names()])->toBe([404, 404, []]);
    $attach($store->of['tag']->id);
    expect($names())->toBe(['store-tag']);
});

it('removes cloudflared when a tunnel that was set up by hand is disabled', function () {
    $instance = goAccessTeams();
    DB::table('server_settings')->where('server_id', $instance->fixtures->sides['store']->of['server']->id)->update(['is_cloudflare_tunnel' => true]);
    $reply = $instance->web('owner', 'POST', '/server/store-server/cloudflare-tunnel/disable', [], ['Accept' => 'application/json']);
    expect($reply->getStatusCode())->toBeLessThan(400, $reply->getBody().$instance->errors())
        ->and(json_encode($instance->world->transcript()['ssh']))->toContain('docker rm -f coolify-cloudflared')
        ->and(DB::table('server_settings')->where('server_id', $instance->fixtures->sides['store']->of['server']->id)->value('is_cloudflare_tunnel'))->toBeFalse();
});

it('follows the choice for the Docker cleanup when a database stops', function (array $form, bool $cleanup) {
    $instance = goAccessTeams();
    $reply = $instance->web('owner', 'POST', '/resources/layout/database/store-database/actions/stop', $form, ['Accept' => 'application/json']);
    expect($reply->getStatusCode())->toBe(200, $reply->getBody().$instance->errors())
        ->and(json_decode($instance->written()['jobs'], true))->toHaveCount(1);
    $job = json_decode(json_decode($instance->written()['jobs'], true)[0], true);
    expect($job['class'])->toBe('App\Actions\Database\StopDatabase')
        ->and(json_decode(Crypt::decryptString($job['args']), true))->toMatchArray(['dockerCleanup' => $cleanup])->not->toHaveKey('resetRestartCount');
})->with(['chosen' => [['docker_cleanup' => true], true], 'not chosen' => [['docker_cleanup' => false], false]]);

it('refuses pull request 0, which stands for production, for a preview', function (string $action, array $form, string $pack = 'nixpacks') {
    $instance = goAccessTeams();
    DB::table('applications')->where('uuid', 'store-application')->update(['build_pack' => $pack]);
    $instance->world->rules([['match' => 'docker ps', 'optional' => true, 'stdout' => json_encode(['ID' => 'production', 'Names' => 'production', 'State' => 'running', 'Labels' => 'coolify.pullRequestId=0'])]], []);
    $queued = DB::table('application_deployment_queues')->count();
    $reply = $instance->web('owner', 'POST', "/project/store-project/environment/store-environment/application/store-application/preview-deployments/$action", $form, ['Accept' => 'application/json']);
    expect((string) $reply->getBody())->toContain('The pull request number must be at least 1.')
        ->and(json_encode($instance->world->transcript()['ssh']))->not->toContain('docker stop', 'docker rm')
        ->and(DB::table('application_previews')->where('pull_request_id', '<', 1)->count())->toBe(0)
        ->and(DB::table('application_deployment_queues')->count())->toBe($queued);
})->with([
    'stop' => ['stop', ['pullRequestId' => 0]], 'deploy' => ['deploy', ['pullRequestId' => 0]], 'a negative number' => ['deploy', ['pullRequestId' => -1]],
    'add' => ['add', ['pullRequestId' => 0, 'htmlUrl' => 'https://github.com/shop/app/pull/7']],
    'add an image and deploy' => ['add', ['pullRequestId' => 0, 'dockerTag' => 'v2', 'deploy' => true], 'dockerimage'],
]);

it('changes an archive site, but not the fields that it does not use', function () {
    $instance = goAccessTeams();
    DB::table('applications')->where('uuid', 'store-application')->update(['is_archive_source' => true, 'build_pack' => 'static']);
    $patch = fn (array $body) => $instance->api($instance->fixtures->tokens['owner'], 'PATCH', '/api/v1/applications/store-application', $body);
    $reply = $patch(['name' => 'renamed site', 'is_spa' => true]);
    expect($reply->getStatusCode())->toBe(200, $reply->getBody().$instance->errors())->and(DB::table('applications')->where('uuid', 'store-application')->value('name'))->toBe('renamed site');
    $reply = $patch(['name' => 'other', 'git_branch' => 'x', 'dockerfile_location' => '/Dockerfile', 'build_command' => 'make']);
    expect($reply->getStatusCode())->toBe(422)->and(json_decode((string) $reply->getBody(), true))->toBe(['message' => 'Validation failed.', 'errors' => [
        'git_branch' => ['Archive sites do not use this field.'], 'dockerfile_location' => ['Archive sites do not use this field.'], 'build_command' => ['Archive sites do not use this field.'],
    ]])->and(DB::table('applications')->where('uuid', 'store-application')->value('name'))->toBe('renamed site');
});

it('clones a database that coolify.json manages', function () {
    $instance = goAccessTeams();
    DB::table('standalone_postgresqls')->where('uuid', 'store-database')->update(['config_key' => 'db']);
    DB::table('environment_config_links')->where('uuid', 'store-config')->update(['suspended_at' => now()]);
    $reply = $instance->api($instance->fixtures->tokens['owner'], 'POST', '/api/v1/databases/store-database/clone', ['destination_uuid' => 'store-destination']);
    expect($reply->getStatusCode())->toBe(201, $reply->getBody().$instance->errors())
        ->and(DB::table('standalone_postgresqls')->where('uuid', json_decode((string) $reply->getBody(), true)['uuid'])->value('config_key'))->toBeNull();
});

it('clones an application in its environment for a user who cannot read its shared variables', function (bool $preview) {
    $instance = goAccessTeams();
    $application = $instance->fixtures->sides['store']->of['application'];
    DB::table('environment_variables')->insert(['uuid' => 'shared-reference', 'key' => 'SHARED', 'value' => encrypt('x {{team.STORE_TEAM}}'), 'is_preview' => $preview, 'resourceable_type' => $application->getMorphClass(), 'resourceable_id' => $application->id]);
    $clone = fn (string $user) => $instance->api($instance->fixtures->tokens[$user], 'POST', '/api/v1/applications/store-application/clone', ['destination_uuid' => 'store-destination']);
    foreach (['writer', 'owner'] as $i => $user) {
        $reply = $clone($user);
        expect($reply->getStatusCode())->toBe(201, $reply->getBody().$instance->errors())
            ->and(DB::table('environment_variables')->where('key', 'SHARED')->where('is_preview', $preview)->count())->toBe($i + 2);
    }
})->with(['production' => [false], 'previews' => [true]]);

it('starts a service only once when two requests come at the same time', function (string $action) {
    $instance = goAccessTeams();
    foreach (['service_applications', 'service_databases'] as $table) {
        DB::table($table)->update(['status' => 'exited']);
    }
    $key = DatabaseOperationReservation::key('store-service');
    $send = fn () => $instance->api($instance->fixtures->tokens['owner'], 'POST', "/api/v1/services/store-service/$action");

    Cache::put($key, 'the other request', 600);
    $reply = $send();
    expect($reply->getStatusCode())->toBe(400)->and((string) $reply->getBody())->toContain('There is a deployment in progress.')
        ->and(Cache::get($key))->toBe('the other request');

    Cache::forget($key);
    expect((string) $send()->getBody())->not->toContain('There is a deployment in progress.')
        ->and(Cache::get($key))->toBeNull();
})->with(['start', 'restart']);
