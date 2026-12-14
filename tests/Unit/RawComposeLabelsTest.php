<?php

use App\Models\Application;
use App\Models\Server;
use App\Models\StandaloneDocker;
use Illuminate\Support\Facades\Process;
use Symfony\Component\Yaml\Yaml;
use Tests\TestCase;

uses(TestCase::class);

function rawComposeLabelsAfterParse(string $labels): mixed
{
    Process::fake();

    $application = new Application;
    $application->uuid = 'raw-labels-app';
    $application->docker_compose_raw = "services:\n  example:\n    image: nginx:alpine\n{$labels}";

    $server = new Server;
    $server->ip = '127.0.0.1';
    $server->user = 'root';
    $destination = new StandaloneDocker;
    $destination->setRelation('server', $server);
    $application->setRelation('destination', $destination);

    $application->oldRawParser();

    return data_get(Yaml::parse($application->docker_compose_raw), 'services.example.labels');
}

it('adds the management labels as keys to map-style labels', function () {
    expect(rawComposeLabelsAfterParse("    labels:\n      example.description: demo\n"))->toBe([
        'example.description' => 'demo',
        'coolify.managed' => 'true',
        'coolify.applicationUuid' => 'raw-labels-app',
        'coolify.type' => 'application',
    ]);
});

it('adds the management labels as entries to list-style labels', function () {
    expect(rawComposeLabelsAfterParse("    labels:\n      - example.description=demo\n"))->toBe([
        'example.description=demo',
        'coolify.managed=true',
        'coolify.applicationUuid=raw-labels-app',
        'coolify.type=application',
    ]);
});

it('adds the management labels to a service without labels', function () {
    expect(rawComposeLabelsAfterParse(''))->toBe([
        'coolify.managed=true',
        'coolify.applicationUuid=raw-labels-app',
        'coolify.type=application',
    ]);
});

it('does not duplicate the management labels when the compose file is parsed again', function () {
    expect(rawComposeLabelsAfterParse("    labels:\n      - coolify.managed=true\n      - coolify.applicationUuid=raw-labels-app\n      - coolify.type=application\n"))->toBe([
        'coolify.managed=true',
        'coolify.applicationUuid=raw-labels-app',
        'coolify.type=application',
    ]);
});
