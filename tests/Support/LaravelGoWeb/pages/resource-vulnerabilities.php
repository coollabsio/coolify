<?php

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/** One time for both runs, so "3 hours ago" and the stored times are the same. */
function vulnerabilityTime(int $hoursAgo): string
{
    static $now;

    return ($now ??= now()->startOfMinute())->copy()->subHours($hoursAgo)->subMinutes(5)->toDateTimeString();
}

function vulnerability(string $id, array $more = []): array
{
    return ['id' => $id, 'aliases' => [], 'severity' => 'high', 'package' => 'openssl', 'version' => '3.0.1', 'type' => 'deb', 'fixedIn' => '3.0.2', 'fixState' => 'fixed', 'kev' => false, 'epss' => 0.01,
        'risk' => 5.5, 'summary' => "Flaw <$id>, \"x\"", 'cvssScore' => 7.5, 'title' => "A flaw $id", 'displayId' => $id, ...$more];
}

function candidate(string $ref, array $fixed, array $more = []): array
{
    return ['ref' => $ref, 'digest' => 'sha256:'.str_repeat('c', 64), 'kind' => 'line', 'better' => true, 'fixed_ids' => $fixed, 'added' => 0, 'eol' => null, 'scanned_at' => str_replace(' ', 'T', vulnerabilityTime(2)).'+00:00', ...$more];
}

function candidates(array $entries, string $status = 'ok', array $more = []): array
{
    return ['status' => $status, 'checked_at' => str_replace(' ', 'T', vulnerabilityTime(5)).'+00:00', 'error' => null, 'entries' => $entries, ...$more];
}

const VULNERABLE = ['application' => ['App\Models\Application', 'applications', 'app-shop'], 'database' => ['App\Models\StandalonePostgresql', 'standalone_postgresqls', 'postgres-shop'], 'service' => ['App\Models\Service', 'services', 'service-shop']];

function vulnerableId(string $table, string $uuid): int
{
    return DB::table($table)->where('uuid', $uuid)->value('id');
}

/** A scan of the resource of a type, or of a part of the service ("ServiceApplication:part-web"). */
function vulnerableScan(string $owner, string $image, array $findings, array $values = []): int
{
    [$class, $uuid] = [...explode(':', $owner), null];
    [$class, $id] = $uuid === null ? [VULNERABLE[$class][0], vulnerableId(VULNERABLE[$class][1], VULNERABLE[$class][2])]
        : ["App\\Models\\$class", vulnerableId($class === 'ServiceApplication' ? 'service_applications' : 'service_databases', $uuid)];
    foreach (['candidates', 'summary'] as $json) {
        isset($values[$json]) && $values[$json] = json_encode($values[$json]);
    }

    return DB::table('image_scans')->insertGetId(['uuid' => 'scan-'.substr(md5($owner.$image), 0, 8), 'server_id' => DB::table('servers')->where('name', 'Node 10')->value('id'), 'image_id' => 'sha256:'.hash('sha256', $image), 'resource_type' => $class,
        'resource_id' => $id, 'image_ref' => $image, 'status' => 'completed', 'summary' => json_encode(['eol_distro' => null, 'truncated' => false]), 'findings' => json_encode($findings), 'candidates' => json_encode(candidates([], 'no_better')),
        'grype_db_built_at' => vulnerabilityTime(30), 'scanned_at' => vulnerabilityTime(3), 'created_at' => vulnerabilityTime(3), 'updated_at' => vulnerabilityTime(3), ...$values]);
}

function vulnerableDeployment(array $values = []): int
{
    $app = DB::table('applications')->where('uuid', 'app-shop')->first();

    return DB::table('application_deployment_queues')->insertGetId(['application_id' => (string) $app->id, 'deployment_uuid' => 'deployment-'.(DB::table('application_deployment_queues')->max('id') + 1), 'status' => 'finished', 'commit' => str_repeat('ab12', 10),
        'server_id' => DB::table('standalone_dockers')->where('id', $app->destination_id)->value('server_id'), 'destination_id' => (string) $app->destination_id, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$values]);
}

function vulnerableApp(array $values): void
{
    DB::table('applications')->where('uuid', 'app-shop')->update($values);
}

/** A service with an update for two images, an image without a scan, an excluded image and an image from a variable. */
function vulnerableService(): void
{
    $service = vulnerableId('services', 'service-shop');
    $part = fn (string $table, string $name, string $image, array $more = []): bool => DB::table($table)->insert(['uuid' => "part-$name", 'name' => $name, 'service_id' => $service, 'image' => $image, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$more]);
    $part('service_applications', 'web', 'n8nio/n8n:2.10.1', ['human_name' => "Web 'n' <b>"]);
    $part('service_applications', 'runner', 'n8nio/runners:2.10.1');
    $part('service_applications', 'mirror', 'docker.io/n8nio/n8n:2.10.1');
    $part('service_applications', 'cron', 'busybox:1', ['exclude_from_status' => true]);
    $part('service_databases', 'db', 'postgres:${PG_VERSION:-17.2}');
    vulnerableScan('ServiceApplication:part-web', 'n8nio/n8n:2.10.1', [vulnerability('CVE-2026-1', ['kev' => true]), vulnerability('CVE-2026-2')], ['repo_digest' => 'sha256:'.str_repeat('d', 64), 'candidates' => candidates([candidate('n8nio/n8n:2.10.4', ['CVE-2026-1', 'cve-2026-2'], ['added' => 1]), candidate('n8nio/n8n:2.10.1', ['CVE-2026-2'], ['kind' => 'same_tag'])])]);
    vulnerableScan('ServiceApplication:part-runner', 'n8nio/runners:2.10.1', [vulnerability('CVE-2026-1', ['kev' => true]), vulnerability('CVE-2026-3', ['package' => 'zlib'])], ['candidates' => candidates([candidate('n8nio/runners:2.10.4', ['CVE-2026-1', 'CVE-2026-3'])])]);
    vulnerableScan('ServiceApplication:part-cron', 'busybox:1', [vulnerability('CVE-2026-9')]);
}

/** The stored scans of each case, by the type of the resource. */
function vulnerabilityCases(): array
{
    $base = fn (array $entries, string $status = 'ok', array $more = []): array => ['base' => ['image' => 'node:22.1-alpine', 'status' => $status, 'error' => null, 'attributable' => 2, 'attributable_ids' => ['CVE-2026-1', 'CVE-2026-2'], 'entries' => $entries, ...$more]];
    $image = fn (array $findings, array $values = [], string $ref = 'nginx:1.27.0', array $app = []): Closure => function () use ($findings, $values, $ref, $app): void {
        [$name, $tag] = explode(':', $ref) + [1 => null];
        vulnerableApp(['build_pack' => 'dockerimage', 'docker_registry_image_name' => $name, 'docker_registry_image_tag' => $tag, ...$app]);
        vulnerableScan('application', $ref, $findings, $values);
    };
    $built = fn (string $pack, array $findings, array $values = [], array $app = [], array $deployment = []): Closure => function () use ($pack, $findings, $values, $app, $deployment): void {
        // Without an image name, Go refuses to rebuild the application, because it runs on two servers.
        vulnerableApp(['build_pack' => $pack, 'docker_registry_image_name' => 'registry.example.com/shop', ...$app]);
        $id = vulnerableDeployment($deployment);
        vulnerableScan('application', 'registry.example.com/shop:'.($deployment['commit'] ?? str_repeat('ab12', 10)), $findings, ['builds_image' => true, 'deployment_queue_id' => $id, ...$values]);
    };
    $exploited = vulnerability('GHSA-aaaa-bbbb-cccc', ['kev' => true, 'severity' => 'critical', 'aliases' => ['CVE-2026-1', 'GHSA-aaaa-bbbb-cccc', 'ALAS-1', '<x>'], 'displayId' => 'CVE-2026-1', 'cvssScore' => 9.8]);
    $noFix = ['fixedIn' => null, 'fixState' => 'not-fixed'];
    $medium = vulnerability('CVE-2026-4', ['severity' => 'medium', 'epss' => 0.4, 'cvssScore' => 7.5, 'package' => 'curl']);
    $compose = fn (string $overrides = 'null', array $app = []): Closure => function () use ($overrides, $app, $exploited, $medium): void {
        $yaml = "services:\n  web:\n    image: nginx:1.27.0\n  api:\n    build: .\n  proxy:\n    image: \"traefik:\${TRAEFIK:-v3.1}\"\n  worker:\n    image: redis:7.2\n  again:\n    image: redis:7.2\n";
        vulnerableApp(['build_pack' => 'dockercompose', 'docker_compose_raw' => $yaml, 'docker_compose' => null, 'docker_compose_image_overrides' => $overrides, 'compose_parsing_version' => '5', ...$app]);
        $id = vulnerableDeployment();
        vulnerableScan('application', 'nginx:1.27.0', [$exploited, vulnerability('CVE-2026-2')], ['deployment_queue_id' => $id, 'candidates' => candidates([candidate('nginx:1.27.4', ['CVE-2026-1'])])]);
        vulnerableScan('application', 'app-shop_api:abc', [vulnerability('CVE-2026-7', ['type' => 'npm', 'package' => 'lodash', 'version' => '3.1.0', 'fixedIn' => '4.17.21']), $medium], ['deployment_queue_id' => $id, 'builds_image' => true]);
        vulnerableScan('application', 'other:1', [], ['deployment_queue_id' => $id, 'status' => 'failed', 'summary' => null, 'findings' => null, 'candidates' => null]);
    };

    return [
        'update now' => ['application', $image([$exploited, vulnerability('CVE-2026-2'), $medium, vulnerability('CVE-2026-3', [...$noFix, 'kev' => true]), vulnerability('CVE-2026-5', ['severity' => 'Weird']), vulnerability('CVE-2026-6', [...$noFix, 'severity' => 'low', 'cvssScore' => null, 'epss' => null])],
            ['candidates' => candidates([candidate('nginx:1.27.4', ['CVE-2026-1', 'CVE-2026-2'], ['added' => 3]), candidate('nginx:1.27.0', ['CVE-2026-4', 'CVE-2026-1'], ['kind' => 'same_tag'])])])],
        'update available' => ['application', $image([vulnerability('CVE-2026-2'), vulnerability('CVE-2026-8', ['severity' => 'critical', 'cvssScore' => 9.0]), $medium, vulnerability('CVE-2026-10'), vulnerability('CVE-2026-11')],
            ['candidates' => candidates([candidate('nginx:1.28.1', ['CVE-2026-2', 'CVE-2026-8', 'CVE-2026-4', 'CVE-2026-10', 'CVE-2026-11'])])])],
        'one serious problem' => ['application', $image([vulnerability('CVE-2026-2')], ['candidates' => candidates([candidate('nginx:1.27.4', ['CVE-2026-2'])])])],
        'critical problems only' => ['application', $image([vulnerability('CVE-2026-8', ['severity' => 'critical']), vulnerability('CVE-2026-9', ['severity' => 'critical'])], ['candidates' => candidates([candidate('nginx:1.27.0', ['CVE-2026-8', 'CVE-2026-9'], ['kind' => 'same_tag'])])])],
        'end of life' => ['application', $image([$exploited], ['summary' => ['eol_distro' => ['name' => 'debian', 'version' => '9']], 'candidates' => candidates([candidate('nginx:1.27.4', ['CVE-2026-1'])])])],
        'end of life without an update' => ['application', $image([], ['summary' => ['eol_distro' => ['name' => 'debian', 'version' => '9']]])],
        'no fix' => ['application', $image([[...$exploited, ...$noFix], vulnerability('CVE-2026-3', [...$noFix, 'kev' => true, 'package' => 'zlib'])],
            ['candidates' => candidates([candidate('nginx:1.27.0', [], ['kind' => 'same_tag', 'better' => false]), candidate('nginx:1.27.4', [], ['better' => false]), candidate('nginx:2.0.0', ['CVE-2026-1'], ['kind' => 'major', 'better' => false, 'fixes_problems' => true])], 'no_better')])],
        'a fix that no image has' => ['application', $image([$exploited], ['candidates' => candidates([], 'no_better')])],
        'some fixes that no image has' => ['application', $image([$exploited, vulnerability('CVE-2026-3', [...$noFix, 'kev' => true])], ['candidates' => candidates([candidate('nginx:2.0.0', [], ['kind' => 'major', 'better' => false, 'fixes_problems' => false])], 'no_better')], 'ghcr.io/acme/tool:latest')],
        'no problems' => ['application', $image([])],
        'old check' => ['application', $image([vulnerability('CVE-2026-2')], ['scanned_at' => vulnerabilityTime(24 * 12), 'grype_db_built_at' => vulnerabilityTime(24 * 12)])],
        'old database' => ['application', $image([], ['grype_db_built_at' => vulnerabilityTime(24 * 9)])],
        'truncated' => ['application', $image([], ['summary' => ['truncated' => true]])],
        'login needed' => ['application', $image([vulnerability('CVE-2026-2')], ['candidates' => candidates([], 'auth_required')], 'ghcr.io/acme/tool:1.0')],
        'daily limit' => ['application', $image([$exploited], ['candidates' => candidates([], 'failed', ['error' => 'daily_limit'])])],
        'unchecked versions' => ['application', $image([vulnerability('CVE-2026-2')], ['candidates' => null])],
        'checking versions' => ['application', function () use ($image): void {
            $image([vulnerability('CVE-2026-2')], ['candidates' => null])();
            Cache::put('image-scan:version-check-queued:'.DB::table('image_scans')->max('id'), true, 900);
        }],
        'another image' => ['application', $image([], [], 'nginx:1.27.0', ['docker_registry_image_tag' => '1.28'])],
        'dockerfile' => ['application', $built('dockerfile', [$exploited, vulnerability('CVE-2026-2'), vulnerability('CVE-2026-5', ['package' => 'zlib1g']), vulnerability('CVE-2026-7', ['type' => 'npm', 'package' => 'lodash', 'version' => '3.1.0', 'fixedIn' => 'v4.17.21']), vulnerability('CVE-2026-8', ['type' => 'npm', 'package' => 'express', 'fixedIn' => '3.0.9'])],
            ['base_image_ref' => 'node:22.1-alpine', 'candidates' => $base([candidate('node:22.4-alpine', ['CVE-2026-1', 'CVE-2026-2'])])])],
        'dockerfile rebuild' => ['application', $built('dockerfile', [vulnerability('CVE-2026-5', ['package' => 'zlib1g'])], ['base_image_ref' => 'node:22.1-alpine', 'candidates' => $base([], 'no_better')])],
        'dockerfile of an unknown commit' => ['application', $built('dockerfile', [vulnerability('CVE-2026-5')], ['candidates' => null], [], ['commit' => 'HEAD'])],
        'dockerfile with a base that needs a login' => ['application', $built('dockerfile', [vulnerability('CVE-2026-2')], ['base_image_ref' => 'node:22.1-alpine', 'candidates' => $base([], 'auth_required')])],
        'builder' => ['application', $built('railpack', [$exploited], ['candidates' => null])],
        'package upgrades' => ['application', $built('nixpacks', array_map(fn (int $i): array => vulnerability("CVE-2026-$i", ['type' => 'npm', 'package' => "p$i", 'version' => "$i", 'fixedIn' => '9.1']), range(1, 9)), ['candidates' => null])],
        'compose' => ['application', $compose()],
        'compose with overrides' => ['application', $compose('{"web":{"from":"nginx:1.27.0","to":"nginx:1.27.1"},"worker":{"from":"redis:7.0","to":"redis:7.4"}}')],
        'old compose' => ['application', $compose('null', ['compose_parsing_version' => '2'])],
        'database' => ['database', function () use ($exploited): void {
            DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->update(['image' => 'postgres:16.1-alpine']);
            vulnerableScan('database', 'postgres:16.1-alpine', [$exploited, vulnerability('CVE-2026-2')], ['candidates' => candidates([candidate('postgres:16.9-alpine', ['CVE-2026-1', 'CVE-2026-2']), candidate('postgres:16.1-alpine', ['CVE-2026-2'], ['kind' => 'same_tag'])])]);
        }],
        'newer build of a database' => ['database', function () use ($exploited): void {
            DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->update(['image' => 'postgres:16']);
            vulnerableScan('database', 'postgres:16', [$exploited], ['candidates' => candidates([candidate('postgres:16', ['CVE-2026-1'], ['kind' => 'same_tag'])])]);
        }],
        'service' => ['service', vulnerableService(...)],
        'service without scans' => ['service', function (): void {
            vulnerableService();
            DB::table('image_scans')->delete();
        }],
        'no scan' => ['application', fn () => null],
        'server off' => ['application', fn () => DB::table('server_settings')->update(['is_image_scan_enabled' => false])],
        'application off' => ['application', fn () => DB::table('application_settings')->update(['is_image_scan_enabled' => false])],
    ];
}

/** Seeds a case and gives the path of the endpoints. */
function vulnerabilities(string $case): string
{
    DB::table('server_settings')->update(['is_image_scan_enabled' => true, 'is_reachable' => true, 'is_usable' => true]);
    [$type, $seed] = vulnerabilityCases()[$case];
    $seed();

    return "/image-scan/$type/".VULNERABLE[$type][2];
}

describe('resource vulnerabilities', function () {
    it('are the same', function (string $case) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($case) {
            $path = vulnerabilities($case);
            $browser->login();
            serverOpsPost($browser, "$path/vulnerabilities", method: 'GET');
            serverOpsPost($browser, "$path/vulnerabilities?view=cve&fixState=no_fix", method: 'GET');
        });
    })->with(array_keys(vulnerabilityCases()));

    it('are the same for each access', function (string $user, string $case) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $case) {
            $path = vulnerabilities($case);
            $user === 'guest' || $browser->login($user);
            foreach (['', '/export?format=ids'] as $page) {
                serverOpsPost($browser, "$path/vulnerabilities$page", method: 'GET');
            }
            serverOpsPost($browser, "$path/packages", method: 'GET');
            foreach (['scan' => [], 'rebuild' => [], 'remove-override' => ['service' => 'web'], 'ignore' => ['target' => 'CVE-2026-2', 'kind' => 'vulnerability', 'scope' => 'team', 'expires' => '30', 'reason' => 'x', 'owner' => 'part-web']] as $action => $body) {
                serverOpsPost($browser, "$path/vulnerabilities/$action", $body);
            }
        });
    })->with(['guest', 'member', 'granted', 'guarded', 'root'])->with(['dockerfile', 'database', 'service']);

    it('have filters, pages and exports', function (string $query, string $case = 'update now') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($query, $case) {
            $path = vulnerabilities($case);
            DB::table('image_scan_ignores')->insert(['uuid' => 'ignore-1', 'team_id' => DB::table('servers')->where('name', 'Node 10')->value('team_id'), 'vulnerability_id' => 'CVE-2026-2', 'reason' => "Not | used\nhere", 'expires_at' => '2126-05-06 23:59:59', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            DB::table('image_scan_ignores')->insert(['uuid' => 'ignore-2', 'team_id' => DB::table('servers')->where('name', 'Node 10')->value('team_id'), 'package' => 'curl', 'reason' => '=1+1', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            $browser->login();
            serverOpsPost($browser, "$path/vulnerabilities?$query", method: 'GET');
            foreach (['ids', 'markdown'] as $format) {
                serverOpsPost($browser, "$path/vulnerabilities/export?format=$format&$query", method: 'GET');
            }
            foreach (['csv', 'json', 'xml'] as $format) {
                $reply = $browser->send('GET', "$path/vulnerabilities/export?format=$format&$query", null, ['Accept' => 'application/json']);
                $browser->log[] = [$format => $reply->status === 200 ? preg_replace('/"exported_at": "[^"]+"/', '', $reply->body) : json_decode($reply->body, true), 'type' => $reply->header('Content-Type'), 'name' => $reply->header('Content-Disposition')];
            }
        });
    })->with([[''], ['showIgnored=1'], ['showIgnored=true'], ['severities[]=critical&severities[]=high&severities[]=x'], ['severities[]=unknown&view=cve'], ['images[]=nginx:1.27.0'], ['images[]=x&images[]=x'], ['search=OPENSSL'], ['search=%20cve-2026-4%20'],
        ['view=x&fixState=x'], ['view=cve&perPage=2&page=2'], ['view=cve&perPage=0&page=99'], ['perPage=1000&page=-1'], ['perPage=x&page=y'], ['severities=x&images=y'], ['severities[]=&images[]='.str_repeat('a', 2049)], ['search='.str_repeat('a', 256)], ['fixState[]=x&view[]=x'], ['showIgnored=x'],
        ['', 'compose'], ['showIgnored=1', 'compose'], ['images[]=nginx:1.27.0', 'compose'], ['view=cve', 'service'], ['', 'server off']]);

    it('show the progress and the errors', function (string $user, array $progress, array $errors) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $progress, $errors) {
            $path = vulnerabilities('service');
            $key = fn (string $name): string => $name === 'db' ? 'App\Models\ServiceDatabase:'.vulnerableId('service_databases', 'part-db') : 'App\Models\ServiceApplication:'.vulnerableId('service_applications', "part-$name");
            foreach ($progress as $part => $stage) {
                Cache::put('image-scan:progress:'.$key($part), ['run_id' => 'x', 'stage' => $stage, 'started_at' => '2026-01-01T00:00:00+00:00'], 900);
            }
            foreach ($errors as $part => [$code, $context]) {
                Cache::put('image-scan:last-error:'.$key($part), ['code' => $code, 'context' => $context, 'at' => '2026-01-01T00:00:00+00:00'], 900);
            }
            $browser->login($user);
            serverOpsPost($browser, "$path/vulnerabilities", method: 'GET');
            serverOpsPost($browser, "$path/vulnerabilities/scan");
        });
    })->with([
        ['owner', ['web' => 'queued'], []], ['owner', ['db' => 'sbom', 'runner' => 'vulnerabilities'], []], ['owner', ['web' => 'other'], ['web' => ['unknown', []]]],
        ['owner', [], ['web' => ['disk_space', ['server' => 'Node <10>', 'n' => 3, 'detail' => 'No space']], 'runner' => ['timeout', ['server' => 'Node', 'step' => 'grype']], 'db' => ['nonsense', []]]],
        ['member', [], ['web' => ['disk_space', ['detail' => 'No space']], 'runner' => ['disk_space', ['detail' => 'No space']]]],
    ]);

    it('list the packages', function (string $query, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($query, $user) {
            $path = vulnerabilities('service');
            $server = DB::table('servers')->where('name', 'Node 10')->value('id');
            foreach (['part-web' => [['name' => 'openssl', 'version' => '3.0', 'type' => 'deb', 'licenses' => ['MIT', 'X <b>'], 'purl' => 'pkg:deb/openssl@3.0'], 'text', ['name' => 'busybox', 'version' => 1.5, 'licenses' => 'GPL'], ['x'], ['name' => '10', 'type' => 'npm'], ['name' => '9', 'type' => 'npm', 'version' => '1']],
                'part-runner' => [['name' => 'openssl', 'version' => '10.0', 'type' => 'apk'], ['name' => 'Zlib', 'version' => '1', 'type' => '0']]] as $part => $packages) {
                $sbom = DB::table('image_sboms')->insertGetId(['server_id' => $server, 'image_id' => $part, 'platform' => 'linux/amd64', 'packages' => json_encode($packages), 'packages_truncated' => $part === 'part-runner', 'last_used_at' => '2026-01-01']);
                DB::table('image_scans')->where('resource_id', vulnerableId('service_applications', $part))->update(['image_sbom_id' => $sbom]);
            }
            $browser->login($user);
            serverOpsPost($browser, "$path/packages?$query", method: 'GET');
        });
    })->with([[''], ['', 'member'], ['search=OPEN'], ['search=pkg:'], ['types[]=npm&types[]=deb'], ['types[]=x'], ['images[]=n8nio/n8n:2.10.1&images[]=x'], ['images[]=x'], ['perPage=2&page=2'], ['perPage=0&page=0'], ['perPage=x'], ['types=x'], ['search='.str_repeat('a', 256)]]);

    it('start a scan', function (string $case, ?Closure $change = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($case, $change) {
            $path = vulnerabilities($case);
            $change !== null && $change();
            $browser->login();
            serverOpsPost($browser, "$path/vulnerabilities/scan");
            serverOpsPost($browser, "$path/vulnerabilities", method: 'GET');
            serverOpsPost($browser, "$path/vulnerabilities/scan");
            foreach (['applications' => ['Application', 'app-shop'], 'standalone_postgresqls' => ['StandalonePostgresql', 'postgres-shop'], 'service_applications' => ['ServiceApplication', 'part-web']] as $table => [$class, $uuid]) {
                $id = DB::table($table)->where('uuid', $uuid)->value('id');
                $progress = $id === null ? null : Cache::get("image-scan:progress:App\\Models\\$class:$id");
                $progress && $progress['started_at'] = is_string($progress['started_at']);
                $browser->log[] = ['progress' => $progress];
            }
            Cache::flush();
        });
    })->with([['update now'], ['dockerfile'], ['compose'], ['database'], ['service'], ['no scan'], ['server off'], ['application off'],
        ['no scan', fn () => vulnerableApp(['build_pack' => 'dockerfile', 'dockerfile' => 'FROM nginx'])], ['update now', fn () => vulnerableApp(['docker_registry_image_tag' => 'sha256-'.str_repeat('a', 64)])], ['update now', fn () => vulnerableApp(['docker_registry_image_name' => 'Bad Name!'])],
        ['database', fn () => DB::table('servers')->update(['server_metadata' => '{"transfer":{"status":"transferred"}}'])]]);

    it('are ignored', function (array $body, string $case = 'update now') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($body, $case) {
            $path = vulnerabilities($case);
            $browser->login();
            $browser->random(['uuid']);
            serverOpsPost($browser, "$path/vulnerabilities/ignore", ['target' => 'CVE-2026-2', 'kind' => 'vulnerability', 'scope' => 'resource', 'expires' => 'never', 'reason' => ' Not used ', ...$body]);
            $ignore = DB::table('image_scan_ignores')->where('uuid', 'not like', 'ignore-%')->latest('id')->first();
            $browser->log[] = $ignore === null ? [] : ['days' => $ignore->expires_at === null ? null : (int) round(now()->diffInDays($ignore->expires_at)), 'by' => $ignore->created_by, 'reason' => $ignore->reason, 'package' => $ignore->package, 'id' => $ignore->vulnerability_id, 'type' => $ignore->resource_type];
            serverOpsPost($browser, "$path/vulnerabilities?showIgnored=1", method: 'GET');
        });
    })->with([[[]], [['target' => 'cve-2026-1', 'expires' => '90']], [['target' => 'CVE-2026-1']], [['kind' => 'package', 'target' => "open\u{7}ssl", 'expires' => '30']], [['kind' => 'package', 'target' => 'openssl']], [['kind' => 'package', 'target' => 'OpenSSL', 'expires' => '30']], [['scope' => 'team']],
        [['target' => 'CVE-1']], [['target' => 'a b']], [['kind' => 'x']], [['scope' => 'x', 'expires' => '1']], [['reason' => '']], [['reason' => null]], [['reason' => str_repeat('a', 501)]], [['target' => '', 'kind' => '', 'scope' => '', 'expires' => '']], [['kind' => 'package', 'target' => str_repeat('a', 215)]],
        [['owner' => 'part-web'], 'service'], [['owner' => 'part-runner', 'target' => 'CVE-2026-3'], 'service'], [['owner' => 'part-runner'], 'service'], [['owner' => 'x'], 'service'], [[], 'service'], [['scope' => 'team', 'owner' => 'part-web'], 'service'], [[], 'database'], [['target' => ['x']]]]);

    it('rebuild the running commit', function (string $case, ?Closure $change = null, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($case, $change, $user) {
            $path = vulnerabilities($case);
            $change !== null && $change();
            $browser->login($user);
            $browser->random(['deployment_uuid']);
            serverOpsPost($browser, "$path/vulnerabilities/rebuild");
        });
    })->with([['dockerfile'], ['compose'], ['update now'], ['database'], ['dockerfile of an unknown commit'], ['dockerfile', fn () => DB::table('application_deployment_queues')->update(['server_id' => 999])],
        ['dockerfile', fn () => DB::table('servers')->update(['server_metadata' => '{"transfer":{"status":"transferred"}}'])], ['dockerfile', fn () => vulnerableDeployment(['status' => 'queued', 'force_rebuild' => true])],
        ['dockerfile', fn () => DB::table('application_deployment_queues')->update(['git_type' => 'github', 'only_this_server' => true, 'docker_registry_image_tag' => 'v1', 'destination_id' => null])]]);

    it('remove an image override', function (string $case, mixed $service, string $overrides = '{"web":{"from":"nginx:1.27.0","to":"nginx:1.27.1"},"worker":{"from":"redis:7.0","to":"redis:7.4"}}') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($case, $service, $overrides) {
            $path = vulnerabilities($case);
            vulnerableApp(['docker_compose_image_overrides' => $overrides]);
            $browser->login();
            serverOpsPost($browser, "$path/vulnerabilities/remove-override", ['service' => $service]);
            serverOpsPost($browser, "$path/vulnerabilities", method: 'GET');
        });
    })->with([['compose', 'web'], ['compose', 'web', '{"web":{"from":"nginx:1.27.0","to":"nginx:1.27.1"}}'], ['compose', 'x'], ['compose', ''], ['compose', ['web']], ['compose', 'web', 'null'], ['update now', 'web'], ['database', 'web']]);

    it('update an image', function (string $case, array $body, ?Closure $change = null, string $user = 'owner', string $action = 'update-image') {
        if ($case === 'old compose' && getenv('LARAVEL_GO_COMPOSE_VERSION') > 2) {
            test()->markTestSkipped('Only the versions 1 and 2 refuse a new image, and this run gives each application a later version.');
        }
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($case, $body, $change, $user, $action) {
            $path = vulnerabilities($case);
            $change !== null && $change();
            $browser->login($user);
            $browser->random(['deployment_uuid']);
            if (($body['actionKey'] ?? null) === 'offered') {
                $rows = $browser->send('GET', "$path/vulnerabilities", null, ['Accept' => 'application/json'])->body;
                $body['actionKey'] = preg_match('/"updateImages","args":\["([0-9a-f]+)"/', $rows, $match) === 1 ? $match[1] : 'none';
            }
            serverOpsPost($browser, "$path/vulnerabilities/$action", $body);
            foreach (['applications' => 'app-shop', 'services' => 'service-shop'] as $table => $uuid) {
                $class = $table === 'services' ? 'Service' : 'Application';
                $browser->log[] = ["pins of $table" => Cache::pull("image-scan:start-pin:App\\Models\\$class:".vulnerableId($table, $uuid))];
            }
            $browser->log[] = DB::table('environment_variables')->orderBy('id')->get(['key', 'value', 'is_preview', 'resourceable_type'])
                ->map(fn (object $row): array => [...(array) $row, 'value' => $row->value === null ? null : decrypt($row->value, false)])->all();
            $browser->log[] = [DB::table('applications')->where('uuid', 'app-shop')->first(['docker_registry_image_tag', 'docker_compose_image_overrides']), DB::table('services')->where('uuid', 'service-shop')->value('docker_compose_raw'),
                DB::table('service_applications')->orderBy('id')->pluck('image', 'name')->all(), DB::table('application_deployment_queues')->orderBy('id')->get(['commit', 'status', 'force_rebuild', 'docker_registry_image_tag'])->all()];
        });
    })->with(function (): array {
        $service = fn (string $yaml = "services:\n  web:\n    image: n8nio/n8n:2.10.1\n    environment:\n      - A=b\n  runner:\n    image: 'n8nio/runners:2.10.1' # the runner\n  mirror:\n    image: docker.io/n8nio/n8n:2.10.1\n  cron:\n    image: busybox:1\n  db:\n    image: postgres:\${PG_VERSION:-17.2}\n", string $web = 'n8nio/n8n:2.10.1'): Closure => function () use ($yaml, $web): void {
            serverOpsKey();
            DB::table('services')->where('uuid', 'service-shop')->update(['docker_compose_raw' => $yaml, 'compose_parsing_version' => '5']);
            DB::table('service_applications')->where('uuid', 'part-web')->update(['image' => $web]);
            // PHP lists the parts without an order. An update moves the row to the end of the table.
            DB::statement('CLUSTER service_applications USING service_applications_pkey');
        };
        $variable = fn (array $values = []): Closure => function () use ($values): void {
            $yaml = "services:\n  web:\n    image: 'nginx:\${NGINX:-1.27.0}'\n  worker:\n    image: redis:7.2\n".($values['yaml'] ?? '');
            vulnerableApp(['docker_compose_raw' => $yaml]);
            isset($values['value']) && DB::table('environment_variables')->insert(['uuid' => 'variable-nginx', 'key' => 'NGINX', 'value' => encrypt($values['value']), 'resourceable_type' => 'App\Models\Application', 'resourceable_id' => vulnerableId('applications', 'app-shop'), 'is_preview' => false, 'is_shown_once' => $values['locked'] ?? false, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
        };
        $transferred = fn () => DB::table('servers')->update(['server_metadata' => '{"transfer":{"status":"transferred"}}']);
        $queued = fn () => vulnerableDeployment(['status' => 'queued', 'commit' => 'HEAD']);

        return [
            'newer version' => ['update now', ['candidateRef' => 'nginx:1.27.4']],
            'newer build' => ['update now', ['candidateRef' => 'nginx:1.27.0', 'ownerUuid' => 'x']],
            'newer build without a digest' => ['update now', ['candidateRef' => 'nginx:1.27.0'], fn () => DB::statement("UPDATE image_scans SET candidates=replace(candidates::text, '\"digest\"', '\"other\"')::json")],
            'another version' => ['update now', ['candidateRef' => 'nginx:9']],
            'no version' => ['update now', ['candidateRef' => '']],
            'a list' => ['update now', ['candidateRef' => ['nginx:1.27.4'], 'ownerUuid' => ['x']]],
            'scan off' => ['update now', ['candidateRef' => 'nginx:1.27.4'], fn () => DB::table('server_settings')->update(['is_image_scan_enabled' => false])],
            'queued already' => ['update now', ['candidateRef' => 'nginx:1.27.4'], $queued],
            'newer build, queued already' => ['update now', ['candidateRef' => 'nginx:1.27.0'], $queued],
            'transferred' => ['update now', ['candidateRef' => 'nginx:1.27.4'], $transferred],
            'member' => ['update now', ['candidateRef' => 'nginx:1.27.4'], null, 'member'],
            'granted' => ['update now', ['candidateRef' => 'nginx:1.27.4'], null, 'granted'],
            'guarded' => ['update now', ['candidateRef' => 'nginx:1.27.4'], null, 'guarded'],
            'root' => ['update now', ['candidateRef' => 'nginx:1.27.4'], null, 'root'],
            'dockerfile' => ['dockerfile', ['candidateRef' => 'node:22.4-alpine']],
            'compose' => ['compose', ['candidateRef' => 'nginx:1.27.4']],
            'compose, queued already' => ['compose', ['candidateRef' => 'nginx:1.27.4'], $queued],
            'compose with an override' => ['compose', ['candidateRef' => 'nginx:1.27.4'], fn () => vulnerableApp(['docker_compose_raw' => "services:\n  web:\n    image: nginx:1.26\n  worker:\n    image: redis:7.2\n", 'docker_compose_image_overrides' => '{"web":{"from":"nginx:1.26","to":"nginx:1.27.0"},"worker":{"from":"redis:7.0","to":"redis:7.4"}}'])],
            'compose with other overrides' => ['compose with overrides', ['candidateRef' => 'nginx:1.27.4']],
            'old compose' => ['old compose', ['candidateRef' => 'nginx:1.27.4']],
            'compose variable without a value' => ['compose', ['candidateRef' => 'nginx:1.27.4'], $variable()],
            'compose variable' => ['compose', ['candidateRef' => 'nginx:1.27.4'], $variable(['value' => '1.27.0'])],
            'compose variable, queued already' => ['compose', ['candidateRef' => 'nginx:1.27.4'], fn () => [$variable(['value' => '1.27.0'])(), $queued()]],
            'compose variable that is locked' => ['compose', ['candidateRef' => 'nginx:1.27.4'], $variable(['value' => '1.27.0', 'locked' => true])],
            'compose variable that a second image uses' => ['compose', ['candidateRef' => 'nginx:1.27.4'], $variable(['value' => '1.27.0', 'yaml' => "  other:\n    image: 'acme:\${NGINX}'\n"])],
            'compose variable that a label uses' => ['compose', ['candidateRef' => 'nginx:1.27.4'], $variable(['value' => '1.27.0', 'yaml' => "    labels:\n      a: 'x-\$NGINX'\n"])],
            'compose variable with a similar name' => ['compose', ['candidateRef' => 'nginx:1.27.4'], $variable(['value' => '1.27.0', 'yaml' => "    labels:\n      a: 'x-\$NGINX_TWO'\n"])],
            'service' => ['service', ['candidateRef' => 'n8nio/n8n:2.10.4', 'ownerUuid' => 'part-web'], $service()],
            'service with another compose image' => ['service', ['candidateRef' => 'n8nio/n8n:2.10.4', 'ownerUuid' => 'part-web'], $service("services:\n  web:\n    image: n8nio/n8n:2.9\n")],
            'service with an invalid compose file' => ['service', ['candidateRef' => 'n8nio/n8n:2.10.4', 'ownerUuid' => 'part-web'], $service('x')],
            'service, newer build' => ['service', ['candidateRef' => 'n8nio/n8n:2.10.1', 'ownerUuid' => 'part-web'], $service()],
            'service with a variable' => ['service', ['candidateRef' => 'n8nio/n8n:2.10.4', 'ownerUuid' => 'part-web'], $service("services:\n  web:\n    image: 'n8nio/n8n:\${N8N:-2.10.1}'\n  runner:\n    image: n8nio/runners:2.10.1\n", 'n8nio/n8n:${N8N:-2.10.1}')],
            'service without an owner' => ['service', ['candidateRef' => 'n8nio/n8n:2.10.4'], $service()],
            'service with another owner' => ['service', ['candidateRef' => 'n8nio/n8n:2.10.4', 'ownerUuid' => 'part-runner'], $service()],
            'merged' => ['service', ['actionKey' => 'offered'], $service(), 'owner', 'update-images'],
            'merged by a member' => ['service', ['actionKey' => 'offered'], $service(), 'member', 'update-images'],
            'merged with another key' => ['service', ['actionKey' => 'x'], $service(), 'owner', 'update-images'],
            'merged without a key' => ['service', [], $service(), 'owner', 'update-images'],
            'merged of an application' => ['update now', ['actionKey' => 'x'], null, 'owner', 'update-images'],
            'database, another version' => ['database', ['candidateRef' => 'postgres:9']],
        ];
    });
});
