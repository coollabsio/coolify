<?php

use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Service;
use App\Models\SharedEnvironmentVariable;
use App\Models\SslCertificate;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoStubs\Vault;

const ACTIONS_APP = '/project/project-shop/environment/env-production/application/app-shop';
const ACTIONS_SERVICE = '/project/project-shop/environment/env-production/service/service-shop';
const ACTIONS_DATABASE = '/project/project-shop/environment/env-staging/database/postgres-shop';
const ACTIONS_JSON = ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest'];

function actionsPost(LaravelGoWebBrowser $browser, string $path, array $body = []): object
{
    $reply = $browser->send('POST', $path, $body, [...ACTIONS_JSON, 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? '')]);

    return (object) ['status' => $reply->status, 'body' => json_decode($reply->body)];
}

function actionsGet(LaravelGoWebBrowser $browser, string $path, array $query = []): object
{
    $reply = $browser->get($path.($query === [] ? '' : '?'.http_build_query($query)), ACTIONS_JSON);

    return (object) ['status' => $reply->status, 'body' => json_decode($reply->body)];
}

/** Every server answers SSH with a key of the team, as this user. */
function actionsServers(string $user = 'root', array $settings = []): void
{
    static $pair;
    $pair ??= PrivateKey::generateNewKeyPair('ed25519');
    DB::table('private_keys')->insertOrIgnore(['id' => 1, 'uuid' => 'server-key', 'name' => 'Servers', 'private_key' => encrypt($pair['private_key'], false),
        'team_id' => DB::table('projects')->where('uuid', 'project-shop')->value('team_id'), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('servers')->update(['private_key_id' => 1, 'user' => $user]);
    DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, ...$settings]);
}

function actionsState(string $table, string $uuid, array $values): void
{
    if ($values !== []) {
        DB::table($table)->where('uuid', $uuid)->update($values);
    }
}

describe('activity of a resource', function () {
    it('shows the log of a start to a user who can change its resource', function (string $user, int $status, string $type, string $uuid) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $type, $uuid) {
            $log = json_encode([['type' => 'stdout', 'output' => "two\n", 'order' => 2], ['type' => 'stdout', 'output' => "one <b>\n", 'order' => 1]]);
            $row = fn (int $id, array $properties, ?object $subject = null, ?string $description = null): array => ['id' => $id, 'log_name' => 'default', 'description' => $description ?? $log,
                'subject_type' => $subject?->getMorphClass(), 'subject_id' => $subject?->id, 'properties' => json_encode($properties), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01'];
            $bakery = $lab->ids['teams']['bakery'];
            $foreign = DB::table('servers')->where('name', 'Foreign')->value('uuid');
            DB::table('activity_log')->insert([
                $row(71, ['exitCode' => 0], Application::firstWhere('uuid', 'app-shop')), $row(72, ['exitCode' => 1], StandalonePostgresql::firstWhere('uuid', 'postgres-shop')),
                $row(73, ['type_uuid' => 'service-shop', 'team_id' => $bakery]), $row(74, ['type_uuid' => 'service-shop', 'team_id' => 999]),
                $row(75, ['server_uuid' => $foreign, 'team_id' => $lab->ids['teams']['garage']]), $row(76, []), $row(77, [], Application::firstWhere('uuid', 'app-shop'), 'no json'),
                $row(78, ['status' => 'error', 'error' => 'The command on the server timed out after 3900 seconds.'], Application::firstWhere('uuid', 'app-shop')),
                $row(79, ['status' => 'error'], Application::firstWhere('uuid', 'app-shop')), $row(80, ['status' => 'error', 'error' => 'x', 'exitCode' => 1], Application::firstWhere('uuid', 'app-shop')),
            ]);
            $browser->login($user);
            $answers = [];
            foreach ([71, 72, 73, 74, 75, 76, 77, 78, 79, 80, 999] as $id) {
                $answers[$id] = actionsGet($browser, "/resources/layout/$type/$uuid/activity/$id");
            }
            if (array_filter($answers, fn (object $answer): bool => $answer->status === 200) === []) {
                $browser->onlyRefusals();
            }

            return $answers;
        });
        expect($answers[71]->status)->toBe($status);
        if ($status === 200) {
            expect($answers[71]->body)->toEqual((object) ['output' => "one <b>\ntwo\n", 'exitCode' => 0, 'error' => null])->and($answers[72]->body->exitCode)->toBe(1)
                ->and($answers[73]->status)->toBe(200)->and($answers[74]->status)->toBe(404)
                ->and($answers[78]->body->error)->toBe('The command on the server timed out after 3900 seconds.')->and($answers[79]->body->error)->toBe('The task failed.')->and($answers[80]->body->error)->toBeNull();
        }
    })->with(['owner' => ['owner', 200], 'member' => ['member', 404], 'granted' => ['granted', 404], 'guarded' => ['guarded', 200], 'root' => ['root', 404]])
        ->with([['application', 'app-shop'], ['service', 'service-shop'], ['database', 'postgres-shop']]);
});

/** `docker ps` of a Compose application: two services, a preview, a stopped container and one without labels. */
function actionsContainers(): string
{
    $container = fn (string $id, string $name, string $labels, string $state = 'running'): string => json_encode(['ID' => $id, 'Names' => $name, 'State' => $state, 'Labels' => $labels]);

    return implode("\n", [
        $container('c1', 'worker-app-shop', 'coolify.name=worker-app-shop,com.docker.compose.service=worker'), $container('c1', 'worker-app-shop', 'coolify.name=twice'),
        $container('c2', 'api-1', 'coolify.name=api-app-shop,com.docker.compose.service=api'), $container('c3', 'web-pr-3', 'coolify.pullRequestId=3,com.docker.compose.service=web'),
        $container('c4', 'old-app-shop', 'com.docker.compose.service=old', 'exited'), $container('c5', 'zeta-1', 'com.docker.compose.service=zeta'),
        $container('c6', 'zeta-2', 'coolify.pullRequestId=0,com.docker.compose.service=zeta'), $container('c7', 'plain', ''), $container('c8', 'bad name', ''),
    ]);
}

const ACTIONS_CPU = '[{"time":1767225600000,"percent":1.5},{"time":1767225601000,"percent":2}]';
const ACTIONS_MEMORY = '[{"time":1767225600000,"used":104857600},{"time":1767225601000,"used":1}]';

/** The time until the next read depends on the clock. */
function actionsPollClock(LaravelGoWebBrowser $browser): void
{
    foreach ($browser->log as $reply) {
        if (isset($reply['body']->retryAfter)) {
            expect($reply['body']->retryAfter)->toBeBetween(1, 60);
            $reply['body']->retryAfter = 'seconds';
        }
    }
}

describe('metrics of a resource', function () {
    it('reads the charts', function (string $user, string $type, string $uuid, string $sshUser) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $uuid, $sshUser) {
            actionsServers($sshUser, ['is_metrics_enabled' => true, 'sentinel_token' => encrypt('token', false)]);
            $browser->login($user);
            $browser->outside(ssh: $user === 'root' ? [] : [['match' => '/container/', 'stdout' => ACTIONS_CPU."\x1e".ACTIONS_MEMORY]]);
            $answers = [];
            foreach ([['interval' => 5], ['interval' => '720', 'container' => 'other'], ['interval' => 720], ['interval' => 7], ['interval' => 'x'], [], ['interval' => 10, 'container' => ['x']], ['interval' => 10, 'container' => str_repeat('a', 256)]] as $query) {
                $answers[] = actionsGet($browser, "/resources/insights/$type/$uuid/metrics", $query);
            }
            actionsPollClock($browser);
            $browser->onlyRefusals($user === 'root');

            return $answers;
        });
        expect($answers[0]->status)->toBe($user === 'root' ? 404 : 200);
        if ($user !== 'root') {
            expect($answers[0]->body)->toEqual((object) ['cpu' => [[1767225600000, 1.5], [1767225601000, 2]], 'memory' => [[1767225600000, 100], [1767225601000, 0]]])
                ->and($answers[2]->body->throttled)->toBeTrue()->and($answers[3]->status)->toBe(422);
        }
    })->with([['owner'], ['member'], ['granted'], ['root']])->with([['application', 'app-shop'], ['database', 'postgres-shop']])->with([['root'], ['ubuntu']]);

    it('reads a container of a Compose application', function (string $case, array $state, array $settings, array $ssh, ?array $containers, ?string $chosen) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($state, $settings, $ssh, $containers) {
            $browser->onlyRefusals($containers === null);
            actionsServers('ubuntu', ['is_metrics_enabled' => true, 'sentinel_token' => encrypt('token', false), ...$settings]);
            DB::table('additional_destinations')->delete();
            actionsState('applications', 'app-shop', ['build_pack' => 'dockercompose', 'status' => 'running:healthy', ...$state]);
            $browser->login('member');
            $browser->outside(ssh: $ssh);

            return array_map(fn (array $query): object => actionsGet($browser, '/resources/insights/application/app-shop/metrics', $query),
                [['interval' => 5], ['interval' => 10, 'container' => 'zeta-2'], ['interval' => 30, 'container' => 'gone'], ['interval' => 60, 'container' => 'web-pr-3']]);
        });
        if ($containers === null) {
            expect($answers[0]->status)->toBe(422);

            return;
        }
        expect(array_column($answers[0]->body->containers, 'label', 'value'))->toBe($containers)->and($answers[0]->body->container)->toBe($chosen);
        if ($chosen !== null) {
            expect($answers[1]->body->container)->toBe('zeta-2')->and($answers[2]->body->container)->toBe($chosen)->and($answers[3]->body->container)->toBe($chosen);
        }
    })->with([
        'running' => ['running', [], [], [['match' => 'docker ps', 'stdout' => actionsContainers()], ['match' => '/container/', 'stdout' => ACTIONS_CPU."\x1e".ACTIONS_MEMORY]],
            ['api-app-shop' => 'api', 'plain' => 'plain', 'worker-app-shop' => 'worker', 'zeta-1' => 'zeta-1', 'zeta-2' => 'zeta-2'], 'api-app-shop'],
        'no container' => ['none', [], [], [], [], null],
        'stopped' => ['stopped', ['status' => 'exited:unhealthy'], [], [], [], null],
        'unreachable' => ['unreachable', [], ['is_reachable' => false], [], [], null],
        'failed list' => ['failed', [], [], [['match' => 'docker ps', 'stderr' => 'no <docker>', 'exit_code' => 1]], null, null],
    ]);

    it('shows a problem of Sentinel', function (array $settings, array $ssh, int $status, ?string $message) {
        $answer = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $ssh, $status) {
            $browser->onlyRefusals($status !== 200);
            actionsServers('root', ['is_metrics_enabled' => true, 'sentinel_token' => encrypt('token', false), ...$settings]);
            $browser->login();
            $browser->outside(ssh: $ssh);

            return actionsGet($browser, '/resources/insights/application/app-shop/metrics', ['interval' => 5]);
        });
        expect($answer->status)->toBe($status)->and($answer->body->message ?? null)->toBe($message);
    })->with([
        'refused token' => [[], [['match' => 'cpu/history', 'stdout' => "{\"error\":\"Unauthorized\"}\x1e[]"]], 422, 'Unauthorized, please check your metrics token or restart Sentinel to set a new token.'],
        'markup' => [[], [['match' => 'cpu/history', 'stdout' => "[]\x1e{\"error\":\"<b>\"}"]], 422, '&lt;b&gt;'],
        'no answer' => [[], [['match' => 'cpu/history', 'stderr' => 'no route', 'exit_code' => 255]], 200, null],
        'off' => [['is_metrics_enabled' => false], [], 200, null],
    ]);
});

function actionsTraffic(): array
{
    $overview = ['requests' => 1234, 'bytes_in' => 1000, 'bytes_out' => 5_000_000, 'status' => ['s2xx' => 1000, 's3xx' => 100, 's4xx' => 101, 's5xx' => 33], 'latency' => ['p50' => 1.5, 'p95' => 1234.56, 'p99' => 99999], 'unique_visitors' => 321];
    $rows = fn (string ...$values): array => array_map(fn (string $value, int $i): array => ['value' => $value, 'requests' => 50 - $i, 'bytes_out' => 10 * $i], $values, array_keys($values));

    return ['overview' => $overview, 'attribution' => 'IP data by <a>',
        'paths' => array_map(fn (array $row): array => ['path' => $row[0], 'app' => $row[1], 'requests' => $row[2], 'bytes_out' => 10, 'status' => ['s4xx' => 1, 's5xx' => 2], 's4xx' => 1, 's5xx' => 2, 'p95' => 3.5],
            [['/', 'app-shop', 900], ['/a?<b>', 'app-shop-7-api', 90], ['/', 'app-shop-pr-7', 9], ['/v', 'app-shop-api_v2', 8], ['__other__', 'app-shop', 7], ['/z', 'unknown', 1], ['/s', 'service-shop-front', 5]]),
        'series' => [['bucket' => 1767225600000, 's2xx' => 5, 's3xx' => 1, 's4xx' => 2, 's5xx' => 1, 'requests' => 9, 'bytes_in' => 5, 'bytes_out' => 6, 'unique_visitors' => 2, 'p95' => 1.25]],
        'breakdowns' => ['country' => $rows('DE', 'US'), 'browser' => $rows('Chrome'), 'device' => $rows('mobile', 'desktop'), 'ip' => $rows('1.2.3.4'), 'referer' => $rows('https://a.example/x', 'https://a.example/y'), 'status' => $rows('200')]];
}

describe('traffic of a resource', function () {
    it('reads the analytics', function (string $user, string $type, string $uuid, string $mode, string $domain) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $uuid, $mode) {
            actionsServers('ubuntu', ['is_traffic_analytics_enabled' => true, 'traffic_ip_mode' => $mode, 'sentinel_token' => encrypt('token', false)]);
            actionsState('applications', 'app-shop', ['fqdn' => 'https://shop.example.com:3000/x,https://b.example.com', 'docker_compose_domains' => '{"api_v2":{"domain":"https://api.example.com"}}']);
            DB::table('application_previews')->insert(['uuid' => 'preview-7', 'application_id' => Application::firstWhere('uuid', 'app-shop')->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'x', 'fqdn' => 'https://pr7.example.com', 'docker_compose_domains' => '{"api":{"domain":"https://pr7-api.example.com"}}']);
            DB::table('service_applications')->insert(['uuid' => 'part-front', 'name' => 'front', 'service_id' => Service::firstWhere('uuid', 'service-shop')->id, 'fqdn' => 'https://stack.example.com']);
            $browser->login($user);
            $browser->outside(ssh: [['match' => 'traffic/', 'stdout' => json_encode(actionsTraffic())]]);
            while ((int) date('s') >= 45) {
                usleep(200_000); // The cached answer of the first question belongs to its minute, and the last question needs it.
            }

            return array_map(fn (array $query): object => actionsGet($browser, "/resources/insights/$type/$uuid/analytics", $query), [[], ['range' => '7d'], ['range' => 'x']]);
        });
        expect($answers[0]->body->data->overview->requests)->toBe('1.23K')->and($answers[1]->body->range)->toBe('7d')->and($answers[2]->body->range)->toBe('24h')
            ->and(collect($answers[0]->body->data->topPaths)->pluck('domain')->filter()->all())->toContain($domain);
    })->with(['owner', 'member'])->with([['application', 'app-shop', 'full', 'pr7-api.example.com'], ['service', 'service-shop', 'anonymized', 'stack.example.com'], ['application', 'app-shop', 'off', 'pr7.example.com']]);

    it('explains why there is no traffic', function (string $user, array $settings, array $ssh, ?string $error) {
        $answer = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $settings, $ssh) {
            actionsServers('root', ['is_traffic_analytics_enabled' => true, 'sentinel_token' => encrypt('token', false), ...$settings]);
            $browser->login($user);
            $browser->outside(ssh: $ssh);
            $browser->onlyRefusals($user === 'root' || $ssh !== [] || isset($settings['is_reachable']));

            return actionsGet($browser, '/resources/insights/service/service-shop/analytics');
        });
        expect($answer->status)->toBe(in_array($user, ['root', 'granted'], true) ? 404 : 200)->and($answer->body->error ?? null)->toBe($error);
    })->with([
        'off' => ['owner', ['is_traffic_analytics_enabled' => false], [], null],
        'unreachable' => ['owner', ['is_reachable' => false], [], 'Server is not reachable.'],
        'old Sentinel' => ['owner', [], [['match' => 'traffic/', 'stdout' => '{"error":"not <found>"}']], 'not &lt;found&gt;'],
        'nonsense' => ['owner', [], [['match' => 'traffic/', 'stdout' => 'x']], 'Traffic analytics returned an invalid response.'],
        'failed command' => ['owner', [], [['match' => 'traffic/', 'stderr' => 'No such container', 'exit_code' => 1]], 'Traffic analytics is temporarily unavailable on this server.'],
        'another team' => ['root', [], [], null],
    ]);
});

const ACTIONS_PAGES = ['application' => ['application', 'app-shop', ACTIONS_APP], 'service' => ['service', 'service-shop', ACTIONS_SERVICE], 'database' => ['database', 'postgres-shop', ACTIONS_DATABASE]];
const ACTIONS_WEBHOOKS = ['manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea'];

/** The Docker networks of the servers get known names. */
function actionsNetworks(): void
{
    foreach (['Node 10' => 'network-ten', 'node 2' => 'network-two', 'Internal' => 'network-internal', 'Foreign' => 'network-foreign'] as $server => $uuid) {
        DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', $server)->value('id'))->update(['uuid' => $uuid]);
    }
}

/** The command that writes a new CA certificate has it as base64, so its text counts as a random value too. */
function actionsAuthority(LaravelGoWebBrowser $browser): void
{
    $browser->log[] = ['ssl_certificate' => base64_encode(SslCertificate::where('is_ca_certificate', true)->sole()->ssl_certificate)];
}

/** The first toast of an answer. */
function actionsToast(object $answer): ?array
{
    return isset($answer->body->toasts[0]) ? array_values((array) $answer->body->toasts[0]) : null;
}

describe('export of a resource', function () {
    it('gives the coolify.json file to a team admin', function (string $user, int $status, string $type, string $uuid, string $page) {
        $answer = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $uuid, $page) {
            $class = ['application' => Application::class, 'service' => Service::class, 'database' => StandalonePostgresql::class][$type];
            EnvironmentVariable::create(['key' => 'TOKEN', 'value' => 'a/b "é"', 'is_preview' => false, 'resourceable_type' => $class, 'resourceable_id' => $class::firstWhere('uuid', $uuid)->id]);
            $browser->login($user);
            $browser->onlyRefusals(! in_array($user, ['owner', 'guarded'], true));

            return actionsPost($browser, "$page/resource-operations/export");
        });
        // A grant for one application does not show the service.
        expect($answer->status)->toBe($user === 'granted' && $type === 'service' ? 404 : $status);
        if ($status === 200) {
            $file = json_decode($answer->body->file, true);
            expect($answer->body->file)->toEndWith("}\n")->toContain("\n    \"")->and(json_encode($file['resources'] ?? null))->toContain('TOKEN');
        }
    })->with(['owner' => ['owner', 200], 'member' => ['member', 403], 'granted' => ['granted', 403], 'guarded' => ['guarded', 200], 'root' => ['root', 404]])->with(ACTIONS_PAGES);
});

describe('migration of a resource', function () {
    it('is refused outside of development', function (string $user, string $type, string $uuid, string $page) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page) {
            actionsNetworks();
            DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'Internal')->value('id'))->update(['is_build_server' => true, 'server_role' => 'build']);
            $browser->login($user);
            $browser->onlyRefusals();

            return array_map(fn (array $body): object => actionsPost($browser, "$page/resource-operations/migrate", $body),
                [[], ['destinationUuid' => ['x']], ['destinationUuid' => 'network-two', 'migrateVolumeData' => 'x'], ['destinationUuid' => 'network-foreign'], ['destinationUuid' => 'none'], ['destinationUuid' => 'network-internal'], ['destinationUuid' => 'network-two']]);
        });
        if ($user === 'owner') {
            expect($answers[0]->status)->toBe(422)->and(actionsToast($answers[3]))->toBe(['error', 'Error', 'Destination not found.'])
                ->and(actionsToast($answers[6]))->toBe(['error', 'Error', 'Resource migration is only available in development mode.']);
        }
    })->with(['owner', 'member', 'granted', 'root'])->with(ACTIONS_PAGES);
});

// INERTIA_DEVTOOLS_ENABLED=false SERVER_TIMING_ENABLED=false LARAVEL_GO_WEB_APP_ENV=local scripts/test-laravel-go-web --filter='migrates in development'
describe('migration of a resource in development', function () {
    it('migrates in development', function (string $user, string $destination, bool $copyData, string $type, string $uuid, string $page) {
        $answer = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $destination, $copyData, $type, $uuid, $page) {
            actionsServers('ubuntu');
            actionsNetworks();
            DB::table('additional_destinations')->delete();
            $class = ['application' => Application::class, 'service' => Service::class, 'database' => StandalonePostgresql::class][$type];
            if ($type !== 'service') {
                LocalPersistentVolume::updateOrCreate(['name' => 'data-one', 'resource_type' => $class, 'resource_id' => $class::firstWhere('uuid', $uuid)->id], ['mount_path' => '/one']);
            }
            $browser->login($user);

            return actionsPost($browser, "$page/resource-operations/migrate", ['destinationUuid' => $destination, 'migrateVolumeData' => $copyData]);
        });
        if ($user === 'owner' && $destination === 'network-two') {
            expect(actionsToast($answer)[0])->toBe('success')->and($answer->body->redirect)->toEndWith('#resource-operations');
        }
    })->with([['owner', 'network-two', true], ['owner', 'network-two', false], ['owner', 'network-ten', true], ['owner', 'network-foreign', true], ['granted', 'network-ten', true], ['granted', 'network-two', true], ['member', 'network-two', true]])->with(ACTIONS_PAGES);
})->skip(fn (): bool => getenv('LARAVEL_GO_WEB_APP_ENV') !== 'local', 'Only a development instance migrates resources.');

describe('clone of a resource with its data', function () {
    it('starts to copy the volumes', function (string $user, string $destination, string $type, string $uuid, string $page) {
        $answer = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $destination, $type, $uuid, $page) {
            actionsServers('ubuntu');
            actionsNetworks();
            if ($type !== 'service') {
                DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'Internal')->value('id'))->update(['is_build_server' => true, 'server_role' => 'build']);
                $class = ['application' => Application::class, 'database' => StandalonePostgresql::class][$type];
                LocalPersistentVolume::updateOrCreate(['name' => 'data-one', 'resource_type' => $class, 'resource_id' => $class::firstWhere('uuid', $uuid)->id], ['mount_path' => '/one']);
            }
            $browser->random([...ACTIONS_WEBHOOKS, 'uuid', 'redirect', 'custom_labels', 'fqdn', 'config_hash', 'container_name'], false)->login($user);
            $browser->onlyRefusals($destination === 'network-internal' && $type !== 'service' || in_array($user, ['member', 'root'], true) || $user === 'granted' && $type !== 'database');

            return actionsPost($browser, "$page/resource-operations/clone", ['destinationUuid' => $destination, 'cloneVolumeData' => true]);
        });
        if ($user === 'owner') {
            expect($answer->status)->toBe(200);
            $destination === 'network-internal' && $type !== 'service' ? expect(actionsToast($answer))->toBe(['error', 'Error', 'Destination not found.']) : expect($answer->body->redirect)->toEndWith('#resource-operations');
        }
    })->with([['owner', 'network-two'], ['owner', 'network-ten'], ['owner', 'network-internal'], ['granted', 'network-ten'], ['member', 'network-two'], ['root', 'network-two']])->with(ACTIONS_PAGES);

    it('keeps what a refused clone wrote', function (string $type, string $uuid, string $page) {
        [$answer, $left] = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($type, $uuid, $page) {
            actionsServers();
            actionsNetworks();
            $class = ['application' => Application::class, 'service' => Service::class, 'database' => StandalonePostgresql::class][$type];
            SharedEnvironmentVariable::forceCreate(['key' => 'LOCKED', 'value' => 'shared', 'type' => 'team', 'team_id' => $lab->ids['teams']['bakery'], 'is_shown_once' => true]);
            $variable = EnvironmentVariable::create(['key' => 'TOKEN', 'value' => 'plain', 'is_preview' => false, 'resourceable_type' => $class, 'resourceable_id' => $class::firstWhere('uuid', $uuid)->id]);
            DB::table('environment_variables')->where('id', $variable->id)->update(['value' => encrypt('{{team.LOCKED}}')]);
            // This user can change the resource and cannot read the variables of the team.
            DB::table('team_user')->where('user_id', $lab->ids['users']['granted'])->where('team_id', $lab->ids['teams']['bakery'])->update(['access' => json_encode([['scope' => 'project', 'uuid' => 'project-shop', 'levels' => ['write']]])]);
            $browser->random([...ACTIONS_WEBHOOKS, 'uuid', 'redirect', 'custom_labels', 'fqdn', 'config_hash', 'container_name'], false)->login('granted');
            $browser->onlyRefusals();
            $answer = actionsPost($browser, "$page/resource-operations/clone", ['destinationUuid' => 'network-ten']);

            return [$answer, DB::table((new $class)->getTable())->where('name', 'like', '%clone%')->count()];
        });
        expect(actionsToast($answer))->toBe(['error', 'Error', 'You cannot reference the shared variable team.LOCKED, because you cannot read its value.'])->and($left)->toBe($type === 'application' ? 0 : 1);
    })->with(ACTIONS_PAGES);

    it('refuses a clone into another project whose variables the user cannot read', function (string $type, string $uuid, string $page) {
        [$answer, $clones] = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($type, $uuid, $page) {
            actionsServers();
            actionsNetworks();
            $class = ['application' => Application::class, 'service' => Service::class, 'database' => StandalonePostgresql::class][$type];
            $variable = EnvironmentVariable::create(['key' => 'TOKEN', 'value' => 'plain', 'is_preview' => false, 'resourceable_type' => $class, 'resourceable_id' => $class::firstWhere('uuid', $uuid)->id]);
            DB::table('environment_variables')->where('id', $variable->id)->update(['value' => encrypt('{{project.LOCKED}}')]);
            DB::table('team_user')->where('user_id', $lab->ids['users']['granted'])->where('team_id', $lab->ids['teams']['bakery'])->update(['access' => json_encode([['scope' => 'project', 'uuid' => 'project-shop', 'levels' => ['write']], ['scope' => 'environment', 'uuid' => 'env-blog', 'levels' => ['write']]])]);
            $browser->random(['uuid'], false)->login('granted');
            $browser->onlyRefusals();
            $answer = actionsPost($browser, "$page/resource-operations/clone", ['destinationUuid' => 'network-ten', 'environmentId' => DB::table('environments')->where('uuid', 'env-blog')->value('id')]);

            return [$answer, DB::table((new $class)->getTable())->where('name', 'like', '%clone%')->count()];
        });
        expect(actionsToast($answer))->toBe(['error', 'Error', 'The resource references the shared variable project.LOCKED, and you cannot read the project variables of the target environment.'])->and($clones)->toBe(0);
    })->with(ACTIONS_PAGES);

    it('needs a destination for the source', function (string $type, string $uuid, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $uuid, $page) {
            actionsNetworks();
            actionsState(['application' => 'applications', 'service' => 'services', 'database' => 'standalone_postgresqls'][$type], $uuid, ['destination_id' => 99999]);
            $browser->random([...ACTIONS_WEBHOOKS, 'uuid', 'redirect'], false)->login();
            $browser->onlyRefusals();

            return actionsPost($browser, "$page/resource-operations/clone", ['destinationUuid' => 'network-two', 'cloneVolumeData' => true]);
        });
    })->with(['database' => ACTIONS_PAGES['database']]);
});

/** The answers of the secret managers. The cases use only the first one. */
function actionsVault(bool $works): array
{
    return array_map(fn (array $reply): array => [...$reply, 'optional' => $reply['match'] === 'vault.example.com'], $works ? Vault::replies() : Vault::refusal());
}

describe('start of a resource', function () {
    it('starts and restarts a database', function (string $action, string $user, string $sshUser, array $state = [], array $server = [], ?string $error = null) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $action, $sshUser, $state, $server, $error) {
            actionsServers($sshUser, $server);
            actionsState('standalone_postgresqls', 'postgres-shop', $state);
            $browser->random(['activityId', 'ssl_certificate', 'ssl_private_key', 'valid_until'], false)->login($user);
            $browser->onlyRefusals($error !== null || in_array($user, ['member', 'root'], true));
            $answers = [actionsPost($browser, "/resources/layout/database/postgres-shop/actions/$action"), actionsPost($browser, "/resources/layout/database/postgres-shop/actions/$action")];
            ($state['enable_ssl'] ?? false) && actionsAuthority($browser);

            return $answers;
        });
        if ($user === 'member' || $user === 'root') {
            expect($answers[0]->status)->toBe($user === 'root' ? 404 : 403);
        } elseif ($error === null) {
            expect($answers[0]->body->activityId)->toBeInt()->and(DB::table('activity_log')->count())->toBeGreaterThan(0);
        } else {
            expect(actionsToast($answers[0])[0])->toBe('error')->and(actionsToast($answers[0])[2])->toContain($error);
        }
    })->with(['start', 'restart'])->with([
        'owner' => ['owner', 'root'], 'as another user' => ['owner', 'ubuntu'], 'member' => ['member', 'root'], 'granted' => ['granted', 'root'], 'root' => ['root', 'root'],
        'public' => ['owner', 'root', ['is_public' => true, 'public_port' => 5555]], 'with SSL' => ['owner', 'root', ['enable_ssl' => true]],
        'unreachable' => ['owner', 'root', [], ['is_reachable' => false], 'Server is not functional'],
    ]);

    it('starts a service that already deploys', function (string $action, bool $refused) {
        $answer = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($action, $refused) {
            actionsServers();
            DB::table('activity_log')->insert(['id' => 71, 'log_name' => 'default', 'description' => '[]', 'properties' => json_encode(['type_uuid' => 'service-shop', 'status' => 'in_progress', 'team_id' => $lab->ids['teams']['bakery']]), 'created_at' => now()->subMinute(), 'updated_at' => now()->subMinute()]);
            $browser->random(['activityId'], false)->login();
            $browser->onlyRefusals($refused);

            return actionsPost($browser, "/resources/layout/service/service-shop/actions/$action");
        });
        $refused ? expect(actionsToast($answer))->toBe(['error', 'Error', 'There is a deployment in progress.']) : expect($answer->body->activityId)->toBeInt();
    })->with([['force-deploy', false], ['start', true], ['restart', true], ['pull-and-restart', true]]);

    it('starts a service with a secret manager', function (string $action, bool $works) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($action, $works) {
            actionsServers();
            $service = Service::firstWhere('uuid', 'service-shop');
            Vault::link($service, $lab->ids['teams']['bakery']);
            Vault::variables($service, ['TOKEN' => '{{vault.TOKEN}}']);
            $browser->random(['activityId'], false)->login();
            $browser->outside(http: actionsVault($works));
            $browser->onlyRefusals(! $works);
            actionsPost($browser, "/resources/layout/service/service-shop/actions/$action");
        });
    })->with(['start', 'restart', 'force-deploy'])->with([true, false]);

    it('needs a server', function (string $type, string $table, string $uuid, string $action, int $destination) {
        $answer = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $table, $uuid, $action, $destination) {
            if ($destination === 0) {
                actionsState($table, $uuid, ['destination_id' => 99999]);
            } else {
                DB::table('servers')->where('name', 'Node 10')->update(['deleted_at' => now()]);
            }
            $type === 'application' && actionsState($table, $uuid, ['docker_registry_image_name' => 'registry.example.com/shop']); // It runs on two servers.
            $browser->login();
            $browser->onlyRefusals();

            return actionsPost($browser, "/resources/layout/$type/$uuid/actions/$action");
        });
        expect(actionsToast($answer)[0])->toBe('error');
    })->with([['application', 'applications', 'app-shop', 'deploy'], ['application', 'applications', 'app-shop', 'restart'], ['database', 'standalone_postgresqls', 'postgres-shop', 'start']])->with(['destination' => 0, 'server' => 1]);
});

describe('logs of a resource', function () {
    it('hides the values of a secret manager', function (string $user, bool $works, string $action) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $works, $action) {
            actionsServers('ubuntu');
            DB::table('additional_destinations')->delete();
            $application = Application::firstWhere('uuid', 'app-shop');
            Vault::link($application, $lab->ids['teams']['bakery']);
            Vault::variables($application, ['TOKEN' => '{{vault.TOKEN}}', 'PLAIN' => 'plain-value']);
            $browser->login($user);
            $browser->outside(ssh: [
                ['match' => 'docker ps', 'stdout' => json_encode(['ID' => 'c1', 'Names' => 'app-shop-1', 'State' => 'running', 'Labels' => 'coolify.name=app-shop,coolify.applicationId='.$application->id])],
                ['match' => 'docker logs', 'stdout' => '2026-01-01T00:00:01.000000000Z remote-secret-one and plain-value'],
            ], http: actionsVault($works));
            $source = ['server' => DB::table('servers')->where('id', $application->destination->server_id)->value('uuid'), 'container' => 'app-shop-1'];
            $browser->onlyRefusals($user === 'granted');

            return array_map(fn (bool $hide): object => actionsPost($browser, "/resources/logs/application/app-shop/$action", [...$source, 'hide_secrets' => $hide]), [true, false]);
        });
        if ($user === 'owner') {
            expect($answers[0]->body->logs)->toContain('and ')->not->toContain('plain-value')->and($answers[1]->body->logs)->toContain('remote-secret-one');
            $works && expect($answers[0]->body->logs)->not->toContain('remote-secret-one');
        }
    })->with(['owner', 'granted'])->with([true, false])->with(['copy', 'download']);
});

const ACTIONS_TYPED = '/project/project-shop/environment/env-staging/database/typed-shop';

/** A new database `typed-shop` next to postgres-shop. */
function actionsDatabase(string $class, array $values = []): object
{
    $database = StandalonePostgresql::firstWhere('uuid', 'postgres-shop');

    return $class::forceCreate([...$values, 'name' => 'Typed <b>', 'uuid' => 'typed-shop', 'environment_id' => $database->environment_id, 'destination_type' => $database->destination_type, 'destination_id' => $database->destination_id]);
}

/** Opens the General page, sends the requests, and opens it again. */
function actionsGeneral(LaravelGoWebBrowser $browser, array $requests): array
{
    $browser->visit(ACTIONS_TYPED);
    $answers = array_map(fn (array $request): object => actionsPost($browser, ACTIONS_TYPED."/general$request[0]", $request[1] ?? []), $requests);
    $browser->visit(ACTIONS_TYPED);

    return $answers;
}

/** Another application with the values of app-shop. The factory has random values, which differ between the two runs. */
function actionsCopy(array $values): void
{
    $source = (array) DB::table('applications')->where('uuid', 'app-shop')->sole();
    $id = DB::table('applications')->insertGetId([...Arr::except($source, 'id'), ...$values]);
    $settings = (array) DB::table('application_settings')->where('application_id', $source['id'])->sole();
    DB::table('application_settings')->insert([...Arr::except($settings, 'id'), 'application_id' => $id]);
}

/** actionsGeneral() for a page that fails. PHP shows the text of a TypeError with the names of its classes. */
function actionsErrors(LaravelGoWebBrowser $browser, array $requests): array
{
    $answers = actionsGeneral($browser, $requests);
    foreach ($browser->log as $reply) {
        $page = is_array($reply['body']) ? $reply['body']['page'] ?? null : null;
        $message = $page?->props->message ?? null;
        if ($message === 'Server Error' || str_contains((string) $message, 'must be of type')) {
            $page->props->message = 'a defect';
        }
    }

    return $answers;
}

/** The applications around a SQLite database: one can use its volume, one has it in its Compose file, and one is on another server. */
function actionsSqlite(array $values = []): object
{
    $database = actionsDatabase(StandaloneSqlite::class, ['image' => 'peakimages/sqlite:3.53.4-v0.1.0', 'sqlite_databases' => 'app.db,other.db', ...$values]);
    $volume = $database->persistentStorages()->whereNull('host_path')->orderBy('id')->value('name');
    $app = Application::firstWhere('uuid', 'app-shop');
    $app->additional_servers()->detach();
    $app->forceFill(['name' => 'Web <b>'])->saveQuietly();
    $staging = DB::table('environments')->where('uuid', 'env-staging')->value('id');
    $compose = fn (string $volumes): string => "services:\n  api:\n    image: nginx\n    volumes: ['data:/x']\nvolumes:\n  data:\n$volumes";
    actionsCopy(['uuid' => 'app-mounts', 'name' => 'Mounts', 'build_pack' => 'dockercompose', 'docker_compose_raw' => $compose("    external: true\n    name: $volume\n")]);
    actionsCopy(['uuid' => 'app-compose', 'name' => 'Compose', 'environment_id' => $staging, 'build_pack' => 'dockercompose', 'docker_compose_raw' => $compose("    driver: local\n")]);
    actionsCopy(['uuid' => 'app-broken', 'name' => 'Broken', 'environment_id' => $staging, 'build_pack' => 'dockercompose', 'docker_compose_raw' => 'services: [']);
    actionsCopy(['uuid' => 'app-staging', 'name' => 'Staging', 'environment_id' => $staging]);
    actionsCopy(['uuid' => 'app-far', 'name' => 'Far', 'environment_id' => $staging,
        'destination_id' => DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'node 2')->value('id'))->value('id')]);

    return $database;
}

function actionsLink(object $database, string $application, string $uuid = 'volume-linked'): int
{
    return DB::table('local_persistent_volumes')->insertGetId(['uuid' => $uuid, 'name' => $database->persistentStorages()->value('name'), 'mount_path' => '/lite', 'standalone_sqlite_id' => $database->id, 'is_preview_suffix_enabled' => false,
        'resource_type' => Application::class, 'resource_id' => Application::withoutGlobalScopes()->where('uuid', $application)->value('id') ?? 9999, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
}

describe('SQLite settings', function () {
    it('shows the settings and the applications', function (string $user, bool $deletedVolume) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $deletedVolume) {
            $database = actionsSqlite(['custom_docker_run_options' => '--cap-add X']);
            foreach (['app-shop', 'app-staging', 'none'] as $i => $application) {
                actionsLink($database, $application, "volume-$i");
            }
            $deletedVolume && $database->persistentStorages()->delete();
            $browser->login($user);
            $browser->visit(ACTIONS_TYPED);
        });
    })->with(['owner', 'member', 'granted', 'root'])->with([false, true]);

    it('saves the settings', function (string $user) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            actionsSqlite();
            $browser->login($user);
            $browser->onlyRefusals($user === 'member');

            return actionsGeneral($browser, [
                ['', ['sqliteDatabases' => ' a.db , ,b.db,', 'name' => 'New', 'description' => 'About', 'customDockerRunOptions' => '--cap-add Y']], ['', ['sqliteDatabases' => ' , ']], ['', ['sqliteDatabases' => 'a b,../c']], ['', ['sqliteDatabases' => str_repeat('a', 256)]],
                ['', ['image' => 'x y', 'name' => '']], ['', ['image' => ['x']]], ['', ['customDockerRunOptions' => ['x']]], ['', ['isLogDrainEnabled' => 'x']], ['', ['sqliteDatabases' => ['x']]], ['', ['publicPort' => ['x'], 'isPublic' => true]],
                ['/ssl', ['enableSsl' => true]], ['/ssl/regenerate'], ['/log-drain', ['isLogDrainEnabled' => true]], ['/init-scripts', []], ['/keep-data-volume', []], ['/public', ['isPublic' => true]],
            ]);
        });
        if ($user !== 'member') {
            expect($answers[0]->body->values)->toMatchObject(['sqliteDatabases' => 'a.db,b.db', 'name' => 'New'])->and(actionsToast($answers[1])[2])->toBe('The Database Files field is required.')->and($answers[10]->status)->toBe(404);
        }
    })->with(['owner', 'granted', 'member']);

    it('connects an application', function (string $user, string $application, mixed $mount = '/data', ?Closure $prepare = null) {
        [$answers, $volumes] = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $application, $mount, $prepare) {
            $database = actionsSqlite();
            $prepare && $prepare($database);
            $browser->login($user);
            $browser->visit(ACTIONS_TYPED);
            $answers = [actionsPost($browser, ACTIONS_TYPED.'/general/sqlite/connect', ['applicationUuid' => $application, 'mountPath' => $mount])];
            $browser->onlyRefusals(! isset($answers[0]->body->redirect) && ! isset($answers[0]->body->composeSnippet));
            $browser->visit(ACTIONS_TYPED);

            return [$answers, DB::table('local_persistent_volumes')->where('standalone_sqlite_id', $database->id)->pluck('mount_path')->all()];
        });
        if ($prepare === null && $mount === '/data' && $user === 'owner' && in_array($application, ['app-shop', 'app-staging'], true)) {
            expect($answers[0]->body->redirect)->toEndWith("/$application/persistent-storage")->and($volumes)->toBe(['/data']);
        }
        if ($application === 'app-compose' && $user === 'owner') {
            expect($answers[0]->body->composeSnippet)->toContain('external: true')->toContain("  api:\n")->and($volumes)->toBe([]);
        }
    })->with([
        ['owner', 'app-shop'], ['owner', 'app-staging'], ['owner', 'app-compose'], ['owner', 'app-broken'], ['owner', 'app-mounts'], ['owner', 'app-far'], ['owner', 'none'], ['owner', ''], ['member', 'app-staging'], ['root', 'app-staging'],
        ['granted', 'app-shop'], ['granted', 'app-staging'], ['granted', 'app-mounts'], ['owner', 'app-shop', ''], ['owner', 'app-shop', 'data'], ['owner', 'app-shop', '/a/../b'], ['owner', 'app-shop', ['x']], ['owner', 'app-shop', '/'.str_repeat('a', 255)],
        'linked' => ['owner', 'app-shop', '/data', fn (object $database) => actionsLink($database, 'app-shop')],
        'managed' => ['owner', 'app-shop', '/data', fn () => DB::table('applications')->where('uuid', 'app-shop')->update(['config_key' => 'web'])],
        'several servers' => ['owner', 'app-shop', '/data', fn () => DB::table('additional_destinations')->insert(['application_id' => Application::firstWhere('uuid', 'app-shop')->id, 'server_id' => DB::table('servers')->where('name', 'node 2')->value('id'),
            'standalone_docker_id' => DB::table('standalone_dockers')->value('id'), 'status' => 'exited', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01'])],
        'bad volume' => ['owner', 'app-shop', '/data', fn (object $database) => DB::table('local_persistent_volumes')->where('resource_type', StandaloneSqlite::class)->update(['name' => 'a b'])],
        'no volume' => ['owner', 'app-staging', '/data', fn (object $database) => DB::table('local_persistent_volumes')->delete()],
    ]);

    it('unlinks an application', function (string $user, string $application, mixed $id = null) {
        [$answer, $left] = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $application, $id) {
            $database = actionsSqlite();
            $volume = actionsLink($database, $application);
            $browser->login($user);
            $browser->visit(ACTIONS_TYPED);
            $answer = actionsPost($browser, ACTIONS_TYPED.'/general/sqlite/unlink', ['id' => $id ?? $volume]);
            $browser->onlyRefusals($answer->status !== 200);

            return [$answer, DB::table('local_persistent_volumes')->where('id', $volume)->exists()];
        });
        $works = $id === null && ($user === 'owner' || $user === 'granted' && in_array($application, ['app-staging', 'none'], true));
        expect($left)->toBe(! $works)->and($answer->status === 200)->toBe($works);
    })->with([
        ['owner', 'app-shop'], ['owner', 'none'], ['member', 'app-shop'], ['granted', 'app-shop'], ['granted', 'app-staging'], ['granted', 'app-mounts'], ['granted', 'none'], ['member', 'none'], ['root', 'app-shop'],
        ['owner', 'app-shop', 9999], ['owner', 'app-shop', 'x'], ['owner', 'app-shop', ''],
    ]);

    it('has these actions only for SQLite', function () {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            $browser->onlyRefusals();

            return [actionsPost($browser, ACTIONS_DATABASE.'/general/sqlite/connect'), actionsPost($browser, ACTIONS_DATABASE.'/general/sqlite/unlink')];
        });
        expect([$answers[0]->status, $answers[1]->status])->toBe([404, 404]);
    });
});

describe('login of Redis, KeyDB and Dragonfly', function () {
    it('hides a locked login and keeps it', function (string $user, string $class, array $columns, array $variables, bool $legacy, array $bodies) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $class, $columns, $variables, $legacy, $bodies) {
            $team = $lab->ids['teams']['bakery'];
            foreach (['OPEN' => false, 'LOCKED' => true] as $key => $locked) {
                SharedEnvironmentVariable::forceCreate(['key' => $key, 'value' => "shared-$key", 'type' => 'team', 'team_id' => $team, 'is_shown_once' => $locked]);
            }
            SharedEnvironmentVariable::forceCreate(['key' => 'OPEN', 'value' => 'of-staging', 'type' => 'environment', 'team_id' => $team, 'environment_id' => DB::table('environments')->where('uuid', 'env-staging')->value('id')]);
            $database = actionsDatabase($class, ['is_public' => true, 'public_port' => 6666, ...$columns]);
            DB::table($database->getTable())->where('id', $database->id)->update(['legacy_password_quoting' => $legacy]);
            foreach ($variables as $key => $variable) {
                EnvironmentVariable::query()->where('resourceable_type', $class)->where('resourceable_id', $database->id)->where('key', $key)->delete();
                EnvironmentVariable::create(['key' => $key, 'is_preview' => false, 'resourceable_type' => $class, 'resourceable_id' => $database->id, ...$variable]);
            }
            $browser->login($user);
            $browser->onlyRefusals($user === 'member');

            return actionsGeneral($browser, array_map(fn (array $body): array => ['', $body], $bodies));
        });
        if ($user === 'owner') {
            expect($answers[0]->status)->toBe(200)->and(actionsToast($answers[0]))->toBe(['success', 'Success', 'Database updated.']);
        }
    })->with(['owner', 'granted', 'member'])->with([
        'locked Redis password' => [StandaloneRedis::class, [], ['REDIS_PASSWORD' => ['value' => 'top-secret', 'is_shown_once' => true]], false, [['name' => 'Other'], ['redisPassword' => 'a b', 'redisUsername' => 'shop'], ['redisPassword' => ['x']]]],
        'locked Redis login' => [StandaloneRedis::class, [], ['REDIS_PASSWORD' => ['value' => 'top-secret', 'is_shown_once' => true], 'REDIS_USERNAME' => ['value' => 'boss', 'is_shown_once' => true]], false, [['redisUsername' => 'a b'], ['redisUsername' => ['x']]]],
        'Redis with a team variable' => [StandaloneRedis::class, [], ['REDIS_PASSWORD' => ['value' => '{{team.OPEN}}'], 'REDIS_USERNAME' => ['value' => '{{team.OPEN}}']], false, [['description' => 'x'], ['redisPassword' => '{{team.LOCKED}}']]],
        'Redis with an environment variable' => [StandaloneRedis::class, [], ['REDIS_PASSWORD' => ['value' => '{{environment.OPEN}}']], false, [['description' => 'x']]],
        'Redis with a locked variable' => [StandaloneRedis::class, [], ['REDIS_PASSWORD' => ['value' => '{{team.LOCKED}}']], false, [['description' => 'x', 'redisPassword' => 'other']]],
        'Redis with an unknown variable' => [StandaloneRedis::class, [], ['REDIS_PASSWORD' => ['value' => 'x-{{team.NONE}}']], false, [['description' => 'x']]],
        'KeyDB locked' => [StandaloneKeydb::class, ['keydb_password' => 'column'], ['REDIS_PASSWORD' => ['value' => 'top-secret', 'is_shown_once' => true]], false, [['name' => 'Other']]],
        'KeyDB locked but old' => [StandaloneKeydb::class, ['keydb_password' => 'column'], ['REDIS_PASSWORD' => ['value' => 'top-secret', 'is_shown_once' => true]], true, [['name' => 'Other']]],
        'Dragonfly with a team variable' => [StandaloneDragonfly::class, ['dragonfly_password' => 'column'], ['REDIS_PASSWORD' => ['value' => '{{team.OPEN}}']], false, [['name' => 'Other']]],
        'Dragonfly with a locked variable' => [StandaloneDragonfly::class, ['dragonfly_password' => 'column'], ['REDIS_PASSWORD' => ['value' => '{{team.LOCKED}}']], false, [['name' => 'Other']]],
        'Dragonfly with a secret manager' => [StandaloneDragonfly::class, ['dragonfly_password' => 'column'], ['REDIS_PASSWORD' => ['value' => '{{vault.TOKEN}}']], true, [['name' => 'Other']]],
    ]);
});

describe('unusual database settings', function () {
    it('answers a list in a field', function (string $class, array $values, array $requests) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($class, $values, $requests) {
            actionsServers();
            DB::table('server_settings')->update(['logdrain_type' => 'custom']);
            actionsDatabase($class, ['status' => 'running:healthy', ...$values]);
            $browser->login();
            actionsErrors($browser, $requests);
        });
    })->with([
        'postgresql' => [StandalonePostgresql::class, ['postgres_password' => 'secret'], [['', ['portsMappings' => ['x']]], ['', ['portsMappings' => [], 'name' => '<']], ['', ['publicPort' => []]], ['', ['postgresConf' => ['x']]], ['', ['postgresPassword' => ['x']]], ['', ['isPublic' => ['x']]],
            ['', ['customDockerRunOptions' => ['x' => 'y'], 'name' => '<']], ['', ['description' => "a\0b"]], ['/public', ['isPublic' => true, 'publicPort' => ['x']]], ['/public', ['isPublic' => true, 'publicPort' => 5555, 'postgresConf' => ['x']]], ['/log-drain', ['isLogDrainEnabled' => true, 'publicPort' => ['x']]],
            ['/log-drain', ['isLogDrainEnabled' => true, 'postgresInitdbArgs' => ['x']]], ['/ssl', ['enableSsl' => true, 'sslMode' => null]], ['/ssl', ['enableSsl' => true, 'sslMode' => ['x']]]]],
        'mysql' => [StandaloneMysql::class, ['mysql_root_password' => 'root', 'mysql_password' => 'secret'], [['', ['mysqlConf' => []]], ['/ssl', ['enableSsl' => true, 'sslMode' => null]]]],
        'keydb' => [StandaloneKeydb::class, ['keydb_password' => 'secret'], [['', ['keydbConf' => ['x']]], ['', ['customDockerRunOptions' => ['x']]]]],
    ]);

    it('works without a server', function (bool $public) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($public) {
            $database = actionsDatabase(StandalonePostgresql::class, ['postgres_password' => 'secret', 'status' => 'running:healthy', 'public_port' => 5555, 'is_public' => $public]);
            DB::table('ssl_certificates')->insert(['ssl_certificate' => encrypt('old', false), 'ssl_private_key' => encrypt('old', false), 'resource_type' => $database->getMorphClass(), 'resource_id' => $database->id, 'server_id' => $database->destination->server_id,
                'common_name' => 'typed-shop', 'valid_until' => '2026-01-01', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            DB::table('standalone_postgresqls')->where('uuid', 'typed-shop')->update(['destination_id' => 99999]);
            $browser->login();
            $answers = actionsGeneral($browser, [['/public', ['isPublic' => ! $public]], ['/ssl/regenerate'], ['/log-drain', ['isLogDrainEnabled' => true]], ['/proxy-logs'], ['', ['name' => 'Saved']]]);
            foreach ($browser->log as $reply) {
                // PHP shows the text of a TypeError with paths of its files.
                $text = (string) ($reply['body']->toasts[0]->description ?? '');
                if (str_contains($text, 'must be of type') || $text === 'The database has no server.') {
                    $reply['body']->toasts[0]->description = 'no server';
                }
            }

            return $answers;
        });
        expect($answers[0]->body->isPublic)->toBe($public)->and(actionsToast($answers[1])[0])->toBe('error')->and(actionsToast($answers[4]))->toBe(['success', 'Success', 'Database updated.']);
    })->with([true, false]);

    it('makes a missing CA certificate', function (string $sshUser) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($sshUser) {
            actionsServers($sshUser);
            $database = actionsDatabase(StandalonePostgresql::class, ['postgres_password' => 'secret', 'enable_ssl' => true]);
            DB::table('ssl_certificates')->delete();
            DB::table('ssl_certificates')->insert(['ssl_certificate' => encrypt('old', false), 'ssl_private_key' => encrypt('old', false), 'resource_type' => $database->getMorphClass(), 'resource_id' => $database->id, 'server_id' => $database->destination->server_id,
                'configuration_dir' => '/data/coolify/databases/typed-shop', 'mount_path' => '/certs', 'subject_alternative_names' => '[]', 'common_name' => 'typed-shop', 'valid_until' => '2026-01-01', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            $browser->random(['ssl_certificate', 'ssl_private_key', 'content', 'validUntil', 'valid_until'], false)->login();

            $answers = actionsGeneral($browser, [['/ssl/regenerate']]);
            actionsAuthority($browser);

            return $answers;
        });
        expect(actionsToast($answers[0])[0])->toBe('success');
    })->with(['root', 'ubuntu']);

    it('changes init scripts with missing fields', function (mixed $stored) {
        $answers = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($stored) {
            actionsServers();
            actionsDatabase(StandalonePostgresql::class, ['postgres_password' => 'secret']);
            DB::table('standalone_postgresqls')->where('uuid', 'typed-shop')->update(['init_scripts' => json_encode($stored)]);
            $browser->login();
            $browser->onlyRefusals($stored === 'x');

            return actionsErrors($browser, [
                ['/init-scripts/save', ['originalFilename' => 'b.sql', 'filename' => 'b.sql', 'content' => 'SELECT 2']], ['/init-scripts/save', ['originalFilename' => 'a.sql', 'filename' => 'c.sql', 'content' => 'x']],
                ['/init-scripts/save', ['originalFilename' => 'none.sql', 'filename' => 'd.sql', 'content' => 'x']], ['/init-scripts/delete', ['filename' => 'a.sql']], ['/init-scripts/delete', ['filename' => 'b.sql']],
                ['/init-scripts', ['new_filename' => 'new.sql', 'new_content' => 'x']],
            ]);
        });
        $stored !== 'x' && expect(actionsToast($answers[5]))->toBe(['success', 'Success', 'Init script added.']);
    })->with([
        'no filename' => [[['index' => 0, 'filename' => 'a.sql', 'content' => 'x'], ['index' => 1, 'content' => 'y'], ['index' => 2, 'filename' => 'b.sql', 'content' => 'z']]],
        'no index' => [[['filename' => 'a.sql', 'content' => 'x'], ['filename' => 'b.sql']]], 'no objects' => [['x']], 'a text' => ['x'],
    ]);
});
