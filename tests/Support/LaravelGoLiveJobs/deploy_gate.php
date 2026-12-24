<?php

use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Tests\Golden\Support\GoldenHarness;
use Tests\Support\LaravelGoDeployments;

/*
 * The image scan steps of a deployment: the gate, "Deploy anyway", and the scanned builds of a security update.
 * The test requires this file in its own scope, so nothing here can set a variable of the test.
 */
return (function (): array {
    extract(require __DIR__.'/../LaravelGoImageScans/fixtures.php');
    extract(require __DIR__.'/../LaravelGoImageScans/scanner.php');

    $uuid = 'livegateapp0000000000001';
    $deployment = 'livegatedeploy0000000001';
    $commit = '0123456789abcdef0123456789abcdef01234567';
    $server = [
        ['match' => 'docker version --format', 'stdout' => '27.0.1'],
        ['match' => 'docker buildx version', 'stdout' => 'available'],
        ['match' => 'echo $HOME', 'stdout' => '/root'],
        ['match' => 'git ls-remote', 'stdout' => "$commit\trefs/heads/main"],
        ['match' => "cat /artifacts/$deployment/Dockerfile", 'stdout' => "FROM node:22-alpine\nCOPY . .\nCMD [\"node\", \"server.js\"]"],
    ];
    $base = [
        'versions' => ['coolify' => '4.0.0-golden', 'helper' => '1.0.0-golden'],
        'server' => ['uuid' => 'livegateserver0000000001', 'name' => 'live-server', 'ip' => '10.0.0.1', 'user' => 'root'],
        'project' => ['uuid' => 'livegateproject000000001', 'name' => 'Live Project', 'environment' => 'production'],
        'deployment' => ['uuid' => $deployment],
    ];
    $nginx = ['uuid' => $uuid, 'name' => 'live-nginx', 'build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => 'alpine', 'ports_exposes' => '80', 'domains' => 'https://live.example.com'];
    $node = ['uuid' => $uuid, 'name' => 'live-node', 'build_pack' => 'dockerfile', 'git_repository' => 'https://github.com/coollabsio/coolify-examples', 'git_branch' => 'main', 'base_directory' => '/', 'dockerfile_location' => '/Dockerfile', 'ports_exposes' => '3000', 'domains' => 'https://live.example.com'];
    $file = "services:\n  web:\n    image: 'nginx:alpine'\n  cache:\n    image: 'redis:7.2'\n  copy:\n    image: 'docker.io/library/redis:7.2'\n";
    $stack = ['build_pack' => 'dockercompose', 'docker_compose_location' => '/docker-compose.yaml', 'domains' => null] + $node;
    $repository = fn (string $text): array => [['match' => 'git ls-tree -r HEAD', 'stdout' => $text], ['match' => '__COOLIFY_COMPOSE_SYMLINK__', 'stdout' => $text]];

    $mode = fn (string $mode = 'on', array $more = [], string $scope = 'Team'): Closure => fn () => $policy($scope, match ($scope) {
        'Team' => Team::firstOrFail()->id, 'Server' => Server::firstOrFail()->id, default => Application::firstOrFail()->id,
    }, ['gate_mode' => $mode, ...$more]);
    $keys = ['image-scan:last-error:App\Models\Application:1', 'image-scan:progress:App\Models\Application:1', 'image-scan:version-check-queued:1', 'image-scan:version-check-queued:2', 'image-scan:gate-waiting:1'];
    $case = fn (array $application, array $ssh, Closure|array $seeds = [], array $more = []): array => Arr::except($more, ['fixture', 'change']) + [
        'job' => ApplicationDeploymentJob::class,
        'args' => ['application_deployment_queue_id' => 1],
        'seed' => function () use ($application, $seeds, $more, $base) {
            $row = ApplicationDeploymentQueue::findOrFail(GoldenHarness::seedDeployment(['application' => $application] + ($more['fixture'] ?? []) + $base));
            DB::table('server_settings')->update(['is_image_scan_enabled' => true]);
            DB::table('application_settings')->update(['is_image_scan_enabled' => true]);
            foreach (is_array($seeds) ? $seeds : [$seeds] as $seed) {
                $seed($row, Application::firstOrFail());
            }
        },
        'before' => function () use ($more) {
            ApplicationDeploymentJob::$batch_counter = 0;
            config(['constants.coolify.version' => '4.0.0-golden']);
            ($more['change'] ?? fn () => null)();
        },
        'ssh' => [...$ssh, ...$server],
        'cache' => $keys,
        'outcome' => 'done',
        'normalize' => fn (array $result): array => $runIds(LaravelGoDeployments::normalize($result)),
    ];
    $failed = ['outcome' => 'failed'];

    $id = $image('new');
    // What the gate reads before the scan, and what the scan reads.
    $local = fn (string $id, string $digests = '', string $ref = ''): array => ['match' => "docker image inspect --format '{{.Id}} {{range .RepoDigests}}{{.}} {{end}}' '$ref", 'stdout' => "$id $digests"];
    $nginxDigest = 'nginx@sha256:'.str_repeat('1', 64);
    $scanned = fn (string $report, string $id): array => [['match' => 'coolify-scan-exit inspect', 'stdout' => $ssh['inspect']($id, null)], $ssh['status'](), $ssh['free'](), $ssh['save'](), $ssh['packages'](), $ssh['grype']($report)];
    $new = fn (string $report): array => [$local($id, "other@sha256:1 $nginxDigest"), ...$scanned($report, $id)];
    $kev = fn (string $name, array $more = []): string => $row($name, ['kev' => true, 'sev' => 'Critical', 'cvss' => [['source' => 'nvd', 'version' => '3.1', 'score' => 9.8]], ...$more]);
    $two = $kev('CVE-2025-1')."\n".$row('CVE-2025-2');

    $log = fn (array $result): string => json_encode($result, JSON_UNESCAPED_SLASHES);
    $stored = function (array $result): array {
        $gate = $result['rows']['application_deployment_queues']['changed'][1]['scan_gate_result'][1] ?? [];

        return is_array($gate) ? $gate : json_decode($gate, true);
    };
    $passes = fn (string ...$texts): array => ['check' => fn (array $result) => expect($stored($result)['blocked'] ?? false)->toBeFalse()->and($log($result))->toContain('New container started', ...$texts)];
    $blocks = fn (string ...$texts): array => ['check' => fn (array $result) => expect($stored($result)['blocked'])->toBeTrue()->and($log($result))->toContain('Deploy blocked', ...$texts)->not->toContain('up --build -d')] + $failed;
    // An earlier deployment, with the scan of its image.
    $earlier = fn (int $id, array $findings = [], array $row = [], array $more = []): Closure => function (ApplicationDeploymentQueue $current) use ($scan, $id, $findings, $row, $more, $image) {
        $current->replicate()->forceFill(['id' => $id, 'deployment_uuid' => "livegateold00000000000$id", 'commit' => 'fedcba9876543210fedcba9876543210fedcba98', 'status' => 'finished', 'finished_at' => now(), ...$row])->save();
        if ($more !== ['no scan']) {
            $scan('Application', 1, 'nginx:alpine', $findings, ['id' => $id, 'uuid' => "scan-$id", 'deployment_queue_id' => $id, 'image_id' => $image("old-$id"), ...$more]);
        }
    };
    $bypassed = function (ApplicationDeploymentQueue $row) {
        User::factory()->create(['id' => 50, 'name' => 'Ada Admin', 'email' => 'ada@example.com']);
        $row->forceFill(['scan_gate_bypassed_by' => 50])->save();
    };
    $scansOff = fn () => DB::table('server_settings')->update(['is_image_scan_enabled' => false]);
    $pins = ['docker.io/library/nginx:alpine' => ['ref' => 'nginx:alpine', 'pull' => 'docker.io/library/nginx@sha256:'.str_repeat('2', 64)]];
    $pinKey = 'image-scan:start-pin:App\Models\Application:1';
    $taken = fn (array $pins): string => "$pinKey:taken:1:".md5(serialize($pins));

    return ['seed' => fn () => null, 'cases' => [
        'starts an image without problems' => $case($nginx, $new(''), $mode(), $passes('Image scan: passed.', "Image scan: the deployment starts $nginxDigest.")),
        'starts an image without a rule' => $case($nginx, $new($two), $mode('off'), ['check' => fn (array $result) => expect($log($result))->not->toContain('to scan it before the start')->toContain('ScanResourceImagesJob')]),
        'starts an image when the application turned its scan off' => $case($nginx, $new($two), [$mode(), fn () => DB::table('application_settings')->update(['is_image_scan_enabled' => false])], ['check' => fn (array $result) => expect($log($result))->not->toContain('to scan it before the start')]),
        'uses the rule of the application first' => $case($nginx, $new($two), [$mode(), $mode('strict', scope: 'Server'), $mode('off', scope: 'Application'), fn () => $policy(null, null, ['gate_mode' => 'on'])], ['check' => fn (array $result) => expect($log($result))->not->toContain('to scan it before the start')]),
        'uses the rule of the instance' => $case($nginx, $new($two), fn () => $policy(null, null, ['gate_mode' => 'on']), $blocks()),
        'blocks a problem that attackers use' => $case($nginx, $new($two), $mode(), $blocks('CVE-2025-1  9.8 Critical  openssl 3.0.1  used by attackers')),
        'blocks many problems' => $case($nginx, $new(implode("\n", array_map(fn (int $n): string => $kev("CVE-2025-$n", ['cvss' => $n % 2 ? [] : [['source' => 'nvd', 'version' => '3.1', 'score' => $n]], 'kev' => $n > 3, 'epss' => 0.99]), range(1, 8)))), $mode(), $blocks('7 security problems', 'and 2 more')),
        'ignores a suppressed problem' => $case($nginx, $new($two), [$mode(), fn () => $ignore(['team_id' => Team::firstOrFail()->id, 'vulnerability_id' => 'CVE-2025-1', 'resource_type' => 'App\Models\Application', 'resource_id' => 1, 'created_at' => '2026-03-02 00:00:00'])], $passes()),
        'tells about a problem that the running image has too' => $case($nginx, $new($two), [$mode(), $earlier(10, [$exploited('GHSA-1', ['aliases' => ['cve-2025-1']])])], $passes('Already in the running image: a security problem that attackers are using.')),
        'blocks a problem that the running image does not have' => $case($nginx, $new($two), [$mode(), $earlier(10, [$exploited('CVE-2025-9')]), $earlier(11, [$exploited('CVE-2025-1')], ['status' => 'failed']), $earlier(12, [$exploited('CVE-2025-1')], ['pull_request_id' => 3])], $blocks()),
        'compares with the scan of an older deployment' => $case($nginx, $new($two), [$mode(), $earlier(10, more: ['no scan']), $earlier(11, [$exploited('CVE-2025-1')], ['status' => 'failed'])], $passes('Already in the running image')),
        'becomes the baseline without an earlier scan' => $case($nginx, $new($two), [$mode(), $earlier(10, more: ['no scan'])], $passes('This deploy becomes the baseline.', 'This image has a security problem that attackers are using.')),
        'blocks an image again that it blocked before' => $case($nginx, $new($two), [$mode(), $earlier(10, more: ['no scan']), $earlier(11, row: ['status' => 'failed', 'scan_gate_result' => ['blocked' => true, 'image_id' => $id]], more: ['no scan'])], $blocks()),
        'blocks an image again with the scan of a blocked deployment' => $case($nginx, $new($two), [$mode(), $earlier(10, more: ['no scan']), $earlier(11, [$exploited('CVE-2025-1')], ['status' => 'failed', 'scan_gate_result' => ['blocked' => true]], ['image_id' => $id, 'status' => 'completed'])], $blocks()),

        'strict: blocks a problem with a fix' => $case($nginx, $new($row('CVE-2025-1')."\n".$row('CVE-2025-2', ['fix' => 'not-fixed', 'fixv' => []])), [$mode('strict'), $earlier(10, [$finding('CVE-2025-1')])], $blocks('a security problem that needs a security update', 'fixed in 3.0.2')),
        'strict: starts an image with problems without a fix' => $case($nginx, $new($row('CVE-2025-2', ['fix' => 'not-fixed', 'fixv' => []])), [$mode('strict'), $earlier(10, more: ['no scan'])], $passes('passed.')),
        'strict: blocks a medium problem when they count' => $case($nginx, $new($row('CVE-2025-3', ['sev' => 'Medium', 'cvss' => [['source' => 'nvd', 'version' => '3.1', 'score' => 5]]])), $mode('strict', ['count_medium' => true]), $blocks('CVE-2025-3  5.0 Medium')),
        'strict: blocks an old distribution' => $case($nginx, $new($row('CVE-2025-4', ['sev' => 'Low'])), [$mode('strict'), $earlier(10, [], ['status' => 'failed'], ['image_id' => $id, 'summary' => ['ignored' => 0, 'eol_distro' => ['name' => 'debian', 'version' => '9'], 'truncated' => false]])], $blocks('This image uses Debian 9, which no longer gets security fixes.')),

        'starts an image when the scanner is broken' => $case($nginx, [$ssh['grype']('panic: nil', 2), ...$new('')], $mode(), $passes('Scan skipped')),
        'blocks an image when the scanner is broken' => $case($nginx, [$ssh['grype']('panic: nil', 2), ...$new('')], $mode(more: ['on_scan_error' => 'block']), $blocks()),
        'blocks a report that was cut' => $case($nginx, [$ssh['grype']($two."\n".'{"id"', 0, 10485761), ...$new('')], $mode(more: ['on_scan_error' => 'block']), $blocks('too large')),
        'tells about a server without scans' => $case($nginx, $new($two), [$mode(), $scansOff], $passes('Scan skipped: Turn on image scanning on live-server.')),
        'blocks on a server without scans' => $case($nginx, $new($two), [$mode(more: ['on_scan_error' => 'block']), $scansOff], $blocks('Turn on image scanning')),
        'waits for another scan' => $case($nginx, $new($two), $mode(), ['change' => fn () => Cache::lock('image-scan:1', 2)->get()] + $blocks()),
        'reports an image that is not on the server' => $case($nginx, [$local('', ''), $missing, ...$new($two)], $mode(), $passes('Scan skipped: The image is not on live-server.')),
        'uses the image of the server when the pull fails' => $case($nginx, [['match' => "docker pull 'nginx:alpine'", 'stderr' => 'denied', 'exit_code' => 1], ...$new($two)], $mode(), $blocks('Scanning the image that is already on the server.')),
        'fails when the image cannot be pulled' => $case($nginx, [['match' => "docker pull 'nginx:alpine'", 'stderr' => 'denied', 'exit_code' => 1], $local('', '')], $mode(), ['check' => fn (array $result) => expect($stored($result))->toBe([])->and($log($result))->toContain('denied')] + $failed),
        'reuses the scan of the same image' => $case($nginx, $new('unused'), [$mode(), $earlier(10, [$exploited('CVE-2025-1')], [], ['image_id' => $id])], $passes('Already in the running image')),
        'does not take the reused scan of a blocked deployment' => $case($nginx, $new('unused'), [$mode(), $earlier(10, [$exploited('CVE-2025-1')], ['status' => 'failed'], ['image_id' => $id])], $blocks()),
        'works for a user without root' => $case($nginx, $new($two), $mode(), $blocks() + ['fixture' => ['server' => ['user' => 'deploy'] + $base['server']]]),

        'starts a blocked image anyway' => $case($nginx, $new($two), [$mode(), $bypassed, fn (ApplicationDeploymentQueue $row) => $row->forceFill(['scan_gate_result' => ['blocked' => true, 'repo_digest' => $nginxDigest]])->save()], $passes('Deploy anyway by Ada Admin.', "starts the blocked image $nginxDigest")),
        'starts an image anyway because of the main deployment' => $case($nginx, $new($two), [$mode(), $earlier(10, more: ['no scan']), function (ApplicationDeploymentQueue $row) use ($bypassed, $nginxDigest) {
            $bypassed(ApplicationDeploymentQueue::findOrFail(10));
            ApplicationDeploymentQueue::findOrFail(10)->forceFill(['scan_gate_result' => ['blocked' => true, 'repo_digest' => $nginxDigest]])->save();
            $row->forceFill(['parent_deployment_uuid' => 'livegateold0000000000010'])->save();
        }], $passes('Deploy anyway by Ada Admin.', 'the blocked image')),
        'starts the configured image instead of another blocked one' => $case($nginx, $new($two), [$mode(), $bypassed, fn (ApplicationDeploymentQueue $row) => $row->forceFill(['scan_gate_result' => ['blocked' => true, 'repo_digest' => 'caddy@sha256:'.str_repeat('1', 64)]])->save()], ['check' => fn (array $result) => expect($log($result))->toContain('Deploy anyway by')->not->toContain('the blocked image')]),
        'rolls back to a commit that ran' => $case($node, [['match' => 'docker images -q', 'stdout' => 'f00dfeedcafe'], ...$new($two)], [$mode(), $earlier(10, more: ['no scan']), fn (ApplicationDeploymentQueue $row) => $row->forceFill(['rollback' => true, 'commit' => 'fedcba9876543210fedcba9876543210fedcba98'])->save()], $passes('Rollback to an image that ran before.')),
        'rolls back to an image that ran' => $case($nginx, $new($two), [$mode(), $earlier(10, [$exploited('CVE-2025-1')], [], ['image_id' => $id]), fn (ApplicationDeploymentQueue $row) => $row->forceFill(['rollback' => true, 'commit' => 'HEAD'])->save()], $passes('Rollback to an image that ran before.')),
        'checks a rollback to an image that never ran' => $case($node, [['match' => 'docker images -q', 'stdout' => 'f00dfeedcafe'], ...$new($two)], [$mode(), $earlier(10, row: ['status' => 'failed'], more: ['no scan']), fn (ApplicationDeploymentQueue $row) => $row->forceFill(['rollback' => true, 'commit' => 'fedcba9876543210fedcba9876543210fedcba98'])->save()], $blocks()),

        'scans an image that it built' => $case($node, [$local($id), ...$scanned($row('CVE-2025-1'), $id)], $mode(), $passes('passed.')),
        'scans on the build server' => $case(['docker_registry_image_name' => 'registry.example.com/live/app', 'settings' => ['is_build_server_enabled' => true]] + $node, [
            $local($id, 'registry.example.com/live/app@sha256:'.str_repeat('3', 64)), ...$scanned($row('CVE-2025-1'), $id), ['match' => 'test -f /root/.docker/config.json', 'stdout' => 'OK'],
        ], $mode(), $passes('Image scan: the deployment starts registry.example.com/live/app@') + ['fixture' => ['build_server' => ['uuid' => 'livegatebuild00000000001', 'name' => 'live-build', 'ip' => '10.0.0.2', 'user' => 'root']]]),
        'tells about a build server without scans' => $case(['docker_registry_image_name' => 'registry.example.com/live/app', 'settings' => ['is_build_server_enabled' => true]] + $node, [$local($id), ['match' => 'test -f /root/.docker/config.json', 'stdout' => 'OK']], [$mode(more: ['on_scan_error' => 'block']), fn () => DB::table('server_settings')->where('server_id', 2)->update(['is_image_scan_enabled' => false])], ['fixture' => ['build_server' => ['uuid' => 'livegatebuild00000000001', 'name' => 'live-build', 'ip' => '10.0.0.2', 'user' => 'root']]] + $blocks('off on the build server')),
        'scans the image of a pull request' => $case($node, [$local($id), ['match' => 'docker image inspect', 'stdout' => 'null'], ...array_slice($scanned($two, $id), 1)], [$mode(), $earlier(10, [$exploited('CVE-2025-1')])], ['fixture' => [
            'deployment' => ['uuid' => $deployment, 'pull_request_id' => 7], 'preview' => ['uuid' => 'livegatepreview000000001', 'pull_request_id' => 7, 'pull_request_html_url' => 'https://github.com/live/app/pull/7', 'is_fork_pull_request' => false],
        ]]),

        'compose: starts images without problems' => $case($stack, [...$repository($file), $local($image('web'), '', 'nginx'), $local($image('cache'), '', 'redis'), $local($image('cache'), '', 'docker.io'), ...$scanned($row('CVE-2025-1'), $image('web'))], $mode(), ['check' => fn (array $result) => expect($stored($result)['blocked'])->toBeFalse()->and($log($result))->toContain('pull_policy: never')->not->toContain('ScanResourceImagesJob')]),
        'compose: blocks one of the images' => $case($stack, [...$repository($file), $local($image('web'), '', 'nginx'), $local($image('cache'), '', 'redis'), ...$scanned($two, $image('web'))], [$mode(), $earlier(10, [$exploited('CVE-2025-1')]), $earlier(11, [$exploited('CVE-2025-1')], [], ['image_ref' => 'redis:7.0'])], ['check' => fn (array $result) => expect($log($result))->toContain('Already in the running image')]),
        'compose: keeps the worst result' => $case($stack, [...$repository($file), $local($image('web'), '', 'nginx'), $local('', ''), $missing, ...$scanned($two, $image('web'))], [$mode(), fn () => $scan('Application', 1, 'nginx:1', [], ['id' => 1, 'image_id' => $image('web')])], ['check' => fn (array $result) => expect($stored($result)['error'])->toBe('image_missing')]),
        'compose: tells about an image that is not known' => $case($stack, [...$repository("services:\n  web:\n    image: 'nginx:alpine'\n  other:\n    image: 'acme/\${NAME_WITHOUT_VALUE}'\n"), $local($image('web')), ...$scanned('', $image('web'))], $mode(), ['check' => fn (array $result) => expect($stored($result)['error'])->toBe('unknown')]),
        'compose: cannot check a custom command' => $case(['docker_compose_custom_start_command' => 'docker compose up -d'] + $stack, $repository($file), $mode(), ['check' => fn (array $result) => expect($stored($result)['error'])->toBe('custom_command')]),
        'compose: blocks a custom command' => $case(['docker_compose_custom_build_command' => 'docker compose build'] + $stack, $repository($file), $mode(more: ['on_scan_error' => 'block']), $blocks('custom build or start command')),
        'compose: starts a custom command anyway' => $case(['docker_compose_custom_start_command' => 'docker compose up -d'] + $stack, $repository($file), [$mode(), $bypassed], ['check' => fn (array $result) => expect($log($result))->toContain('Deploy anyway by Ada Admin.')]),
        'compose: starts blocked images anyway' => $case($stack, $repository($file), [$mode(), $bypassed], ['check' => fn (array $result) => expect($log($result))->toContain('Deploy anyway by Ada Admin.')]),
        'compose: checks a raw file' => $case(['settings' => ['is_raw_compose_deployment_enabled' => true]] + $stack, [...$repository($file), $local($image('web')), ...$scanned('', $image('web'))], $mode(), ['check' => fn (array $result) => expect($stored($result)['blocked'])->toBeFalse()->and($log($result))->not->toContain('pull_policy: never')]),
        'compose: scans the images after the start without a rule' => $case($stack, $repository($file), more: ['check' => fn (array $result) => expect($log($result))->toContain('ScanResourceImagesJob')]),

        'starts the scanned build of a security update' => $case($nginx, [], more: ['change' => fn () => Cache::put($pinKey, $pins, 600), 'cache' => [$pinKey, $taken($pins), ...$keys]] + $passes('Pulling the scanned build of nginx:alpine.')),
        'checks the scanned build of a security update' => $case($nginx, $new(''), $mode(), ['change' => fn () => Cache::put($pinKey, $pins, 600), 'check' => fn (array $result) => expect($log($result))->toContain('Pulling the scanned build of nginx:alpine.')->not->toContain('to scan it before the start')]),
        'does not start the build of another image' => $case($nginx, [], more: ['change' => fn () => Cache::put($pinKey, ['docker.io/library/nginx:1' => ['ref' => 'nginx:1', 'pull' => 'x@sha256:1']], 600), 'check' => fn (array $result) => expect($log($result))->not->toContain('Pulling the scanned build')]),
        'starts the scanned build once on a server' => $case($nginx, [], more: ['change' => function () use ($pinKey, $pins, $taken) {
            Cache::put($pinKey, $pins, 600);
            Cache::put($taken($pins), true, 600);
        }, 'cache' => [$pinKey, $taken($pins)], 'check' => fn (array $result) => expect($log($result))->not->toContain('Pulling the scanned build')]),
        'compose: starts the scanned builds of a security update' => $case($stack, $repository($file), more: ['fixture' => ['server' => ['user' => 'deploy'] + $base['server']], 'change' => fn () => Cache::put($pinKey, $pins, 600), 'cache' => [$pinKey, $taken($pins)], 'check' => fn (array $result) => expect($log($result))->toContain('Pulling the scanned builds of the security update.')]),
    ]];
})();
