<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\LocalFileVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;

uses(RefreshDatabase::class);

beforeEach(function () {
    Bus::fake();

    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->first();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
    ]);
});

/**
 * The table allows one row for each target, so each file gets its own row in turn.
 *
 * @return array<string, bool>
 */
function readOnlyStatesOfMountsAtSameTarget(Application $application, string $compose): array
{
    $application->update(['docker_compose_raw' => $compose]);
    $workdir = $application->workdir();

    return collect(['a.conf', 'b.conf'])->mapWithKeys(function (string $file) use ($application, $workdir) {
        $application->fileStorages()->delete();
        $storage = LocalFileVolume::create([
            'fs_path' => "{$workdir}/{$file}",
            'mount_path' => '/etc/config',
            'resource_type' => $application->getMorphClass(),
            'resource_id' => $application->id,
            'is_host_file' => true,
        ]);

        return [$file => $storage->isReadOnlyVolume()];
    })->all();
}

it('uses the read-only flag of the mount with the same source when two services mount files at one target', function (string $compose, array $expected) {
    expect(readOnlyStatesOfMountsAtSameTarget($this->application, $compose))->toBe($expected);
})->with([
    'short syntax, first read-only' => [
        "services:\n  first:\n    image: nginx\n    volumes:\n      - ./a.conf:/etc/config:ro\n  second:\n    image: nginx\n    volumes:\n      - ./b.conf:/etc/config\n",
        ['a.conf' => true, 'b.conf' => false],
    ],
    'short syntax, second read-only' => [
        "services:\n  first:\n    image: nginx\n    volumes:\n      - ./a.conf:/etc/config\n  second:\n    image: nginx\n    volumes:\n      - ./b.conf:/etc/config:ro\n",
        ['a.conf' => false, 'b.conf' => true],
    ],
    'long syntax, first read-only' => [
        "services:\n  first:\n    image: nginx\n    volumes:\n      - type: bind\n        source: ./a.conf\n        target: /etc/config\n        read_only: true\n  second:\n    image: nginx\n    volumes:\n      - type: bind\n        source: ./b.conf\n        target: /etc/config\n",
        ['a.conf' => true, 'b.conf' => false],
    ],
]);
