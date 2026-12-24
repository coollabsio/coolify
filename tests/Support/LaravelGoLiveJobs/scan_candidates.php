<?php

use App\Jobs\RefreshCandidatesJob;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

extract(require __DIR__.'/../LaravelGoImageScans/fixtures.php');
extract(require __DIR__.'/../LaravelGoImageScans/scanner.php');

$sha = fn (string $digit): string => 'sha256:'.str_repeat($digit, 64);
$current = $image('acme/shop:1.4.1');
$queued = 'image-scan:version-check-queued:1';
$job = fn (callable $before, array $rules = [], array $more = []): array => ['job' => RefreshCandidatesJob::class, 'args' => ['scan' => $model('ImageScan', 1)], 'ssh' => $rules, 'normalize' => $runIds, 'outcome' => 'done', 'cache' => [$queued], ...$more,
    'before' => function () use ($before, $queued) {
        $before();
        DB::table('discord_notification_settings')->where('team_id', 30)->update(['discord_enabled' => true, 'image_vulnerabilities_discord_notifications' => true]);
        Cache::put($queued, true, 35820);
    }];
$found = [$finding('CVE-2025-1'), $finding('GHSA-aaaa-bbbb-cccc', ['aliases' => ['CVE-2025-2'], 'type' => 'npm', 'package' => 'lodash']), $finding('CVE-2025-3', ['severity' => 'medium', 'cvssScore' => 5.0]), $finding('CVE-2025-4', ['severity' => 'low'])];
// The scan with the ID 1 of an application with a Docker image, with its package list.
$shop = fn (array $more = [], array $findings = []) => fn () => $scan('Application', 1, 'acme/shop:1.4.1', $findings ?: $found, ['id' => 1, 'deployment_queue_id' => 1, 'repo_digest' => $sha('0'), 'image_sbom_id' => $sbom($current)->id, ...$more]);
$state = fn (array $more = []) => DB::table('image_scan_notification_states')->insert(['resource_type' => 'App\Models\Application', 'resource_id' => 1, 'team_id' => 30, 'notified_ids' => '[]', 'notified_candidates' => '[]', 'digest_ids' => '[]', 'is_baseline' => false, 'created_at' => '2026-02-01 00:00:00', 'updated_at' => '2026-02-01 00:00:00', ...$more]);

$reply = fn (string $match, string ...$outputs): array => ['match' => $match, 'sequence' => array_map(fn (string $output): array => ['stdout' => $output], $outputs)];
$tags = fn (string ...$names): array => ['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', implode("\n", $names)."\n")];
$digest = fn (string $ref, string $digest): array => ['match' => $ref."'", 'stdout' => $payload('digest', $digest."\n")];
$pulled = fn (int $code = 0): array => ['match' => 'registry:', 'stdout' => $lines(['sbom' => $code])];
$local = ['match' => 'coolify-scan-exit inspect', 'stdout' => $ssh['inspect']($current)];
$login = fn (mixed $config): array => ['match' => '.docker/config.json', 'stdout' => json_encode($config, JSON_UNESCAPED_SLASHES)];
// The scan of a digest, with one report for each scan.
$scanned = fn (string ...$reports): array => [$local, $ssh['free'](), $pulled(), $ssh['packages'](), ['match' => 'coolify-scan-exit grype', 'sequence' => array_map(fn (string $report): array => ['stdout' => $payload('grype', $report)], $reports)]];
$same = $row('CVE-2025-1')."\n".$row('CVE-2025-2', ['type' => 'npm', 'pkg' => 'lodash']);
$less = $row('CVE-2025-1')."\n".$row('CVE-2025-9', ['sev' => 'Medium', 'cvss' => []]);
$worse = $same."\n".$row('CVE-2025-8', ['kev' => true, 'sev' => 'Critical']);
$versions = $tags('latest', '1.4', '1.4.1', '1.4.9', '1.4.10-rc1', '1.5.0', '1.5.0-alpine', 'v1.9.0', '2.0.0', 'sha-1234567', '3', '1.4.2.sig');
$result = fn (array $results): array => json_decode(json_encode(array_values($results['rows']['image_scans']['changed'])[0]['candidates'][1]), true);
$status = fn (string $status, ?string $error = null) => fn (array $results) => expect($result($results))->status->toBe($status)->error->toBe($error);
$log = fn (array $results): string => json_encode($results['outside']['ssh'], JSON_UNESCAPED_SLASHES);
$fromFile = fn (string $ref, array $more = []) => fn () => $scan('Application', 2, 'application-2:'.str_repeat('a', 40), $found, ['id' => 1, 'deployment_queue_id' => 2, 'builds_image' => true, 'base_image_ref' => $ref, 'image_sbom_id' => $sbom($image('build'))->id, 'image_id' => $image('build'), ...$more]);

return [
    // These jobs must change nothing.
    'idle' => [
        'does not check an image twice',
    ],
    'seed' => $seed,

    'cases' => [
        'finds the newest patch that fixes a problem' => $job($shop(), [$versions, $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), ...$scanned($less)], ['check' => function (array $results) use ($result, $status, $log) {
            $status('ok')($results)->entries->toHaveCount(2)->and($result($results)['entries'][0])->ref->toBe('acme/shop:1.4.9')->fixed_ids->toBe(['GHSA-aaaa-bbbb-cccc', 'CVE-2025-2', 'CVE-2025-3'])->and($results['cache'])->each->toBe([null, 0])
                ->and($log($results))->toContain('sudo rm -rf', 'image')->and(json_encode($results['queued']))->toContain('ImageScanUpdated');
        }]),
        'compares a newer build, the patch and the line, and leaves out the major version' => $job($shop(), [$versions, $digest('acme/shop:1.4.1', $sha('5')), $digest('acme/shop:1.4.9', $sha('1')), $digest('acme/shop:1.5.0', $sha('2')), ...$scanned($same, $worse, $same)], ['check' => fn (array $results) => $status('no_better')($results)->entries->toHaveCount(4)->and($result($results)['entries'][3])->scanned_at->toBeNull()]),
        'scans the next major version for information' => $job($shop(), [$tags('1.4.1', '2.0.0'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:2.0.0', $sha('3')), ...$scanned('{"eol":{"name":"debian","version":"9"}}')], ['check' => fn (array $results) => $status('no_better')($results)->and($result($results)['entries'][0])->fixes_problems->toBeTrue()->better->toBeFalse()]),
        'scans the next major version after one version that is no better' => $job($shop(), [$tags('1.4.1', '1.4.9', '2.0.0'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), $digest('acme/shop:2.0.0', $sha('3')), ...$scanned($same, $less)], ['check' => fn (array $results) => $status('no_better')($results)->entries->toHaveCount(2)->and($log($results))->toContain('acme/shop@'.$sha('3'))]),
        'leaves the last scans of the day to the other versions' => $job(function () use ($shop) {
            $shop()();
            DB::table('server_settings')->where('server_id', 1)->update(['image_candidate_scans_today' => 16, 'image_candidate_scans_date' => '2026-03-04']);
        }, [$tags('1.4.1', '2.0.0'), $digest('acme/shop:1.4.1', $sha('0'))], ['check' => $status('no_better')]),
        'ignores the problems of the registry with a major version' => $job($shop(), [$tags('1.4.1', '2.0.0'), $digest('acme/shop:1.4.1', $sha('0')), ['match' => "acme/shop:2.0.0'", 'stdout' => $payload('digest', '', 1)]], ['check' => $status('no_better')]),
        'reports a full daily limit' => $job(function () use ($shop) {
            $shop()();
            DB::table('server_settings')->where('server_id', 1)->update(['image_candidate_scans_today' => 20, 'image_candidate_scans_date' => '2026-03-04']);
        }, [$versions, $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), $digest('acme/shop:1.5.0', $sha('2')), ...$scanned($less)], ['check' => $status('failed', 'daily_limit')]),
        'starts a new daily limit' => $job(function () use ($shop) {
            $shop()();
            DB::table('server_settings')->where('server_id', 1)->update(['image_candidate_scans_today' => 20, 'image_candidate_scans_date' => '2026-03-03']);
        }, [$versions, $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), ...$scanned($less)], ['check' => $status('ok')]),
        'uses the package list of an earlier check' => $job(function () use ($shop, $sbom, $sha) {
            $shop()();
            $sbom($sha('1'));
        }, [$versions, $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), ...$scanned($less)], ['check' => fn (array $results) => $status('ok')($results)->and($log($results))->not->toContain('registry:')]),
        'makes a lost package list again' => $job(function () use ($shop, $sbom, $sha) {
            $shop()();
            $sbom($sha('1'));
        }, [$versions, $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), $reply('coolify-scan-exit grype', 'coolify-scan-exit grype 125 0', $payload('grype', $less)), ...$scanned($less)], ['check' => fn (array $results) => $status('ok')($results)->and($log($results))->toContain('registry:')]),
        'reports a package list that cannot be read' => $job(function () use ($shop, $sbom, $sha) {
            $shop()();
            $sbom($sha('1'));
        }, [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), $ssh['grype']('panic', 2)], ['check' => $status('failed', 'scan')]),

        'logs in to a private registry' => $job($shop(['image_ref' => 'registry.example.com:5000/acme/shop:1.4.1']), [
            $reply('coolify-scan-exit tags', $payload('tags', 'unauthorized', 1), $payload('tags', "1.4.1\n1.4.9")), $login(['auths' => ['https://ghcr.io' => ['auth' => 'b3RoZXI6b3RoZXI='], 'https://registry.example.com:5000/v2/' => ['auth' => base64_encode('robot:p$ss')]]]),
            $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), ...$scanned($less),
        ], ['check' => fn (array $results) => $status('ok')($results)->and($log($results))->toContain('DOCKER_CONFIG=/auth')->not->toContain('robot', 'b3RoZXI')]),
        'uses the user name and the password of a login' => $job($shop(), [$reply('coolify-scan-exit tags', $payload('tags', '', 1), $payload('tags', '1.4.1')), $login(['credsStore' => '', 'credHelpers' => ['ghcr.io' => 'x'], 'auths' => ['docker.io' => ['auth' => 'no:base64'], 'index.docker.io' => ['username' => 'robot', 'password' => 'secret']]]), $digest('acme/shop:1.4.1', $sha('0'))], ['check' => fn (array $results) => $status('no_better')($results)->and($log($results))->toContain(base64_encode('{"auths":{"https://index.docker.io/v1/":{"auth":"'.base64_encode('robot:secret').'"}}}'))]),
        'needs a login that no server has' => $job($shop(), [['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', '', 1)], $login(['auths' => []])], ['check' => $status('auth_required', 'registry_auth')]),
        'cannot use the login of a credential helper' => $job($shop(), [['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', '', 1)], $login(['credHelpers' => ['https://index.docker.io/v1/' => 'pass'], 'auths' => ['docker.io' => ['auth' => 'YTpi']]])], ['check' => $status('auth_required', 'registry_auth')]),
        'cannot use a credential store' => $job($shop(), [['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', '', 1)], $login(['credsStore' => 'desktop'])], ['check' => $status('auth_required', 'registry_auth')]),
        'reports a login that the registry refuses' => $job($shop(), [['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', '', 1)], $login(['auths' => ['docker.io' => ['auth' => 'YTpi']]])], ['check' => $status('auth_required', 'registry_auth')]),
        'reads a login only for its own registry name' => $job($shop(['image_ref' => 'registry.example.com/acme/shop:1.4.1']), [['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', '', 1)], $login(['auths' => ['registry.example.com' => ['auth' => 'YTpi']]])], ['check' => $status('auth_required', 'registry_auth')]),
        'reports an untrusted certificate' => $job($shop(), [['match' => 'coolify-scan-exit tags', 'stdout' => "coolify-scan-tls tags\n".$payload('tags', '', 1)]], ['check' => $status('failed', 'registry_tls')]),
        'reports a registry that does not answer' => $job($shop(), [['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', '', 124)]], ['check' => $status('failed', 'registry')]),
        'reports a server that does not answer' => $job($shop(), [['match' => '', 'stderr' => 'Permission denied', 'exit_code' => 255]], ['check' => $status('failed', 'registry')]),
        'reports a registry that fails after a call without a login' => $job($shop(), [$tags('1.4.1', '1.4.9'), ['match' => 'coolify-scan-exit digest', 'stdout' => $payload('digest', '', 1)]], ['check' => fn (array $results) => $status('failed', 'registry')($results)->and($log($results))->not->toContain('config.json 2')]),
        'reports a digest that is no digest' => $job($shop(), [$tags('1.4.1', '1.4.9'), ['match' => 'coolify-scan-exit digest', 'stdout' => $payload('digest', 'sha256:1')]], ['check' => $status('failed', 'registry')]),

        'reports a full disk' => $job($shop(), [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), $local, $ssh['free']('1000 1000')], ['check' => $status('failed', 'disk')]),
        'counts an image that is gone as empty' => $job($shop(), [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), $missing, $ssh['free']('1073741824 1073741824'), ...$scanned($less)], ['check' => $status('ok')]),
        'reports a version that cannot be scanned' => $job($shop(), [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), $local, $ssh['free'](), $pulled(1)], ['check' => $status('failed', 'scan')]),
        'reads broken scanner output as an image without problems' => $job($shop(), [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), ...$scanned("{\"id\":\n[]\npanic: x")], ['check' => $status('ok')]),
        'does not trust a report that was cut' => $job($shop(), [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), $ssh['grype']($row('CVE-2025-1')."\n".'{"id"', 0, 10485761), ...$scanned('')], ['check' => $status('no_better')]),
        'checks only the first 10000 tags' => $job($shop(), [$tags(...array_map(fn (int $i): string => "1.4.$i", range(1, 10005))), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.10000', $sha('1')), ...$scanned($less)], ['check' => fn (array $results) => $status('ok')($results)->tags_truncated->toBeTrue()]),
        'follows a floating tag' => $job($shop(['image_ref' => 'acme/shop:v1.4-alpine']), [$tags('v1.4-alpine', 'v1.4.2-alpine', 'v1.6-alpine', 'v1.6', '1.7-alpine', 'v1.7.1-alpine'), $digest('acme/shop:v1.4-alpine', $sha('0')), $digest('acme/shop:v1.6-alpine', $sha('1')), ...$scanned($less)], ['check' => $status('ok')]),
        'checks a tag that is no version for a newer build' => $job($shop(['image_ref' => 'acme/shop']), [$digest('acme/shop:latest', $sha('1')), ...$scanned($less)], ['check' => $status('ok')]),
        'cannot compare a tag that is no version' => $job($shop(['image_ref' => 'acme/shop:main']), [$digest('acme/shop:main', $sha('0'))], ['check' => $status('cannot_compare')]),
        'cannot compare an image with a digest' => $job($shop(['image_ref' => 'acme/shop@'.$sha('0')]), [], ['check' => $status('cannot_compare')]),
        'needs the platform of the image' => $job($shop(['image_sbom_id' => null]), [], ['check' => $status('failed', 'unknown')]),
        'reads the tags of a dependency proxy from Docker Hub' => $job(fn () => $scan('StandaloneRedis', 1, 'gitlab.example.com:5050/group/dependency_proxy/containers/redis:7.2.4', $found, ['id' => 1, 'repo_digest' => $sha('0'), 'image_sbom_id' => $sbom($current)->id]), [
            $tags('7.2.4', '7.2.5'), $digest('containers/redis:7.2.4', $sha('0')), $digest('containers/redis:7.2.5', $sha('1')), ...$scanned($less),
        ], ['check' => fn (array $results) => $status('ok')($results)->and($log($results))->toContain('docker.io/library/redis')]),
        'does not ask for a login for an official image' => $job(fn () => $scan('StandalonePostgresql', 1, 'postgres:17.2', $found, ['id' => 1, 'image_sbom_id' => $sbom($current)->id]), [['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', '', 1)]], ['check' => $status('failed', 'registry')]),

        'finds a newer base image' => $job($fromFile('node:22.1.0'), [$tags('22.1.0', '22.9.0', '24.0.0'), $digest('node:22.1.0', $sha('0')), $digest('node:22.9.0', $sha('1')), ...$scanned($same."\n".$row('CVE-2025-3', ['sev' => 'Medium']), $less)], ['check' => fn (array $results) => $status('skipped')($results)->and($result($results)['base'])->status->toBe('ok')->attributable->toBe(3)->attributable_ids->toHaveCount(3)->and($result($results)['base']['entries'])->toHaveCount(1)]),
        'tells which problems come from the newest base image' => $job($fromFile('node:22.9.0'), [$tags('22.1.0', '22.9.0'), $digest('node:22.9.0', $sha('1')), ...$scanned($less)], ['check' => fn (array $results) => $status('skipped')($results)->and($result($results)['base'])->status->toBe('no_better')->attributable->toBe(1)]),
        'tells which problems come from a base image with a digest' => $job($fromFile('node@'.$sha('4')), $scanned($same), ['check' => fn (array $results) => expect($result($results)['base'])->status->toBe('cannot_compare')->attributable->toBe(2)]),
        'cannot tell the origin from a cut report' => $job($fromFile('node:lts'), [$digest('node:lts', $sha('1')), $ssh['grype']($row('CVE-2025-1')."\n", 0, 10485761), ...$scanned('')], ['check' => fn (array $results) => expect($result($results)['base'])->status->toBe('cannot_compare')->attributable->toBeNull()]),
        'reports a base image that cannot be scanned' => $job($fromFile('node:22.1.0'), [$tags('22.1.0', '22.9.0'), $digest('node:22.1.0', $sha('0')), $digest('node:22.9.0', $sha('1')), $reply('registry:', $lines(['sbom' => 0]), $lines(['sbom' => 124])), ...$scanned($same)], ['check' => fn (array $results) => expect($result($results)['base'])->status->toBe('failed')->error->toBe('scan')->attributable->toBe(2)]),
        'reports a base image that the registry does not have' => $job($fromFile('ghcr.io/acme/base:1.0'), [$tags('1.0'), ['match' => 'coolify-scan-exit digest', 'stdout' => $payload('digest', '', 1)]], ['check' => fn (array $results) => expect($result($results)['base'])->status->toBe('failed')]),

        'ignores a suppressed problem' => $job(function () use ($shop, $ignore, $policy) {
            $shop()();
            $ignore(['vulnerability_id' => 'CVE-2025-1', 'resource_type' => 'App\Models\Application', 'resource_id' => 1]);
            $policy('Server', 1, ['count_medium' => true]);
        }, [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), ...$scanned($same)], ['check' => fn (array $results) => $status('ok')($results)->and($result($results)['entries'][0])->fixed_ids->toBe(['CVE-2025-3'])]),
        'does not check an image without problems that count' => $job(function () use ($shop, $ignore) {
            $shop()();
            $ignore(['package' => 'openssl']);
            $ignore(['package' => 'lodash']);
        }, [], ['check' => fn (array $results) => expect($results['rows'])->not->toHaveKey('image_scans')->and($results['cache'][$queued][0])->toBeNull()]),
        'checks an image of a distribution without support' => $job($shop(['summary' => ['ignored' => 0, 'eol_distro' => ['name' => 'debian', 'version' => '9'], 'truncated' => false]], [$finding('CVE-2025-4', ['severity' => 'low'])]), [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), ...$scanned($row('CVE-2025-1'))], ['check' => $status('ok')]),
        'does not check an image twice' => $job($shop(['candidates' => $candidates('no_better')]), [], ['check' => fn (array $results) => expect($results['rows'])->toBe([])->and($results['cache'][$queued][0])->toBeNull()]),
        'checks later when a scan runs' => $job(function () use ($shop) {
            $shop()();
            Cache::lock('image-scan:1', 600)->get();
        }, [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1'))], ['outcome' => 'retried', 'check' => fn (array $results) => expect($results['retry after'])->toBe(60)->and($results['rows'])->not->toHaveKey('image_scans')->and($results['cache'][$queued][0])->toBeTrue()]),
        'checks later when a deployment waits for the scanner' => $job(function () use ($shop) {
            $shop()();
            Cache::put('image-scan:gate-waiting:1', true, 600);
        }, [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1'))], ['outcome' => 'retried']),
        'does not check the same scan twice at a time' => $job(function () use ($shop) {
            $shop()();
            Cache::lock('laravel_unique_job:'.RefreshCandidatesJob::class.':1', 600)->get();
        }, [], ['outcome' => 'dropped']),
        'sends an alert with the version that fixes it' => $job(function () use ($shop, $state, $exploited) {
            $shop([], [$exploited('CVE-2025-7')])();
            $state();
        }, [$tags('1.4.1', '1.4.9'), $digest('acme/shop:1.4.1', $sha('0')), $digest('acme/shop:1.4.9', $sha('1')), ...$scanned($less)], ['check' => fn (array $results) => expect(json_encode($results['queued']))->toContain('ExploitedProblemFound', 'Update to 1.4.9.')]),
        'sends an alert when the server does not scan anymore' => $job(function () use ($shop, $state, $exploited) {
            $shop([], [$exploited('CVE-2025-7')])();
            $state();
            DB::table('server_settings')->where('server_id', 1)->update(['is_image_scan_enabled' => false]);
        }, [], ['check' => fn (array $results) => expect(json_encode($results['queued']))->toContain('ExploitedProblemFound')->and($log($results))->not->toContain('coolify-scan')]),
        'does not check on a server that is not reachable' => $job(function () use ($shop) {
            $shop()();
            DB::table('server_settings')->where('server_id', 1)->update(['is_reachable' => false]);
        }, [], ['check' => fn (array $results) => expect($log($results))->not->toContain('coolify-scan')]),
        'tells the team when the result cannot be saved' => $job(function () use ($shop, $state, $exploited) {
            $shop([], [$exploited('CVE-2025-7')])();
            $state();
            DB::unprepared("CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''refused''; END'; CREATE TRIGGER refuse BEFORE UPDATE OF candidates ON image_scans FOR EACH ROW WHEN (NEW.candidates IS DISTINCT FROM OLD.candidates) EXECUTE FUNCTION refuse()");
        }, [$tags('1.4.1')], ['outcome' => 'failed', 'check' => fn (array $results) => expect(json_encode($results['queued']))->toContain('ExploitedProblemFound', 'ImageScanUpdated')->and($results['cache'][$queued][0])->toBeNull()]),
    ],
];
