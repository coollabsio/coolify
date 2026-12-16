<?php

use App\Livewire\Project\Application\General;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    $this->user = $user;
    session(['currentTeam' => $team]);

    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'build-options-api-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
        'team_id' => $team->id,
    ]);
    $this->bearerToken = $token->getKey().'|'.$plainTextToken;

    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
    ])->fresh();
});

test('API saves custom Docker build options and returns them', function () {
    $options = '--cache-from type=registry,ref=registry.example.com/app:{{COOLIFY_RESOURCE_UUID}} --cache-to type=inline';

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['custom_docker_build_options' => $options])
        ->assertOk();

    expect($this->application->fresh()->custom_docker_build_options)->toBe($options);
    $this->withToken($this->bearerToken)
        ->getJson("/api/v1/applications/{$this->application->uuid}")
        ->assertOk()
        ->assertJsonPath('custom_docker_build_options', $options);
});

test('API rejects custom Docker build options that Coolify does not support', function (string $options, string $message) {
    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['custom_docker_build_options' => $options])
        ->assertUnprocessable()
        ->assertJsonPath('errors.custom_docker_build_options.0', fn (string $error) => str_contains($error, $message));

    expect($this->application->fresh()->custom_docker_build_options)->toBeNull();
})->with([
    'option that Coolify sets' => ['--tag other:latest', 'The option --tag is not supported'],
    'unknown placeholder' => ['--label a={{APP_KEY}}', 'Unknown placeholder {{APP_KEY}}'],
]);

test('the application settings page saves valid custom Docker build options and rejects others', function () {
    $this->actingAs($this->user);

    Livewire::test(General::class, ['application' => $this->application])
        ->set('customDockerBuildOptions', '--tag other:latest')
        ->call('submit');
    expect($this->application->fresh()->custom_docker_build_options)->toBeNull();

    Livewire::test(General::class, ['application' => $this->application])
        ->set('customDockerBuildOptions', ' --pull --label branch={{COOLIFY_BRANCH}} ')
        ->call('submit')
        ->assertHasNoErrors();
    expect($this->application->fresh()->custom_docker_build_options)->toBe('--pull --label branch={{COOLIFY_BRANCH}}');
});
