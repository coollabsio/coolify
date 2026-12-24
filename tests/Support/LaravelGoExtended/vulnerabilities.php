<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ImageScan;
use App\Models\ImageScanIgnore;
use App\Models\ImageScanPolicy;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Services\ImageScan\SecurityStatus;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\DB;

return static function (object $f, Closure $get): void {
    $list = '/api/v1/vulnerabilities';
    $urls = [
        'application' => "/api/v1/applications/{$f->application->uuid}/vulnerabilities",
        'service' => "/api/v1/services/{$f->service->uuid}/vulnerabilities",
        'database' => "/api/v1/databases/{$f->database->uuid}/vulnerabilities",
    ];

    // Access. A scan result has no secrets, so a member with a read token can see it.
    foreach ([$list, ...array_values($urls)] as $url) {
        $get($url, 401, 'anonymous');
        $get($url, 403, 'deploy');
        foreach (['read', 'root', 'sensitive', 'member', 'project'] as $role) {
            $get($url, 200, $role);
        }
        foreach (['application', 'server', 'foreign'] as $role) {
            $get($url, $url === $list || ($role === 'application' && $url === $urls['application']) ? 200 : 404, $role);
        }
    }
    foreach ($urls as $type => $url) {
        $get($url, 404, 'foreign')->assertJsonPath('message', ucfirst($type).' not found.');
    }
    $get($urls['database'], 404, 'application');
    $get($list, 200, 'application')->assertJsonCount(1);
    $f->member->teams()->updateExistingPivot($f->team->id, ['access' => json_encode([
        ['scope' => 'resource', 'uuid' => $f->application->uuid, 'levels' => ['deploy']],
    ])]);
    foreach ([$list, ...array_values($urls)] as $url) {
        $get($url, 403, 'member');
    }
    $get("/api/v1/databases/{$f->application->uuid}/vulnerabilities", 404);

    // Invalid and unusual filters.
    foreach (['page=0', 'per_page=101', 'per_page=x', 'status=x', 'status[]=ok', 'status=ok&page=x'] as $query) {
        $get("$list?$query", 422);
    }
    foreach (['status=OK, ,no_fix,0', 'status=', 'page=&per_page=', 'per_page=100&page=2'] as $query) {
        $get("$list?$query", 200);
    }
    foreach (['page=0', 'per_page=201', 'per_page=x&page=1.5', 'page=99999999999999999999', 'state=x', 'state[]=fixed', 'severity=urgent', 'state=x&severity=x',
        'image='.str_repeat('a', 1001), 'search='.str_repeat('é', 201), 'image[]=a&per_page=0'] as $query) {
        $get("{$urls['application']}?$query", 422);
    }
    foreach (['per_page=200', 'severity=HIGH,%20low', 'state=0', 'search='.str_repeat('é', 200), 'page=46116860184273879'] as $query) {
        $get("{$urls['application']}?$query", 200);
    }

    // Scanning is off by default. Turn it on for the server, and then for the application.
    $f->server->settings()->update(['is_image_scan_enabled' => false]);
    $get($urls['application'], 200)->assertJsonPath('off_reason', 'server');
    $f->server->settings()->update(['is_image_scan_enabled' => true]);
    $f->application->settings()->update(['is_image_scan_enabled' => false]);
    $get($urls['application'], 200)->assertJsonPath('off_reason', 'application');
    $get($list, 200);
    $f->application->settings()->update(['is_image_scan_enabled' => true]);
    $get($list, 200);

    mt_srand(20261224);
    $pick = fn (array $values): mixed => $values[mt_rand(0, count($values) - 1)];
    $finding = fn (int $number): array => array_filter([
        'id' => $pick(['CVE-2026-'.(1000 + $number), 'GHSA-aaaa-'.$number, 'ELSA-'.$number]),
        'aliases' => $pick([[], ['cve-2026-'.(1000 + $number)], ['GHSA-bbbb-'.$number, 'CVE-2025-'.(1000 + $number)]]),
        'severity' => $pick(['critical', 'high', 'High', 'medium', 'low', 'negligible', null]),
        'package' => $package = $pick(['openssl', 'busybox', 'lodash', 'Ünï']),
        'version' => $pick(['1.2.3', 'v2.0', '1.1.1w-r0', '']),
        'type' => $pick(['apk', 'deb', 'npm', 'go-module', 'binary']),
        'fixedIn' => $pick([null, '', '1.2.10', 'v3.0.1', '1.1.1x-r1', '1.2.9-rc1', 'unknown']),
        'fixState' => $pick(['fixed', 'fixed', 'not-fixed', '']),
        'kev' => mt_rand(0, 5) === 0,
        'epss' => $pick([null, 0.02, 0.1, 0.9]),
        'risk' => $pick([null, 1.5, 7, 88.25]),
        'cvssScore' => $pick([null, 6.9, 7, '9.8', 'x']),
        'title' => $pick([null, 'A problem in '.$package, '- old change log entry', '[1.2] - Resolves: x', "summary: ünsafe\u{00A0}  parser [CVE-2026-1234] [CVE-2026-9999].", "Description:  \n x", '  [Orabug: 1]', "\u{0007}"]),
        'displayId' => $pick([null, 'CVE-2026-'.(1000 + $number), 'not an id']),
        'namespace' => $pick(['debian:distro:debian:12', 'nvd:cpe', 'github:language:go']),
    ], fn (mixed $value): bool => $value !== null);
    $ids = fn (array $findings): array => array_values(array_filter(array_map(fn (array $row): ?string => mt_rand(0, 2) === 0 ? strtoupper($row['id']) : ($row['aliases'][0] ?? null), $findings)));
    $candidates = function (string $ref, array $findings, ?string $base) use ($pick, $ids): ?array {
        $name = preg_replace('#[:@][^/]*$#', '', $ref);
        $tag = str_contains($ref, ':') ? substr($ref, strrpos($ref, ':') + 1) : 'latest';
        $entry = fn (string $kind, string $ref): array => ['kind' => $kind, 'ref' => $ref, 'better' => mt_rand(0, 4) > 0, 'eol' => mt_rand(0, 3) === 0, 'fixed_ids' => $ids($findings)];
        $entries = array_values(array_filter([
            mt_rand(0, 1) ? $entry('line', "$name:1.28.1") : null, mt_rand(0, 3) ? null : $entry('line', 'other/image:2'),
            mt_rand(0, 1) ? $entry('same_tag', "$name:$tag") : null, mt_rand(0, 3) ? null : $entry('major', "$name:3"),
        ]));
        $result = ['status' => $pick(['ok', 'no_better', 'cannot_compare', 'failed', 'auth_required', null]), 'error' => $pick([null, 'daily_limit', 'x']), 'entries' => $entries];
        if ($base !== null) {
            $result['base'] = [
                'status' => $pick(['ok', 'ok', 'failed']), 'image' => $pick([$base, $base, 'old:1']), 'attributable' => $pick([3, 3, null]), 'attributable_ids' => $ids($findings),
                'entries' => [$entry('major', 'node:24'), $entry('line', 'node:20.9')],
            ];
        }

        return $pick([$result, $result, $result, $entries, null]);
    };
    $scan = function (Model $owner, string $ref, array $attributes = [], int $count = 7) use ($f, $pick, $finding, $candidates): ImageScan {
        $findings = $count === 0 ? [] : array_map($finding, range(1, $count));
        $base = $attributes['base_image_ref'] ?? null;
        $at = $pick([now()->subHours(3), now()->subHours(30), now()->subDays(mt_rand(3, 6))->subHour()]);
        $scan = ImageScan::create($attributes + [
            'server_id' => $f->server->id, 'image_id' => 'sha256:'.hash('sha256', (string) mt_rand()), 'resource_type' => $owner->getMorphClass(), 'resource_id' => $owner->id,
            'image_ref' => $ref, 'status' => 'completed', 'findings' => $findings, 'candidates' => $candidates($ref, $findings, $base),
            'summary' => array_filter(['truncated' => mt_rand(0, 9) === 0, 'eol_distro' => mt_rand(0, 2) ? null : ['name' => 'alpine', 'version' => '3.12']]),
            'scanned_at' => $at, 'grype_db_built_at' => $pick([null, $at->copy()->subDay(), $at->copy()->subDays(6)]),
        ]);
        SecurityStatus::store($scan->fresh());
        $stored = $scan->fresh();
        $stored->setRelation('resource', $owner->fresh());
        SecurityStatus::store($stored);
        $stored->save();

        return $stored;
    };
    $statuses = [];
    $check = function (string $type) use ($get, $urls, $list, &$statuses): void {
        $response = $get($urls[$type], 200);
        $statuses[$response->json('security.status') ?? 'none'] = true;
        foreach ($response->json('security.actions') ?? [] as $action) {
            $statuses[$action['type']] = true;
        }
        $statuses += array_flip(array_filter([$response->json('security.check_reason')]));
        $get($list, 200);
    };
    $forget = fn (Model $owner) => ImageScan::where('resource_type', $owner->getMorphClass())->where('resource_id', $owner->id)->delete();
    $app = DB::table('applications')->where('id', $f->application->id);

    // Applications of each build pack.
    foreach (['nixpacks', 'dockerfile', 'dockerfile', 'dockerfile', 'dockerfile', 'dockerimage', 'dockerimage'] as $pack) {
        foreach (range(1, 8) as $round) {
            $forget($f->application);
            $app->update(['build_pack' => $pack, 'docker_registry_image_name' => $pack === 'dockerimage' ? 'nginx' : null, 'docker_registry_image_tag' => $pick([null, '1.27', '1.27', 'sha256-'.str_repeat('a', 64)])]);
            $f->application->refresh();
            $deployment = ApplicationDeploymentQueue::create([
                'application_id' => $f->application->id, 'deployment_uuid' => new_public_id(), 'server_id' => $f->server->id, 'pull_request_id' => 0,
                'status' => $pick(['finished', 'finished', 'failed']), 'commit' => $pick(['HEAD', 'abc123', 'abc', 'def456']), 'force_rebuild' => $round % 2 === 0,
            ]);
            $base = $pack === 'dockerfile' ? $pick(['node:20.1', 'node:20.1', null, 'node']) : null;
            $scan($f->application, 'nginx:1.27', ['builds_image' => true, 'base_image_ref' => $base], 9);
            $scan($f->application, $pick(['nginx:1.27', 'docker.io/library/nginx:1.27', 'ghcr.io/a/b:abc123', 'nginx']), ['builds_image' => mt_rand(0, 5) > 0, 'base_image_ref' => $base, 'deployment_queue_id' => $deployment->id], 9);
            $check('application');
        }
    }

    // The latest deployment wins. A preview and an unfinished scan do not count.
    $preview = ApplicationDeploymentQueue::create(['application_id' => $f->application->id, 'deployment_uuid' => new_public_id(), 'server_id' => $f->server->id, 'pull_request_id' => 4, 'status' => 'finished', 'commit' => 'x']);
    $scan($f->application, 'preview:1', ['deployment_queue_id' => $preview->id]);
    $scan($f->application, 'failed:1', ['status' => 'failed', 'error_code' => 'timeout']);
    $check('application');

    // A Compose application: more than one image, unchecked images, and the ways that an update can be blocked.
    $compose = "services:\n  web:\n    image: nginx:1.27\n  api:\n    image: registry.test/api:\${TAG:-3}\n  worker:\n    image: \${WORKER}\n  db:\n    image: Postgres:16\n  built:\n    build: .\n";
    $forget($f->application);
    $app->update(['build_pack' => 'dockercompose', 'docker_compose_raw' => $compose, 'docker_compose' => null, 'compose_parsing_version' => '5']);
    $f->application->refresh();
    $deployment = ApplicationDeploymentQueue::create(['application_id' => $f->application->id, 'deployment_uuid' => new_public_id(), 'server_id' => $f->server->id, 'pull_request_id' => 0, 'status' => 'finished', 'commit' => 'abc']);
    foreach (['nginx:1.27', 'registry.test/api:3', 'postgres:16'] as $ref) {
        $scan($f->application, $ref, ['deployment_queue_id' => $deployment->id, 'builds_image' => $ref === 'postgres:16']);
    }
    $check('application');
    $scan($f->application, 'worker:1', ['deployment_queue_id' => $deployment->id, 'status' => 'failed'], 0);
    $check('application');
    $f->application->environment_variables()->create(['key' => 'WORKER', 'value' => "worker:1\n"]);
    $f->application->environment_variables()->create(['key' => 'TAG', 'value' => '4']);
    $blocks = [
        [], ['docker_compose_raw' => "services: [\n"], ['docker_compose_raw' => "services:\n  web:\n    image: nginx:1.27\n  api:\n    image: registry.test/api:3\n", 'docker_compose' => $compose],
        ['docker_compose_raw' => "services:\n  web:\n    image: old\n", 'docker_compose_image_overrides' => '{"web":{"from":"old","to":"nginx:1.27"}}'],
        ['docker_compose_image_overrides' => '{"web":{"from":"other","to":"nginx:1.27"}}'], ['docker_compose_custom_build_command' => 'build'],
        ['docker_compose_custom_build_command' => null, 'docker_compose_custom_start_command' => 'start'], ['docker_compose_custom_start_command' => null, 'compose_parsing_version' => '2'],
        ['compose_parsing_version' => '5', 'docker_compose_raw' => $compose, 'docker_compose_image_overrides' => null],
    ];
    foreach ($blocks as $columns) {
        if ($columns !== []) {
            $app->update($columns);
        }
        foreach (range(1, 3) as $round) {
            ImageScan::where('deployment_queue_id', $deployment->id)->where('status', 'completed')->delete();
            foreach (['nginx:1.27', 'registry.test/api:3', 'registry.test/api:4', 'worker:1'] as $ref) {
                $scan($f->application, $ref, ['deployment_queue_id' => $deployment->id]);
            }
            $check('application');
        }
    }
    $f->application->settings()->update(['is_raw_compose_deployment_enabled' => true]);
    $check('application');

    // Databases.
    $redis = StandaloneRedis::forceCreate(array_intersect_key($f->database->getAttributes(), array_flip(['environment_id', 'destination_id', 'destination_type'])) + ['name' => '10', 'image' => 'redis:7']);
    foreach (range(1, 8) as $round) {
        foreach ([$f->database->fresh(), $redis] as $database) {
            $forget($database);
            $scan($database, $pick([$database->image, $database->image, 'postgres:9']));
        }
        $check('database');
    }
    $get("/api/v1/databases/{$redis->uuid}/vulnerabilities", 200);
    $forget($f->database);
    $scan($f->database->fresh(), $f->database->fresh()->image, ['summary' => [], 'candidates' => null, 'scanned_at' => now(), 'grype_db_built_at' => null], 0);
    $check('database');

    // Services: joined updates, excluded and unscanned parts, and an image from a variable.
    $parts = [
        ServiceApplication::create(['service_id' => $f->service->id, 'name' => 'web', 'image' => 'app/web:1.27', 'human_name' => 'Web UI']),
        ServiceApplication::create(['service_id' => $f->service->id, 'name' => 'worker', 'image' => 'app/worker:${VERSION:-1.27}']),
        ServiceDatabase::create(['service_id' => $f->service->id, 'name' => 'db', 'image' => 'app/db:1.27']),
        ServiceApplication::create(['service_id' => $f->service->id, 'name' => 'init', 'image' => 'app/init:1.27', 'exclude_from_status' => true]),
    ];
    $f->service->environment_variables()->create(['key' => 'VERSION', 'value' => '1.27']);
    foreach (range(1, 14) as $round) {
        if ($round === 8) {
            ServiceApplication::create(['service_id' => $f->service->id, 'name' => 'unscanned', 'image' => 'app/new:1']);
            ServiceApplication::create(['service_id' => $f->service->id, 'name' => 'no image', 'image' => '']);
        }
        foreach ($parts as $part) {
            $forget($part);
            $scan($part, str_replace('${VERSION:-1.27}', '1.27', $part->image));
        }
        $check('service');
    }

    // Without a destination, a service uses its own server.
    DB::table('services')->where('id', $f->service->id)->update(['destination_id' => null, 'destination_type' => null, 'server_id' => $f->server->id]);
    $get($urls['service'], 200)->assertJsonPath('off_reason', null);
    $get($list, 200);

    // Ignores and the medium setting of each level.
    $app->update(['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => '1.27']);
    $forget($f->application);
    $f->application->refresh();
    $row = fn (int $number, array $more = []): array => $more + ['id' => "CVE-2026-100$number", 'aliases' => ["GHSA-x-$number"], 'severity' => 'medium', 'package' => "package$number", 'version' => '1', 'type' => 'npm', 'fixedIn' => '2', 'fixState' => 'fixed', 'kev' => false];
    $result = ImageScan::create([
        'server_id' => $f->server->id, 'image_id' => 'sha256:x', 'resource_type' => $f->application->getMorphClass(), 'resource_id' => $f->application->id, 'image_ref' => 'nginx:1.27', 'builds_image' => true,
        'status' => 'completed', 'scanned_at' => now()->subHour(), 'summary' => [], 'candidates' => ['status' => 'no_better', 'entries' => []],
        'findings' => [$row(1), $row(2, ['severity' => 'high']), $row(3, ['severity' => 'critical', 'kev' => true]), $row(4, ['kev' => true]), $row(5, ['severity' => 'high'])],
    ]);
    $medium = fn (): int => $get($urls['application'], 200)->json('security.medium_count');
    // The exploited medium finding always counts.
    expect($medium())->toBe(1);
    // The last row belongs to another application and changes nothing.
    foreach ([[null, null, true, 2], [Team::class, $f->team->id, false, 1], [Server::class, $f->server->id, true, 2], [Application::class, $f->application->id, false, 1], [Application::class, $f->other->application->id, true, 1]] as [$type, $id, $value, $count]) {
        ImageScanPolicy::updateOrCreate(['scope_type' => $type, 'scope_id' => $id], ['count_medium' => $value]);
        expect($medium())->toBe($count);
    }
    $ignore = fn (array $data) => ImageScanIgnore::forceCreate($data + ['team_id' => $f->team->id, 'reason' => 'accepted']);
    $ignore(['vulnerability_id' => ' ghsa-X-2 ', 'expires_at' => now()->addDay()]);
    $ignore(['package' => 'package3', 'created_at' => now()->subDays(91)]);
    $ignore(['vulnerability_id' => 'CVE-2026-1004', 'package' => 'package4', 'resource_type' => Application::class, 'resource_id' => $f->application->id]);
    $ignore(['vulnerability_id' => 'CVE-2026-1005', 'expires_at' => now()->subDay()]);
    $ignore(['vulnerability_id' => 'CVE-2026-1005', 'package' => 'other']);
    $ignore(['vulnerability_id' => 'CVE-2026-1005', 'team_id' => $f->other->team->id]);
    $ignore(['vulnerability_id' => 'CVE-2026-1005', 'resource_type' => Service::class, 'resource_id' => $f->service->id]);
    $states = array_column($get($urls['application'], 200)->json('findings'), 'state', 'id');
    expect($states['CVE-2026-1002'])->toBe('ignored')->and($states['CVE-2026-1003'])->toBe('fixed')
        ->and($states['CVE-2026-1004'])->toBe('ignored')->and($states['CVE-2026-1005'])->toBe('fixed');

    // Filters and pages.
    foreach (['state=ignored', 'state=fixed,no_fix&severity=critical', 'severity=medium', 'image=nginx:1.27', 'image=nginx', 'search=GHSA-x-3', 'search=Package5%201', 'search=none', 'per_page=2', 'per_page=2&page=3', 'page=9'] as $query) {
        $get("{$urls['application']}?$query", 200);
    }
    foreach (['status=update_now', 'status=ok,not_checked', 'per_page=2', 'page=2&per_page=2', 'page=9'] as $query) {
        $get("$list?$query", 200);
    }

    // The age of a stale check in words.
    foreach (['3 days', '8 days', '20 days', '45 days', '70 days', '400 days', '900 days'] as $age) {
        $result->update(['scanned_at' => now()->sub($age)->subHour()]);
        $check('application');
    }
    $result->update(['scanned_at' => null]);
    $check('application');

    // The random fixtures reach every status, action and reason.
    $missing = array_diff([
        'update_now', 'update_available', 'no_fix', 'check_needed', 'ok', 'update_image', 'pull_latest', 'change_base', 'rebuild', 'upgrade_in_dockerfile', 'upgrade_package', 'rebuild_in_ci',
        'images_unchecked', 'truncated', 'stale', 'db_outdated', 'image_changed', 'versions_unchecked',
    ], array_keys($statuses));
    expect($missing)->toBe([], 'Not reached: '.implode(', ', $missing));
};
