<?php

use App\Jobs\CheckForUpdatesJob;
use App\Jobs\CheckHelperImageJob;
use App\Jobs\PullChangelog;
use App\Jobs\PullTemplatesFromCDN;
use App\Jobs\UpdateCoolifyJob;
use App\Models\InstanceSettings;
use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/* The Coolify host and its database are the ones of backups_database.php. */

$release = fn (string $coolify, string $helper = '1.0.99', array $more = []): array => ['coolify' => ['version' => $coolify], 'helper' => ['version' => $helper], 'traefik' => ['v3.6' => '3.6.99'], ...$more];
$cdn = fn (array $channels, int $status = 200): array => [['match' => 'versions.json', 'status' => $status, 'body' => $channels]];
$newer = ['stable' => $release('99.0.0', '1.0.99', ['url' => 'https://x.example.com/é', 'empty' => [], 'count' => 3])];
$settings = fn (array $values): Closure => fn () => InstanceSettings::find(0)->update($values);
$stored = fn (array $channels): Closure => fn () => file_put_contents(storage_path('app/versions.json'), json_encode($channels));
$all = fn (Closure ...$steps): Closure => function () use ($steps) {
    array_walk($steps, fn (Closure $step) => $step());
};
/** Adds the files that the job wrote to the result. */
$files = fn (Closure $list): Closure => fn (array $result): array => $result + ['files' => collect($list())->mapWithKeys(fn (string $file): array => [basename($file) => file_get_contents($file)])->all()];
$case = fn (string $job, array $case): array => [
    'job' => $job, 'outcome' => 'done', 'normalize' => $files(fn (): array => glob(storage_path('app/versions.json*'))),
    ...$case,
    'before' => function () use ($case) {
        Cache::flush();
        config(['constants.coolify.version' => '4.9.0']);
        ($case['before'] ?? fn () => null)();
    },
];
$check = fn (array $more): array => $case(CheckForUpdatesJob::class, $more);
$attempt = fn (string $target, ?string $started = '2026-03-04 05:00:00'): Closure => $settings(['auto_update_target_version' => $target, 'auto_update_started_at' => $started]);
$status = fn (string $text): array => [['match' => 'upgrade-status', 'stdout' => $text]];
$changed = fn (array $result): array => $result['rows']['instance_settings']['changed'][0] ?? [];
$queued = fn (array $result): string => json_encode($result['queued'], JSON_UNESCAPED_SLASHES);

$automatic = $settings(['is_auto_update_enabled' => true]);
$noBackup = $settings(['is_backup_before_update_enabled' => false]);
$update = fn (array $more = []): array => $case(UpdateCoolifyJob::class, [
    'http' => $cdn($newer),
    ...$more,
    'before' => $all($automatic, $noBackup, $more['before'] ?? fn () => null),
]);

$notes = [];
for ($i = 1; $i <= 12; $i++) {
    $notes[] = ['draft' => $i === 2, 'tag_name' => "v4.$i.0", 'name' => $i === 3 ? '' : "Release $i é", 'body' => $i === 4 ? null : "Text / \"$i\"", 'published_at' => sprintf('2026-%02d-%02dT10:00:00%s', $i < 6 ? 2 : 1, $i, $i === 5 ? '+02:00' : 'Z')];
}
$changelog = fn (array $http, array $more = []): array => [
    'job' => PullChangelog::class, 'http' => $http, 'outcome' => 'done',
    // The job writes below base_path(), which both runtimes read from here.
    'before' => function () {
        mkdir(storage_path('base'));
        app()->setBasePath(storage_path('base'));
    },
    'normalize' => $files(fn (): array => glob(base_path('changelogs/*'))),
    ...$more,
];
$bundle = 'coolify:service-templates-bundle:https://cdn.coollabs.io/coolify/';
/** The job overwrites the older file. */
$templates = fn (array $http, bool $stored, array $more = [], string $version = '4.9.0', string $path = ''): array => [
    'job' => PullTemplatesFromCDN::class, 'http' => $http, 'outcome' => 'done', 'cache' => [$bundle.$path.'service-templates-latest.json'],
    'before' => function () use ($version) {
        config(['constants.coolify.version' => $version]);
        mkdir(storage_path('base/templates'), recursive: true);
        file_put_contents(storage_path('base/templates/service-templates-latest.json'), 'old');
        app()->setBasePath(storage_path('base'));
    },
    'normalize' => $files(fn (): array => glob(base_path('templates/*'))),
    'check' => fn (array $result) => expect($result['files']['service-templates-latest.json'] !== 'old')->toBe($stored)
        ->and($result['cache'][$bundle.$path.'service-templates-latest.json'][0] !== null)->toBe($stored),
    ...$more,
];
$catalog = '{"activepieces": {"slogan": "ü \/ \u00fc", "compose": "c2VydmljZXM6"}, "0": {}}';

return [
    // These jobs must change nothing.
    'idle' => [
        'check: not on Coolify Cloud',
        'helper: keeps a newer version',
        'templates: a custom image has no channel',
        'templates: a version with a wrong date has no channel',
    ],
    'seed' => (require __DIR__.'/backups_database.php')['seed'],

    'cases' => [
        'check: finds a new version' => $check(['http' => $cdn($newer), 'check' => fn (array $result) => expect($changed($result))->toHaveKeys(['new_version_available', 'helper_version'])->and($queued($result))->toContain('CheckTraefikVersionJob')->and($result['files']['versions.json'])->toContain('99.0.0')]),
        'check: is on the latest version' => $check(['http' => $cdn(['stable' => $release('4.9.0', '1.0.0')]), 'before' => $settings(['new_version_available' => true])]),
        'check: follows the nightly channel' => $check(['http' => $cdn($newer + ['preview' => $release('98.0.0'), 'nightly' => $release('100.0.0-nightly.1', '1.2.0')]), 'before' => $settings(['update_channel' => 'nightly'])]),
        'check: ignores the channels that it does not follow' => $check(['http' => $cdn(['stable' => $release('4.9.0'), 'preview' => $release('98.0.0')])]),
        'check: takes the channel that it left until the release' => $check(['http' => $cdn(['stable' => $release('4.8.0'), 'nightly' => $release('4.9.0-nightly.5', '1.0.98')]), 'before' => $all($settings(['update_channel' => 'stable', 'previous_update_channel' => 'nightly']), fn () => config(['constants.coolify.version' => '4.9.0-nightly.2']))]),
        'check: a custom image has no new version' => $check(['http' => $cdn($newer), 'before' => $settings(['update_channel' => 'custom'])]),
        'check: keeps the local file when the CDN is older' => $check(['http' => $cdn(['stable' => $release('4.9.1')]), 'before' => $stored(['stable' => $release('4.9.5', '1.0.50')]), 'check' => fn (array $result) => expect($changed($result))->toHaveKey('new_version_available')->and($result['files']['versions.json'])->toContain('4.9.5')]),
        'check: replaces an older local file' => $check(['http' => $cdn($newer), 'before' => $stored(['stable' => $release('4.9.5')])]),
        'check: the CDN has no file' => $check(['http' => [], 'check' => fn (array $result) => expect($result['rows'])->toBe([])->and($result['queued'])->toBe([])]),
        'check: the CDN sends no JSON' => $check(['http' => [['match' => 'versions.json', 'body' => '<html>']]]),
        'check: does not wait for a second try' => $check(['args' => ['cdnTries' => 1], 'http' => $cdn($newer, 503), 'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(1)]),
        'check: tries again after a server error' => $check(['http' => [['match' => 'versions.json', 'sequence' => [['status' => 503, 'headers' => ['Retry-After' => '1']], ['body' => $newer]]]], 'check' => fn (array $result) => expect($result['outside']['http'])->toHaveCount(2)]),
        'check: not on Coolify Cloud' => $check(['http' => $cdn($newer), 'before' => fn () => config(['constants.coolify.self_hosted' => false]), 'check' => fn (array $result) => expect($result['outside']['http'])->toBe([])]),

        'result: the update is done' => $check(['http' => $cdn($newer), 'before' => $attempt('4.9.0'), 'check' => fn (array $result) => expect($queued($result))->toContain('Automatic update finished: Coolify is now on 4.9.0.')]),
        'result: the update to a tag is done' => $check(['http' => $cdn($newer), 'before' => $attempt('main')]),
        'result: the script wrote an error' => $check(['http' => $cdn($newer), 'before' => $attempt('5.0.0'), 'ssh' => $status("error|No space left|2026-03-04T05:01:00+00:00\n"), 'check' => fn (array $result) => expect($queued($result))->toContain('No space left')]),
        'result: the error is of an earlier attempt' => $check(['http' => $cdn($newer), 'before' => $attempt('5.0.0'), 'ssh' => $status('error|No space left|2026-03-04T04:59:59+00:00'), 'check' => fn (array $result) => expect($queued($result))->not->toContain('No space left')]),
        'result: the time of the error is not valid' => $check(['http' => $cdn($newer), 'before' => $attempt('5.0.0'), 'ssh' => $status('error|No space left|soon')]),
        'result: an attempt without a start' => $check(['http' => $cdn($newer), 'before' => $attempt('5.0.0', null), 'ssh' => $status('error|No space left|x')]),
        'result: the attempt is too old' => $check(['http' => $cdn($newer), 'before' => $attempt('5.0.0', '2026-03-04 04:36:06'), 'check' => fn (array $result) => expect($queued($result))->toContain('did not start within 30 minutes')]),
        'result: the attempt is not too old' => $check(['http' => $cdn($newer), 'before' => $attempt('5.0.0', '2026-03-04 04:36:07'), 'check' => fn (array $result) => expect($queued($result))->not->toContain('did not start')]),
        // PHP compares the time in the status file with the real time.
        'result: the upgrade still runs' => $check(['http' => $cdn($newer), 'before' => $attempt('5.0.0', '2026-03-04 04:00:00'), 'ssh' => $status('3|Pulling images|2090-01-01T00:00:00+00:00'), 'check' => fn (array $result) => expect($queued($result))->not->toContain('did not start')]),
        'result: the host does not answer' => $check(['http' => $cdn($newer), 'before' => $attempt('5.0.0', '2026-03-04 04:00:00'), 'ssh' => [['match' => 'upgrade-status', 'exit_code' => 1, 'stderr' => 'no']]]),

        'helper: takes the version of the local file' => $case(CheckHelperImageJob::class, ['before' => $stored(['stable' => $release('4.9.0', '1.0.88')]), 'check' => fn (array $result) => expect($changed($result)['helper_version'][1])->toBe('1.0.88')]),
        'helper: takes the minimum version without a file' => $case(CheckHelperImageJob::class, []),
        'helper: does not take another major version' => $case(CheckHelperImageJob::class, ['before' => $stored(['stable' => $release('4.9.0', '2.0.0')])]),
        'helper: keeps a newer version' => $case(CheckHelperImageJob::class, ['before' => $settings(['helper_version' => '1.9.0']), 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'helper: reads the cache of PHP' => $case(CheckHelperImageJob::class, ['before' => fn () => Cache::put('coolify:versions', $release('4.9.0', '1.0.77')), 'check' => fn (array $result) => expect($changed($result)['helper_version'][1])->toBe('1.0.77')]),

        'update: starts the upgrade script' => $update(['check' => fn (array $result) => expect($queued($result))->toContain('CoolifyTask', 'Automatic update started: Coolify 4.9.0 to 99.0.0.')->and($changed($result))->toHaveKeys(['auto_update_target_version', 'auto_update_started_at'])]),
        'update: starts the script of the nightly channel with sudo' => $update([
            'http' => $cdn($newer + ['nightly' => $release('100.0.0-nightly.1')]),
            'before' => $all($settings(['update_channel' => 'nightly', 'docker_registry_url' => 'ghcr.io']), fn () => Server::whereKey(0)->update(['user' => 'deploy'])),
        ]),
        'update: automatic updates are off' => $update(['before' => $settings(['is_auto_update_enabled' => false]), 'check' => fn (array $result) => expect($queued($result))->not->toContain('CoolifyTask')]),
        'update: there is no new version' => $update(['http' => $cdn(['stable' => $release('4.9.0')])]),
        'update: another upgrade runs' => $update(['ssh' => $status('2|Pulling|2090-01-01T00:00:00+00:00'), 'check' => fn (array $result) => expect($queued($result))->not->toContain('CoolifyTask', 'failed')]),
        'update: uses the local file without a CDN' => $update(['http' => [], 'before' => $all($settings(['new_version_available' => true]), $stored(['stable' => $release('4.9.9')])), 'check' => fn (array $result) => expect($queued($result))->toContain('4.9.0 to 4.9.9')]),
        'update: the stored version is too old' => $update(['http' => [], 'before' => $all($settings(['new_version_available' => true]), fn () => Cache::put('coolify:versions', $release('4.8.0'))), 'check' => fn (array $result) => expect($queued($result))->toContain('Automatic update failed: Cannot determine latest version')->and(json_encode($result['outside']['ssh']))->toContain('flock')]),
        'update: makes a backup first' => $update(['before' => $settings(['is_backup_before_update_enabled' => true]), 'ssh' => [['match' => 'du -b', 'stdout' => "4096\t/data\n"]], 'check' => fn (array $result) => expect($queued($result))->toContain('BackupSuccess', 'CoolifyTask')]),
        'update: does not start after a failed backup' => $update(['before' => $settings(['is_backup_before_update_enabled' => true]), 'ssh' => [['match' => 'pg_dump', 'exit_code' => 1, 'stderr' => 'pg_dump: no | space'], ['match' => 'du -b', 'stdout' => "4096\t/data\n"]], 'check' => fn (array $result) => expect($queued($result))->toContain('The database backup failed')->not->toContain('CoolifyTask')]),
        'update: needs no backup when the schedule is off' => $update(['before' => $all($settings(['is_backup_before_update_enabled' => true]), fn () => DB::table('scheduled_database_backups')->where('id', 0)->update(['enabled' => false])), 'check' => fn (array $result) => expect($queued($result))->toContain('CoolifyTask')->not->toContain('Backup')]),
        'update: the host is gone' => $update(['before' => fn () => DB::table('servers')->where('id', 0)->update(['deleted_at' => '2026-03-01 00:00:00'])]),

        'templates: stores the bundle' => $templates([['match' => '/coolify/service-templates-latest.json', 'body' => $catalog]], true),
        'templates: follows the preview channel' => $templates([['match' => '/coolify/preview/service-templates-latest.json', 'body' => $catalog]], true, version: '4.9.0-rc.2', path: 'preview/'),
        'templates: follows the nightly channel' => $templates([['match' => '/coolify/nightly/service-templates-latest.json', 'body' => $catalog]], true, version: '4.9.0-beta.1.20260304.1', path: 'nightly/'),
        'templates: a custom image has no channel' => $templates([], false, version: 'pr-44'),
        'templates: an alpha follows the nightly channel' => $templates([['match' => '/coolify/nightly/service-templates-latest.json', 'body' => $catalog]], true, version: '4.9.0-alpha.1', path: 'nightly/'),
        'templates: a version with a wrong date has no channel' => $templates([], false, version: '4.9.0-beta.1.2026030.1'),
        'templates: tries again' => $templates([['match' => 'service-templates', 'sequence' => [['status' => 500], ['body' => $catalog]]]], true),
        'templates: the CDN has no file' => $templates([], false),
        'templates: the CDN sends an error page' => $templates([['match' => 'service-templates', 'body' => '<html>']], false),
        'templates: the CDN sends an empty object' => $templates([['match' => 'service-templates', 'body' => '{}']], false),
        'templates: the CDN sends a list' => $templates([['match' => 'service-templates', 'body' => '[{"a": 1}]']], false),
        'templates: the CDN sends an object with the keys of a list' => $templates([['match' => 'service-templates', 'body' => '{"0": 1, "1": 2}']], false),

        'changelog: saves the last ten releases by month' => $changelog([['match' => 'releases.json', 'body' => $notes]], ['check' => fn (array $result) => expect(array_keys($result['files']))->toBe(['2026-01.json', '2026-02.json'])->and($result['files']['2026-01.json'])->not->toContain('v4.11.0')]),
        'changelog: tries again' => $changelog([['match' => 'releases.json', 'sequence' => [['status' => 500], ['body' => $notes]]]], ['check' => fn (array $result) => expect($result['files'])->toHaveCount(2)]),
        'changelog: the CDN sends no list' => $changelog([['match' => 'releases.json', 'body' => 'x']], ['check' => fn (array $result) => expect($result['files'])->toBe([])]),
        'changelog: a release without a date' => $changelog([['match' => 'releases.json', 'body' => [['draft' => false, 'tag_name' => 'v1', 'name' => 'x', 'body' => 'x', 'published_at' => 'soon??']]]], ['check' => fn (array $result) => expect($result['files'])->toBe([])]),
    ],
];
