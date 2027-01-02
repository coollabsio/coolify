<?php

use App\Actions\Application\StopApplicationPreview;
use App\Jobs\DeleteResourceJob;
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

/** Number 0 stands for the production deployment, so no preview action can use it. */
beforeEach(function () {
    $this->withoutVite();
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
    $this->application = Application::factory()->create([
        'build_pack' => 'dockerfile',
        'environment_id' => $project->environments()->firstOrFail()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->application->persistentStorages()->create([
        'name' => 'production-data',
        'mount_path' => '/data',
        'is_preview_suffix_enabled' => true,
    ]);

    $container = json_encode([
        'Names' => 'production-container',
        'State' => 'running',
        'Labels' => "coolify.managed=true,coolify.applicationId={$this->application->id},coolify.pullRequestId=0",
    ]);
    fakeRemoteProcesses(['*docker ps*' => Process::result(output: $container)]);
});

function assertProductionWasNotTouched(): void
{
    foreach (['docker stop', 'docker rm', 'docker volume rm', 'docker stack rm'] as $command) {
        Process::assertNotRan(fn ($process) => str_contains(remoteProcessScript($process), $command));
    }
}

it('does not stop production from the previews page', function (int $pullRequestId) {
    Livewire::test(Previews::class, ['application' => $this->application])
        ->call('stop', $pullRequestId)
        ->assertDispatched('error')
        ->assertNotDispatched('success');

    assertProductionWasNotTouched();
})->with(['zero' => 0, 'negative' => -1]);

it('does not add or deploy a preview without a pull request', function (string $action) {
    Queue::fake();

    Livewire::test(Previews::class, ['application' => $this->application])
        ->call($action, 0, 'https://github.com/example/repository/pull/0')
        ->assertDispatched('error');

    expect(ApplicationPreview::count())->toBe(0)
        ->and(ApplicationDeploymentQueue::count())->toBe(0);
})->with(['add', 'deploy', 'add_and_deploy', 'force_deploy_without_cache']);

it('keeps production when an old preview without a pull request stops or is deleted', function (Closure $action) {
    $preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 0,
        'pull_request_html_url' => '',
    ]);

    $action($preview);

    assertProductionWasNotTouched();
})->with([
    'stop' => [fn (ApplicationPreview $preview) => StopApplicationPreview::run($preview)],
    'delete' => [function (ApplicationPreview $preview) {
        (new DeleteResourceJob($preview))->handle();
        expect(ApplicationPreview::withTrashed()->count())->toBe(0);
    }],
]);

it('still stops the preview of a pull request', function () {
    $container = json_encode([
        'Names' => 'preview-container',
        'State' => 'running',
        'Labels' => "coolify.managed=true,coolify.applicationId={$this->application->id},coolify.pullRequestId=7",
    ]);
    fakeRemoteProcesses(['*docker ps*' => Process::result(output: $container)]);

    Livewire::test(Previews::class, ['application' => $this->application])->call('stop', 7)->assertDispatched('success');

    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), 'docker rm -f preview-container'));
});
