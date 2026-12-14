<?php

use App\Livewire\Project\Shared\EnvironmentVariable\All;
use App\Livewire\SharedVariables\Environment\Show as EnvironmentShow;
use App\Livewire\SharedVariables\Project\Show as ProjectShow;
use App\Livewire\SharedVariables\Server\Show as ServerShow;
use App\Livewire\SharedVariables\Team\Index as TeamIndex;
use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
});

afterEach(function () {
    request()->setRouteResolver(fn () => null);
});

test('removing resource variables in the developer view records an audit event for each', function () {
    $destination = StandaloneDocker::where('server_id', $this->server->id)->first()
        ?? StandaloneDocker::factory()->create(['server_id' => $this->server->id, 'network' => 'coolify-test']);
    $application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => StandaloneDocker::class,
        'build_pack' => 'dockerfile',
    ]);
    foreach (['KEEP_ME', 'REMOVE_ME'] as $key) {
        EnvironmentVariable::create([
            'key' => $key,
            'value' => 'value',
            'resourceable_type' => Application::class,
            'resourceable_id' => $application->id,
        ]);
    }

    Livewire::test(All::class, ['resource' => $application, 'type' => 'application'])
        ->set('variables', 'KEEP_ME=value')
        ->set('variablesPreview', "KEEP_ME=value\nREMOVE_ME=value")
        ->call('submit');

    expect(EnvironmentVariable::query()->where('resourceable_id', $application->id)->where('is_preview', false)->pluck('key')->all())
        ->toBe(['KEEP_ME'])
        ->and(AuditEvent::query()->where('event', 'ui.environment_variable.deleted')->get()
            ->map(fn (AuditEvent $event) => [$event->team_id, $event->metadata['environment_variable_name'] ?? null])->all())
        ->toBe([[$this->team->id, 'REMOVE_ME']]);
});

test('removing shared variables in the developer view records an audit event for each', function (string $scope) {
    [$component, $parameters, $type, $owner] = match ($scope) {
        'team' => [TeamIndex::class, [], 'team', $this->team],
        'project' => [ProjectShow::class, ['project_uuid' => $this->project->uuid], 'project', $this->project],
        'environment' => [EnvironmentShow::class, ['project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid], 'environment', $this->environment],
        'server' => [ServerShow::class, ['server_uuid' => $this->server->uuid], 'server', $this->server],
    };
    foreach (['KEEP_ME', 'REMOVE_ME'] as $key) {
        SharedEnvironmentVariable::create([
            'key' => $key,
            'value' => 'value',
            'type' => $type,
            'team_id' => $this->team->id,
            "{$type}_id" => $owner->id,
        ]);
    }

    Livewire::test($component, $parameters)
        ->set('variables', 'KEEP_ME=value')
        ->call('submit')
        ->assertHasNoErrors();

    expect($owner->environment_variables()->where('key', 'REMOVE_ME')->exists())->toBeFalse()
        ->and(AuditEvent::query()->where('event', 'ui.shared_environment_variable.deleted')->get()
            ->map(fn (AuditEvent $event) => [$event->team_id, $event->metadata['shared_environment_variable_name'] ?? null])->all())
        ->toBe([[$this->team->id, 'REMOVE_ME']]);
})->with(['team', 'project', 'environment', 'server']);
