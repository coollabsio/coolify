<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Broadcast;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->firstOrCreate(['id' => 0]));

    $this->team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->production = $project->environments()->first() ?? Environment::factory()->create(['project_id' => $project->id]);
    $this->staging = Environment::factory()->create(['project_id' => $project->id]);

    $application = Application::factory()->create([
        'environment_id' => $this->production->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'channeldeployment0000001',
        'status' => 'in_progress',
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'commit' => 'HEAD',
        'pull_request_id' => 0,
    ]);

    $this->channel = Broadcast::getChannels()['deployment.{deploymentUuid}'];
    $this->memberWith = function (Team $team, string $role, ?array $grants = null): User {
        $user = User::factory()->create();
        $team->members()->attach($user->id, ['role' => $role, 'access' => $grants === null ? null : json_encode($grants)]);

        return $user;
    };
});

test('team members can listen to the log channel of a deployment of their team', function () {
    expect(($this->channel)(($this->memberWith)($this->team, 'owner'), 'channeldeployment0000001'))->toBeTrue()
        ->and(($this->channel)(($this->memberWith)($this->team, 'member'), 'channeldeployment0000001'))->toBeTrue();
});

test('a member with a grant on the environment of the application can listen to its deployment', function () {
    $user = ($this->memberWith)($this->team, 'member', [['scope' => 'environment', 'uuid' => $this->production->uuid, 'levels' => ['read']]]);

    expect(($this->channel)($user, 'channeldeployment0000001'))->toBeTrue();
});

test('a member whose grants do not cover the application cannot listen to its deployment', function () {
    $user = ($this->memberWith)($this->team, 'member', [['scope' => 'environment', 'uuid' => $this->staging->uuid, 'levels' => ['root']]]);

    expect(($this->channel)($user, 'channeldeployment0000001'))->toBeFalse();
});

test('the owner of another team cannot listen to the deployment', function () {
    $user = ($this->memberWith)(Team::factory()->create(), 'owner');

    expect(($this->channel)($user, 'channeldeployment0000001'))->toBeFalse();
});

test('an unknown deployment cannot be listened to', function () {
    expect(($this->channel)(($this->memberWith)($this->team, 'owner'), 'unknowndeployment000001'))->toBeFalse();
});
