<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

/**
 * A Compose volume with only a container path is an anonymous volume. New resources (compose_parsing_version 6) keep
 * it as written. Older resources mount the directory of the server with the same path, and keep that mount.
 */
beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    config(['constants.ssh.mux_enabled' => false]);
    Bus::fake();
    Queue::fake();
    Process::fake(['*' => Process::result(output: '')]);

    $team = Team::factory()->create();
    $server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $this->destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->environment = $project->environments()->first()
        ?? Environment::factory()->create(['project_id' => $project->id]);
});

/**
 * @return array{parse: Closure(): array<int, mixed>, owner: Closure(): mixed, uuid: string}
 */
function anonymousVolumeResource(string $kind, string $volumes, ?string $parsingVersion = null): array
{
    $attributes = [
        'docker_compose_raw' => "services:\n  probe:\n    image: alpine:3.22\n    volumes:\n{$volumes}",
        'environment_id' => test()->environment->id,
        'destination_id' => test()->destination->id,
        'destination_type' => test()->destination->getMorphClass(),
    ];
    $resource = $kind === 'service'
        ? Service::factory()->create([...$attributes, 'server_id' => test()->destination->server_id])->fresh()
        : Application::factory()->create([...$attributes, 'build_pack' => 'dockercompose'])->fresh();
    if ($parsingVersion !== null) {
        $resource->update(['compose_parsing_version' => $parsingVersion]);
    }
    $parser = $kind === 'service' ? 'serviceParser' : 'applicationParser';

    return [
        'uuid' => $resource->uuid,
        'owner' => fn () => $kind === 'service' ? $resource->fresh()->applications()->firstOrFail() : $resource->fresh(),
        'parse' => function () use ($parser, $resource) {
            $fresh = $resource->fresh();
            $parsed = $parser($fresh)->toArray();
            test()->warnings = $fresh->composeVolumeWarnings();

            return array_values($parsed['services']['probe']['volumes']);
        },
    ];
}

it('keeps a volume with only a container path anonymous', function (string $kind, string $path) {
    ['parse' => $parse, 'owner' => $owner] = anonymousVolumeResource($kind, "      - {$path}\n");

    expect($parse())->toBe([$path])
        ->and($parse())->toBe([$path])
        ->and($owner()->fileStorages()->count())->toBe(0)
        ->and($owner()->persistentStorages()->count())->toBe(0)
        ->and(test()->warnings)->toBe([]);
})->with(['application', 'service'])->with(['/data', '/srv/m/', '/tmp']);

it('warns when an anonymous volume hides the Docker socket', function (string $kind, string $volume, string|array $expected) {
    ['parse' => $parse, 'owner' => $owner] = anonymousVolumeResource($kind, $volume, '6');

    expect($parse())->toBe([$expected])
        ->and($parse())->toBe([$expected])
        ->and($owner()->fileStorages()->count())->toBe(0)
        ->and($owner()->persistentStorages()->count())->toBe(0)
        ->and(test()->warnings)->toBe(['The volume /var/run/docker.sock has no host path, so the container does not get the Docker socket of the server. To mount it, use /var/run/docker.sock:/var/run/docker.sock.']);
})->with(['application', 'service'])->with([
    'short syntax' => ["      - /var/run/docker.sock\n", '/var/run/docker.sock'],
    'long syntax' => ["      - type: volume\n        target: /var/run/docker.sock\n", ['type' => 'volume', 'target' => '/var/run/docker.sock']],
]);

it('keeps an explicit Docker socket bind without a warning', function (string $kind) {
    $bind = '/var/run/docker.sock:/var/run/docker.sock';
    ['parse' => $parse] = anonymousVolumeResource($kind, "      - {$bind}\n", '6');

    expect($parse())->toBe([$bind])
        ->and(test()->warnings)->toBe([]);
})->with(['application', 'service']);

it('keeps a container path with a variable anonymous, at the value of the variable', function (string $kind, string $volume, string $path) {
    ['parse' => $parse, 'owner' => $owner] = anonymousVolumeResource($kind, $volume);

    $parsed = $parse()[0];

    expect(is_array($parsed) ? $parsed['target'] : $parsed)->toBe($path)
        ->and($owner()->fileStorages()->count())->toBe(0)
        ->and($owner()->persistentStorages()->count())->toBe(0);
})->with(['application', 'service'])->with([
    'part of the path' => ["      - '/data/\${FOLDER:-files}'\n", '/data/files'],
    'whole path' => ["      - '\${DATA_PATH:-/data}'\n", '/data'],
    'long syntax' => ["      - type: volume\n        target: '\${DATA_PATH:-/data}'\n", '/data'],
]);

it('keeps a mount that gets its host path from a variable', function (string $kind) {
    ['parse' => $parse] = anonymousVolumeResource($kind, "      - '\${SOURCE:-/host}:/data'\n");

    expect($parse())->toBe(['${SOURCE:-/host}:/data']);
})->with(['application', 'service']);

it('keeps long-syntax volumes without a source anonymous and separate', function (string $kind) {
    ['parse' => $parse, 'owner' => $owner] = anonymousVolumeResource(
        $kind,
        "      - type: volume\n        target: /data\n      - type: volume\n        target: /cache\n"
    );

    expect($parse())->toBe([
        ['type' => 'volume', 'target' => '/data'],
        ['type' => 'volume', 'target' => '/cache'],
    ])->and($owner()->persistentStorages()->count())->toBe(0);
})->with(['application', 'service']);

it('keeps an application volume anonymous when another service binds the same path', function (bool $bindFirst) {
    ['owner' => $owner] = anonymousVolumeResource('application', "      - /data\n");
    $application = $owner();
    $anonymous = "  probe:\n    image: alpine:3.22\n    volumes: [/data]\n";
    $bind = "  other:\n    image: alpine:3.22\n    volumes: [/data:/data]\n";
    $application->update(['docker_compose_raw' => "services:\n".($bindFirst ? $bind.$anonymous : $anonymous.$bind)]);

    for ($pass = 0; $pass < 2; $pass++) {
        $services = applicationParser($application->refresh())->toArray()['services'];

        expect($services['probe']['volumes'])->toBe(['/data'])
            ->and($services['other']['volumes'])->toBe(['/data:/data'])
            ->and($application->composeVolumeWarnings())->toBe([]);
    }
})->with(['bind first' => true, 'anonymous first' => false]);

it('keeps the mount of a volume with only a container path in an older resource', function (string $kind, string $version, string $path, string $mount, int $storages) {
    ['parse' => $parse, 'owner' => $owner] = anonymousVolumeResource($kind, "      - {$path}\n", $version);

    expect($parse())->toBe([$mount])
        ->and($parse())->toBe([$mount])
        ->and($owner()->fileStorages()->count())->toBe($storages)
        ->and(test()->warnings)->toBe([]);
})->with(['application', 'service'])->with(['3', '4', '5'])->with([
    'directory' => ['/data', '/data:/data', 1],
    'Docker socket' => ['/var/run/docker.sock', '/var/run/docker.sock:/var/run/docker.sock', 0],
]);

it('keeps the shared volume of long-syntax volumes without a source in an older resource', function (string $kind) {
    ['parse' => $parse, 'owner' => $owner, 'uuid' => $uuid] = anonymousVolumeResource($kind, "      - type: volume\n        target: /data\n", '5');

    expect($parse()[0]['source'])->toBe("{$uuid}_")
        ->and($owner()->persistentStorages()->pluck('name')->all())->toBe(["{$uuid}_"]);
})->with(['application', 'service']);

it('refuses shell characters in a volume with only a container path', function (string $kind) {
    ['parse' => $parse] = anonymousVolumeResource($kind, "      - '/data;id'\n");

    expect($parse)->toThrow(Exception::class, 'Invalid Docker volume definition');
})->with(['application', 'service']);
