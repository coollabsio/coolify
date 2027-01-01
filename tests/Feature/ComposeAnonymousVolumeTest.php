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
 * A Compose volume with only a container path is an anonymous volume. It must not mount the directory of the
 * server with the same path. A resource that an older version gave that directory keeps it until the user deletes
 * the storage entry, so its data does not move.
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
function anonymousVolumeResource(string $kind, string $volumes): array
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
})->with(['application', 'service'])->with(['/data', '/srv/m/', '/tmp', '/var/run/docker.sock']);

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

it('keeps the saved host directory with a warning until its storage entry is deleted', function (string $kind, string $path) {
    ['parse' => $parse, 'owner' => $owner] = anonymousVolumeResource($kind, "      - {$path}\n");
    $parse();
    if ($kind === 'application') {
        // Older versions wrote the bind into the generated Compose file.
        $owner()->update(['docker_compose' => "services:\n  probe:\n    volumes: ['/data:{$path}']\n"]);
    }
    $storage = $owner()->fileStorages()->create(['fs_path' => '/data', 'mount_path' => $path, 'is_directory' => true]);

    for ($pass = 0; $pass < 2; $pass++) {
        expect($parse())->toBe(["/data:{$path}"])
            ->and(implode("\n", test()->warnings))->toContain('/data');
    }

    $storage->delete();

    expect($parse())->toBe([$path])
        ->and(test()->warnings)->toBe([])
        ->and($owner()->fileStorages()->count())->toBe(0);
})->with(['application', 'service'])->with(['/data', '/data/']);

it('warns how to switch from a saved named volume to anonymous volumes', function (string $kind) {
    ['parse' => $parse, 'owner' => $owner, 'uuid' => $uuid] = anonymousVolumeResource($kind, "      - type: volume\n        target: /data\n");
    $parse();
    $storage = $owner()->persistentStorages()->create(['name' => "{$uuid}_", 'mount_path' => '/data']);

    expect($parse()[0]['source'])->toBe("{$uuid}_")
        ->and(implode("\n", test()->warnings))->toContain("{$uuid}_", 'separate anonymous volumes', 'Persistent Storage', 'redeploy');

    $storage->delete();

    expect($parse())->toBe([['type' => 'volume', 'target' => '/data']])
        ->and(test()->warnings)->toBe([]);
})->with(['application', 'service']);

it('refuses shell characters in a volume with only a container path', function (string $kind) {
    ['parse' => $parse] = anonymousVolumeResource($kind, "      - '/data;id'\n");

    expect($parse)->toThrow(Exception::class, 'Invalid Docker volume definition');
})->with(['application', 'service']);
