<?php

use GuzzleHttp\Client;
use GuzzleHttp\Exception\ConnectException;
use GuzzleHttp\Handler\CurlMultiHandler;
use GuzzleHttp\HandlerStack;
use GuzzleHttp\Promise\PromiseInterface;
use GuzzleHttp\Promise\Utils;
use Illuminate\Support\Facades\DB;

/** Go refuses more than PHP on purpose: the status in PHP, then in Go, and the tables that PHP changes. Go changes no row. */
const SECURITY_STRICTER_IN_GO = [
    // Go does not tell whether a backup exists that the user cannot download.
    'GET /download/backup/1' => [403, 404], 'GET /download/volume-backup/1' => [403, 404],
    // The template shows the Compose file and needs the access to change it.
    'POST /project/project-shop/environment/env-production/service/service-shop/template/seed' => [200, 403],
    // Go does not attach a tag that only resources without access have.
    'POST /project/project-shop/environment/env-staging/database/postgres-shop/tags/attach' => [200, 404, ['taggables']],
];

/**
 * Every address that Go serves, for users who must not reach the records in it. Both runtimes have to give the same status and to
 * change the same tables. A new route is part of this without a change here.
 */
const SECURITY_LEFT_OUT = [
    // They end or change the session of the test.
    'logout', 'login', 'register', 'forgot-password', 'reset-password', 'user/', 'two-factor', 'passkeys', 'profile', 'force-password-reset', 'auth/', 'verify', 'email/', 'select-team', 'shell/team',
    // They wait for a server, a provider or the network.
    'shell/upgrade', 'shell/whats-new', 'shell/feedback', 'horizon', 'settings/updates/check', 'settings/detect-public-ips', 'webhooks/', 'livewire/', 'broadcasting/',
];

/** One record of each kind in the Bakery, with an address that no other team can know. */
function securityRecords(LaravelGoWebLab $lab): array
{
    richWebServer();
    dataSchedules();
    dataVolumeBackup();
    shareVariables();
    deploymentRow('app-shop');
    linkEnvironment('env-production', 'waiting_approval');
    sourceApp($lab, 'github', sourceRegistered($lab));
    sourceApp($lab, 'gitlab', sourceConnected('gitlab'));
    sourceApp($lab, 'gitea', sourceConnected('gitea'));
    $bakery = ['team_id' => $lab->ids['teams']['bakery'], 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01'];
    $secret = encrypt('secret', false);
    DB::table('cloud_provider_tokens')->insert(['uuid' => 'cloud-one', 'name' => 'Cloud', 'provider' => 'hetzner', 'token' => $secret, ...$bakery]);
    DB::table('integration_tokens')->insert(['uuid' => 'integration-one', 'name' => 'DNS', 'provider' => 'cloudflare', 'token' => $secret, 'capabilities' => json_encode(['dns']), ...$bakery]);
    $script = DB::table('cloud_init_scripts')->insertGetId(['uuid' => 'script-one', 'name' => 'Script', 'script' => encrypt("#cloud-config\n", false), ...$bakery]);
    DB::table('tags')->insert(['uuid' => 'tag-one', 'name' => 'bakery-only', ...$bakery]);
    foreach (['application', 'service'] as $type) {
        DB::table('scheduled_tasks')->insert(['uuid' => "task-$type", 'name' => 'Task', 'command' => 'ls', 'frequency' => 'daily', 'container' => 'web', "{$type}_id" => dataId($type), ...$bakery]);
    }
    DB::table('service_databases')->insert(['uuid' => 'part-data', 'name' => 'data', 'service_id' => dataId('service'), 'image' => 'mysql:8', 'status' => 'running:healthy', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    teamInvitation($lab);

    return [
        'server_uuid' => webServerUuid('Node 10'), 'destination_uuid' => DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'Node 10')->value('id'))->value('uuid'),
        'script' => $script, 'variable' => DB::table('environment_variables')->where('resourceable_type', 'App\Models\Application')->value('uuid'), 'shared' => sharedVariableId('project', 'ZED'),
        'execution' => DB::table('scheduled_database_backup_executions')->value('id'), 'volume_execution' => DB::table('scheduled_volume_backup_executions')->value('id'),
        'team' => $lab->ids['teams']['bakery'], 'user' => $lab->ids['users']['sso'],
    ];
}

/** The addresses of a route: one for each kind of record that it takes. */
function securityPaths(array $route, array $ids): array
{
    $uri = $route['uri'];
    $types = match (true) {
        str_contains($uri, '{resource_type}'), str_contains($uri, '{scope_type}'), str_contains($uri, 'resources/') && str_contains($uri, '{type}'), str_starts_with($uri, 'terminal/{type}') => ['application', 'database', 'service'],
        str_contains($uri, 'canvas/api/shared-variables/{scope}') => ['project', 'environment', 'server'],
        default => [null],
    };
    $paths = [];
    foreach ($types as $type) {
        $record = ['application' => 'app-shop', 'database' => 'postgres-shop', 'service' => 'service-shop', 'project' => 'project-shop', 'environment' => 'env-staging', 'server' => $ids['server_uuid']][$type] ?? match (true) {
            str_contains($uri, 'projects/{uuid}') => 'project-shop',
            str_contains($uri, 'server') || str_contains($uri, 'proxy') => $ids['server_uuid'],
            str_contains($uri, 'services/{uuid}') => 'service-shop',
            str_contains($uri, 'database') => 'postgres-shop',
            str_contains($uri, 'canvas/api/deployments/') => DB::table('application_deployment_queues')->value('deployment_uuid'),
            str_contains($uri, 'invitations/') => DB::table('team_invitations')->value('uuid'),
            default => 'app-shop',
        };
        $values = [
            'project_uuid' => 'project-shop', 'environment_uuid' => str_contains($uri, '{database_uuid}') || ! str_contains($uri, '{application_uuid}') && ! str_contains($uri, '{service_uuid}') ? 'env-staging' : 'env-production',
            'environment_name_or_uuid' => 'env-staging', 'application_uuid' => 'app-shop', 'service_uuid' => 'service-shop', 'database_uuid' => 'postgres-shop', 'databaseUuid' => 'postgres-shop', 'resource_uuid' => $record,
            'uuid' => $record, 'server_uuid' => $ids['server_uuid'], 'backup_uuid' => str_contains($uri, 'volume') || ! str_contains($uri, 'database') ? 'volume-nightly' : 'schedule-nightly',
            'type' => $type ?? (str_contains($uri, 'servers/new') ? 'hetzner' : (str_contains($uri, 'create-form') ? 'storage' : 'application')), 'resource_type' => $type, 'scope_type' => $type, 'scope' => $type,
            'kind' => 'database', 'environment_variable' => $ids['variable'], 'stack_service_uuid' => 'part-data', 'task_uuid' => str_contains($uri, '{service_uuid}') ? 'task-service' : 'task-application',
            'token_uuid' => str_contains($uri, 'integration') ? 'integration-one' : 'cloud-one', 'cloud_token_uuid' => 'cloud-one', 'github_app_uuid' => 'github-one', 'gitlab_app_uuid' => 'gitlab-one', 'gitea_app_uuid' => 'gitea-one',
            'github_app_id' => DB::table('github_apps')->where('uuid', 'github-one')->value('id'), 'id' => $ids['script'], 'storage_uuid' => 'one', 'deployment_uuid' => DB::table('application_deployment_queues')->value('deployment_uuid'),
            'tagName' => 'bakery-only', 'tagName?' => 'bakery-only', 'variable_id' => $ids['shared'], 'destination_uuid' => $ids['destination_uuid'], 'key_uuid' => 'server-key', 'private_key_uuid' => 'server-key',
            'script_uuid' => 'script-one', 'cloud_init_script_uuid' => 'script-one', 'revision_uuid' => 'revision-env-production', 'team_id' => $ids['team'], 'user_id' => $ids['user'],
            'executionId' => str_contains($uri, 'volume') ? $ids['volume_execution'] : $ids['execution'], 'channel' => 'discord', 'provider' => str_contains($uri, 'oauth') ? 'google' : 'github', 'action' => 'stop', 'format' => 'spdx',
            'page' => 'servers', 'section?' => '', 'owner' => 'acme', 'repo' => 'shop',
        ];
        $paths[] = '/'.preg_replace_callback('/\{(\w+\??)\}/', fn (array $name): string => (string) ($values[$name[1]] ?? 1), $uri);
    }

    return $paths;
}

/** @return array<string, array{int|string, list<string>}> the status and the changed tables of each request */
function securityStatuses(LaravelGoWebLab $lab, string $runtime, string $user, ?array $only = null): array
{
    $prepare = function () use ($lab, $runtime, $user): array {
        $lab->reset();
        $ids = securityRecords($lab);
        if ($user === 'outsider') {
            DB::table('team_user')->where('user_id', $lab->ids['users']['strict'])->update(['team_id' => $lab->ids['teams']['garage']]);
        }
        $browser = new LaravelGoWebBrowser($lab, $runtime);
        accountLogin($browser, $user === 'outsider' ? 'strict' : $user);
        $browser->visit('/projects');

        return [$ids, $browser];
    };
    // Reads the rows without the values that each request changes.
    $rows = function () use ($lab): array {
        $rows = $lab->rows();
        unset($rows['audit_events']);
        $rows['users'] = array_map(fn (array $row): array => array_diff_key($row, ['updated_at' => 1, 'current_team_id' => 1]), $rows['users']);

        return array_map(fn (array $table): string => md5(serialize($table)), $rows);
    };
    [$ids, $browser] = $prepare();
    $before = $rows();
    $form = ['teamId' => $ids['team'], 'id' => 1, 'uuid' => 'app-shop', 'name' => 'changed', 'password' => LARAVEL_GO_WEB_PASSWORD, 'value' => 'x', 'key' => 'KEY', 'enabled' => true, 'frequency' => 'daily', 'server_uuid' => $ids['server_uuid'],
        'project_uuid' => 'project-shop', 'environment_uuid' => 'env-staging', 'description' => 'changed', 'domainKey' => 'x', 'indexing' => 'all', 'redirect' => 'both', 'originalRedirect' => 'both', 'setting' => 'isForceHttpsEnabled', 'hostname' => 'shop.test', 'zoneId' => 1, 'event' => ['id' => 'x'], 'recordIds' => ['x'], 'serviceApplicationId' => 1];
    $seen = [];
    foreach (laravelGoWebManifest()['routes'] as $route) {
        if (($route['php'] ?? false) || array_filter(SECURITY_LEFT_OUT, fn (string $prefix): bool => str_starts_with($route['uri'], $prefix)) !== []) {
            continue;
        }
        $method = strtok($route['methods'], '|');
        foreach (securityPaths($route, $ids) as $path) {
            $name = "$method $path";
            if ($only !== null && ! in_array($name, $only, true) || preg_match('~'.(getenv('LARAVEL_GO_WEB_ONLY') ?: '.').'~', $name) !== 1) {
                continue;
            }
            $headers = ['Accept' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest', 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? ''), 'Content-Type' => $method === 'GET' ? null : 'application/json'];
            try {
                $reply = $method === 'GET' ? $browser->get($path.'?ui=svelte', $headers) : $browser->send($method, $path, str_contains($path, '/service/') ? ['setting' => 'forceHttpsRedirects', ...array_diff_key($form, ['setting' => 1])] : $form, $headers);
                $status = $reply->header('X-Coolify-Runtime') === 'unported' ? 'unported' : $reply->status;
            } catch (ConnectException $e) {
                $status = 'timeout';
            }
            $after = $rows();
            $changed = array_keys(array_diff_assoc($after, $before));
            $seen[$name] = [$status, $changed];
            if ($changed !== [] || $browser->session() === null || ($browser->session()['user_id'] ?? null) === null) {
                [$ids, $browser] = $prepare();
                $before = $rows();
            }
        }
    }

    return $seen;
}

describe('the access to records', function () {
    it('is the same for each address', function (string $user) {
        $lab = LaravelGoWebLab::get();
        $go = securityStatuses($lab, 'go', $user);
        $ported = array_filter($go, fn (array $seen): bool => $seen[0] !== 'unported');
        if (getenv('COOLIFY_GO_ONLY') === 'true') {
            unset($ported['GET /sanctum/csrf-cookie']); // No page asks for it.
        }
        $php = securityStatuses($lab, 'php', $user, array_keys($ported));
        if ($file = getenv('LARAVEL_GO_WEB_ACCESS')) {
            file_put_contents("$file/$user.json", json_encode(['go' => $go, 'php' => $php], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES));
        }
        foreach (SECURITY_STRICTER_IN_GO as $name => $difference) {
            [$inPHP, $inGo, $changed] = $difference + [2 => []];
            if (($php[$name] ?? null) === [$inPHP, $changed] && $ported[$name] === [$inGo, []]) {
                $php[$name] = $ported[$name];
            }
        }
        expect(count($ported))->toBeGreaterThan(getenv('LARAVEL_GO_WEB_ONLY') ? 0 : 900)->and($ported)->toEqual($php);
    })->with(explode(',', getenv('LARAVEL_GO_WEB_USERS') ?: 'outsider,member,granted'));
});

/** Starts requests at the same time. The caller waits for them, or calls tick() of the handler until they are sent. */
function securityRequests(LaravelGoWebBrowser $browser, int $count, string $method, string $path, array $form = [], float $timeout = 15, CurlMultiHandler $handler = new CurlMultiHandler): PromiseInterface
{
    $client = new Client(['handler' => HandlerStack::create($handler)]);
    $options = ['http_errors' => false, 'allow_redirects' => false, 'timeout' => $timeout, 'headers' => [
        'Host' => LaravelGoWebLab::HOST, 'Accept' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest', 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']),
        'Cookie' => implode('; ', array_map(fn (string $name, string $value): string => "$name=$value", array_keys($browser->cookies), $browser->cookies)),
    ]];
    $url = 'http://127.0.0.1:'.$browser->lab->port($browser->runtime).$path;

    return Utils::settle(array_map(fn (): PromiseInterface => $client->requestAsync($method, $url, $options + ($method === 'GET' ? [] : ['json' => $form])), range(1, $count)));
}

/** The number of answers with each status. */
function securityCounts(array $settled): array
{
    return array_count_values(array_map(fn (array $answer): int => $answer['state'] === 'fulfilled' ? $answer['value']->getStatusCode() : 0, $settled));
}

describe('many requests at the same time', function () {
    it('do not wait for each other', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            $answers = securityRequests($browser, 60, 'GET', '/project/project-shop/environment/env-production/application/app-shop/source?ui=svelte')->wait();
            expect(securityCounts($answers))->toBe([200 => 60]);
        });
    });

    it('to a slow server do not stop the other pages', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            dataImports();
            $browser->login();
            $browser->outside(ssh: [['match' => 'ls -l', 'stdout' => '-rw-r--r-- 1 root root 4096 dump.sql', 'delay_ms' => 6000]]);
            $slow = securityRequests($browser, 24, 'POST', DATA_IMPORT.'/database/postgres-shop/check-file', DATA_SERVER_FILE, 60, $handler = new CurlMultiHandler);
            $deadline = microtime(true) + 15;
            while (count($browser->lab->world->transcript()['ssh']) === 0 && microtime(true) < $deadline) {
                $handler->tick();
            }
            $started = microtime(true);
            // This page also opens a transaction.
            expect($browser->get('/project/project-shop/environment/env-production/application/app-shop/source?ui=svelte')->status)->toBe(200)->and(microtime(true) - $started)->toBeLessThan(3);
            expect(securityCounts($slow->wait()))->toBe([200 => 24]);
        });
    });
});

it('deletes the token of a refused transfer after the browser is gone', function () {
    inGo(function (LaravelGoWebBrowser $browser) {
        $uuid = richWebServer(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred', 'export_id' => 'e1']])]);
        $browser->login();
        $browser->outside(http: [['match' => '/migrate', 'status' => 500, 'body' => [], 'delay_ms' => 2500]]);
        $form = ['managerUrl' => 'https://93.184.216.34', 'managerToken' => 'secret', 'thisInstanceUrl' => 'https://coolify.example.com'];
        expect(securityCounts(securityRequests($browser, 1, 'POST', "/server/$uuid/transfer/back", $form, 1.5)->wait()))->toBe([0 => 1]);
        $tokens = fn (): int => DB::table('personal_access_tokens')->where('name', 'like', 'transfer back%')->count();
        expect($tokens())->toBe(1);
        $deadline = microtime(true) + 10;
        while ($tokens() > 0 && microtime(true) < $deadline) {
            usleep(100_000);
        }
        expect($tokens())->toBe(0);
    });
});

describe('an upload', function () {
    it('of a guest is left to PHP before Go reads the file', function () {
        inGo(function (LaravelGoWebBrowser $browser) {
            guestSession($browser);
            $upload = fn (): LaravelGoWebReply => dataUpload($browser, '/upload/backup/postgres-shop', [['name' => 'file', 'contents' => 'SELECT 1;', 'filename' => 'dump.sql']]);
            $reply = $upload();
            getenv('COOLIFY_GO_ONLY') === 'true'
                ? expect($reply->status)->toBe(401)
                : expect($reply->header('X-Coolify-Runtime'))->toBe('unported');
            $browser->login();
            expect($upload()->header('X-Coolify-Runtime'))->toBeNull();
        });
    });
});
