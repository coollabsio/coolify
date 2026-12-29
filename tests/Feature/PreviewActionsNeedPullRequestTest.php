<?php

use App\Livewire\Project\Application\Previews;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

/** Number 0 stands for the production deployment, so no preview action of either interface can use it. */
beforeEach(function () {
    $this->withoutVite();
    Queue::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);

    $server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = $project->environments()->firstOrFail();
    $this->application = Application::factory()->create([
        'build_pack' => 'dockerimage',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->path = route('project.application.preview-deployments', [
        'project_uuid' => $project->uuid,
        'environment_uuid' => $environment->uuid,
        'application_uuid' => $this->application->uuid,
    ]);
    $this->runsContainerOf = fn (string $name, int $pullRequestId) => fakeRemoteProcesses(['*docker ps*' => Process::result(output: json_encode([
        'Names' => $name,
        'State' => 'running',
        'Labels' => "coolify.managed=true,coolify.applicationId={$this->application->id},coolify.pullRequestId={$pullRequestId}",
    ]))]);
    ($this->runsContainerOf)('production-container', 0);
});

function assertNoPreviewActionHappened(): void
{
    foreach (['docker stop', 'docker rm', 'docker stack rm'] as $command) {
        Process::assertNotRan(fn ($process) => str_contains(remoteProcessScript($process), $command));
    }
    expect(ApplicationPreview::count())->toBe(0)->and(ApplicationDeploymentQueue::count())->toBe(0);
}

it('refuses a preview action of the Svelte page without a pull request', function (string $action, array $input) {
    $response = $this->postJson("{$this->path}/{$action}", $input)->assertOk();

    expect($response->getContent())->toContain('The pull request number must be at least 1.')->not->toContain('"success"');
    assertNoPreviewActionHappened();
})->with([
    'stop' => ['stop', ['pullRequestId' => 0]],
    'stop with a negative number' => ['stop', ['pullRequestId' => -1]],
    'add' => ['add', ['pullRequestId' => 0, 'htmlUrl' => 'https://github.com/example/repository/pull/0']],
    'add and deploy' => ['add', ['pullRequestId' => 0, 'htmlUrl' => 'https://github.com/example/repository/pull/0', 'deploy' => true]],
    'deploy' => ['deploy', ['pullRequestId' => 0]],
    'deploy without cache' => ['deploy', ['pullRequestId' => 0, 'forceRebuild' => true]],
]);

it('refuses a preview action of the Livewire page without a pull request', function (string $action, array $arguments) {
    Livewire::test(Previews::class, ['application' => $this->application])
        ->call($action, ...$arguments)
        ->assertDispatched('error')
        ->assertNotDispatched('success');

    assertNoPreviewActionHappened();
})->with([
    'stop' => ['stop', [0]],
    'add' => ['add', [0, 'https://github.com/example/repository/pull/0']],
    'deploy' => ['deploy', [0, 'https://github.com/example/repository/pull/0']],
]);

it('still stops the preview of a pull request from the Svelte page', function () {
    ($this->runsContainerOf)('preview-container', 7);

    $this->postJson("{$this->path}/stop", ['pullRequestId' => 7])->assertOk();

    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), 'docker rm -f preview-container'));
});
