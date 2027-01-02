<?php

use App\Models\Team;
use App\Queue\GoVolumeTransfer;
use Illuminate\Support\Facades\DB;

// The whole chain that copies the volumes of a resource: with a destination for a move, without one for a clone.
return (function (): array {
    $model = fn (string $class, int $id): array => ['model' => $class, 'id' => $id];
    $inspect = ['match' => 'docker volume inspect', 'stdout' => json_encode([['Name' => 'old', 'Driver' => 'local', 'Options' => null]])];
    $fails = fn (string $match): array => ['match' => $match, 'exit_code' => 1, 'stderr' => 'no space left on device'];
    $running = fn (string ...$outputs): array => ['match' => '{{.Names}}', 'sequence' => array_map(fn (string $names): array => ['stdout' => $names], $outputs)];
    $transfer = fn (string $class, array $volumes, array $case = [], array $args = [], int $target = 1): array => [
        'job' => GoVolumeTransfer::class,
        'args' => ['resource' => $model($class, 1), 'sourceServer' => $model('Server', 1), 'targetServer' => $model('Server', $target), 'volumes' => $volumes, ...$args],
        'outcome' => 'done',
        ...$case,
    ];
    $volume = fn (int $row): array => ['source' => "old-$row", 'target' => "new-$row", 'volume' => $row];
    $path = ['source' => '/srv/a', 'target' => '/srv/b', 'volume' => null];
    $scripts = fn (array $result): string => implode("\n", array_column($result['outside']['ssh'], 'stdin'));
    $copies = fn (string ...$more): Closure => fn (array $result) => expect($scripts($result))->toContain('cp -a /source/. /target/', ...$more);
    $tells = fn (string ...$texts): Closure => fn (array $result) => expect(json_encode($result['queued']))->toContain('GeneralNotification', ...$texts);
    $stopped = fn () => DB::table('applications')->update(['status' => 'exited:unhealthy']);

    return [
        'seed' => function (): void {
            // In its own scope, because the file has variables with the same names.
            (fn (): Closure => (require __DIR__.'/team.php')['seed'])()();
            Team::findOrFail(0)->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root']);
            // The application has an additional server. Go deploys it there only with an image name.
            DB::table('applications')->update(['docker_registry_image_name' => 'registry.example.com/acme/app']);
        },
        'cases' => [
            'move: copies each volume and then moves an application' => $transfer('Application', [$volume(1), $path], [
                'ssh' => [$inspect, ['match' => 'mktemp', 'stdout' => "/var/tmp/coolify-clone.AbCdEf1234\n"]], 'check' => fn (array $result) => expect($result['rows']['applications']['changed'][1]['destination_id'][1])->toBe(50),
            ], ['destination' => $model('StandaloneDocker', 50)], 2),
            'move: stays in its place after a failed copy' => $transfer('StandalonePostgresql', [$volume(2), $path], [
                'ssh' => [$inspect, $fails('docker run')], 'outcome' => 'failed', 'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('standalone_postgresqls'),
            ], ['destination' => $model('StandaloneDocker', 50)], 2),
            'clone: a stopped application stays stopped' => $transfer('Application', [$volume(1)], ['ssh' => [$inspect], 'before' => $stopped, 'check' => $copies()]),
            'clone: stops, copies and deploys an application' => $transfer('Application', [$volume(1), $path], [
                'ssh' => [$running('app-1', ''), $inspect], 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ApplicationDeploymentJob'),
            ]),
            'clone: stops, copies and starts a database' => $transfer('StandalonePostgresql', [$volume(2)], [
                'ssh' => [$inspect], 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('DatabaseStartJob'),
            ]),
            'clone: stops, copies and starts a service' => $transfer('Service', [$volume(3), $volume(4)], ['ssh' => [$inspect], 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('CoolifyTask')]),
            'clone: starts the source again after a failed copy' => $transfer('StandalonePostgresql', [$volume(2)], [
                'ssh' => [$inspect, $fails('docker run')], 'outcome' => 'failed', 'check' => $tells('partial data', 'again'),
            ]),
            'clone: tells the team about a failed copy of a stopped source' => $transfer('Application', [$volume(1)], [
                'ssh' => [$inspect, $fails('docker run')], 'before' => $stopped, 'outcome' => 'failed', 'check' => $tells('partial data'),
            ]),
            'clone: a database that still runs is left alone' => $transfer('StandalonePostgresql', [$volume(2)], [
                'ssh' => [$running('db-main')], 'outcome' => 'failed', 'check' => $tells('is still running'),
            ]),
            'clone: redeploys an application that stopped in part' => $transfer('Application', [$volume(1)], [
                'ssh' => [$running("app-1\napp-2", 'app-2', 'app-2', 'app-2')], 'outcome' => 'failed', 'check' => $tells('others were still running'),
            ]),
            'clone: starts the stopped containers of a service' => $transfer('Service', [$volume(3)], [
                'ssh' => [$running('web-service-main')], 'outcome' => 'failed', 'check' => $tells('started its stopped containers again'),
            ]),
            'clone: connects the containers of a service to the network again' => $transfer('Service', [$volume(3)], [
                'before' => fn () => DB::table('services')->update(['connect_to_docker_network' => true]),
                'ssh' => [$running('web-service-main')], 'outcome' => 'failed', 'check' => $tells('started its stopped containers again'),
            ]),
            'clone: starts the source again when its containers cannot be listed' => $transfer('StandalonePostgresql', [$volume(2)], [
                'ssh' => [$fails('{{.Names}}')], 'outcome' => 'failed', 'check' => $tells('stopping', 'again'),
            ]),
        ],
    ];
})();
