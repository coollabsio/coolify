<?php

use App\Actions\Server\StartLogDrain;
use App\Actions\Server\StopLogDrain;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Support\Facades\DB;

/*
 * The start and the stop of the log drain container. Server 0 has the root user and two services that connect to the
 * network of their destination. Server 1 has another user.
 */
$drain = fn (int $server, ?string $type, array $config = [], array $more = []): array => $more + [
    'job' => StartLogDrain::class,
    'args' => ['server' => ['model' => 'Server', 'id' => $server]],
    'outcome' => 'done',
    'before' => function () use ($server, $type, $config) {
        Server::findOrFail($server)->settings->forceFill(['logdrain_type' => $type, 'logdrain_config' => $type ? [$type => $config, 'other' => ['x' => 'y']] : null])->saveQuietly();
    },
    'check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('docker-compose.yml up -d'),
];
$never = ['check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])];
$refused = ['outcome' => 'failed'] + $never;
$axiom = ['api_key' => 'xaat-1', 'dataset_name' => 'logs'];
$custom = "[INPUT]\n    Name forward\n[OUTPUT]\n    Name stdout\n    Match *\n";

return [
    // These jobs must change nothing.
    'idle' => [
        'does nothing without a drain',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach (['root', 'deploy'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => " my\tserver  $id ", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        $docker = StandaloneDocker::where('server_id', 0)->firstOrFail();
        $other = StandaloneDocker::withoutEvents(fn () => StandaloneDocker::forceCreate(['uuid' => 'docker-other', 'name' => 'other', 'network' => 'other-net', 'server_id' => 0]));
        foreach ([1 => [$docker, true], 2 => [$other, true], 3 => [$other, true], 4 => [$docker, false]] as $id => [$destination, $connect]) {
            Service::factory()->create(['id' => $id, 'uuid' => "service-$id", 'server_id' => 0, 'environment_id' => $environment->id, 'destination_type' => StandaloneDocker::class, 'destination_id' => $destination->id, 'connect_to_docker_network' => $connect]);
        }
        Service::findOrFail(3)->delete();
    },

    'cases' => [
        'starts a drain to New Relic' => $drain(0, 'newrelic', ['license_key' => 'abc', 'base_uri' => 'https://log-api.eu.newrelic.com/log/v1']),
        'starts a drain to New Relic as another user' => $drain(1, 'newrelic', ['license_key' => 'abc', 'base_uri' => 'https://log-api.eu.newrelic.com/log/v1']),
        'starts a drain to Axiom' => $drain(0, 'axiom', $axiom),
        'starts a drain to another domain of Axiom' => $drain(1, 'axiom', $axiom + ['domain' => ' eu-central-1.aws.edge.axiom.co ']),
        'starts a drain without its configuration' => $drain(1, 'axiom'),
        'starts a custom drain' => $drain(0, 'custom', ['config' => $custom, 'parser_config' => "[PARSER]\n    Name x\n    Format json\n"]),
        'starts a custom drain without parsers' => $drain(1, 'custom', ['config' => $custom]),
        'refuses a custom drain that runs code' => $drain(0, 'custom', ['config' => "[FILTER]\n    Name lua\n    Match *\n"], $refused),
        'refuses an output in the parsers' => $drain(0, 'custom', ['config' => $custom, 'parser_config' => $custom], $refused),
        'refuses a value with a line break' => $drain(0, 'newrelic', ['license_key' => "abc\nX=1", 'base_uri' => 'https://example.com'], $refused),
        'does nothing without a drain' => $drain(0, null, more: $never),
        'removes the container of a drain to CloudWatch' => $drain(0, 'cloudwatch', ['region' => 'eu-central-1', 'group' => 'x'], ['check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('docker rm -f coolify-log-drain')->not->toContain('up -d')]),
        'fails when the container does not start' => $drain(1, 'axiom', $axiom, ['outcome' => 'failed', 'ssh' => [['match' => 'up -d', 'exit_code' => 1, 'stderr' => 'port is already allocated']]]),
        'stops a drain' => ['job' => StopLogDrain::class] + $drain(0, 'axiom', $axiom, ['check' => fn (array $result) => expect(json_encode($result['outside']['ssh']))->toContain('docker rm -f coolify-log-drain')]),
        'stops a drain as another user that fails' => ['job' => StopLogDrain::class, 'ssh' => [['match' => 'docker rm', 'exit_code' => 1, 'stderr' => 'no']]] + $drain(1, null, more: ['check' => null]),
    ],
];
