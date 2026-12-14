<?php

use App\Jobs\CleanupOrphanedPreviewContainersJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.test']);

    $team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $team->id,
        'ip' => '10.0.0.5',
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->application = Application::factory()->create([
        'environment_id' => ($project->environments()->first() ?? Environment::factory()->create(['project_id' => $project->id]))->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
});

it('removes the container of a closed pull request when labels of its image name another pull request', function (string $forgedLabels) {
    ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 7,
        'pull_request_html_url' => 'https://example.com/pull/7',
    ]);
    $uuid = $this->application->uuid;
    $container = json_encode([
        'ID' => 'pr-42',
        'Names' => "{$uuid}-pr-42",
        'Labels' => "{$forgedLabels},coolify.applicationUuid={$uuid},coolify.pullRequestId=42,coolify.managed=true",
    ]);
    fakeRemoteProcesses(['*docker ps -a --filter*' => Process::result(output: $container)]);

    (new CleanupOrphanedPreviewContainersJob)->handle();

    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), 'docker rm -f '.escapeshellarg("{$uuid}-pr-42")));
})->with([
    'key that ends with the label' => ['a.coolify.pullRequestId=0'],
    'value with a comma' => ['a=x,coolify.pullRequestId=0'],
    'label of an open pull request' => ['a=x,coolify.pullRequestId=7'],
]);
