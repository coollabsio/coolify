<?php

use App\Livewire\Project\Application\General;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = $project->environments()->first() ?? Environment::factory()->create(['project_id' => $project->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'git_repository' => 'https://github.com/coollabsio/compose-app',
        'git_branch' => 'main',
        'base_directory' => '/',
        'docker_compose_location' => '/docker-compose.yml',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx\n",
    ]);
    $this->application->settings->update(['is_container_label_readonly_enabled' => true]);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

test('saving a Compose application without a path change does not read the repository', function (string $action, array $parameters) {
    $gitCommands = [];
    fakeRemoteProcesses(['*' => function ($process) use (&$gitCommands) {
        $script = remoteProcessScript($process);
        if (str_contains($script, 'git ')) {
            $gitCommands[] = $script;
        }

        return Process::result();
    }]);

    Livewire::test(General::class, ['application' => $this->application->fresh()])
        ->set('isContainerLabelEscapeEnabled', ! $this->application->settings->is_container_label_escape_enabled)
        ->call($action, ...$parameters)
        ->assertHasNoErrors();

    expect($gitCommands)->toBe([])
        ->and($this->application->fresh()->docker_compose)->toContain('web');
})->with([
    'save' => ['submit', []],
    'reset labels' => ['resetDefaultLabels', [true]],
]);
