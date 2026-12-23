<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\EnvironmentConfigLink;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

/*
 * Actions of the Svelte resource pages on a resource that coolify.json manages, with the rules of Livewire:
 * the deployment of a managed Docker Compose application loads its Compose file (Application\Heading), and
 * the settings of the environment variables section need `update` (EnvironmentVariable\All).
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    $this->fx = projectConfigFixture();
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    EnvironmentConfigLink::factory()->create(['environment_id' => $this->fx['environment']->id, 'mode' => 'git', 'branch' => 'main', 'file_path' => 'coolify.json']);
    $this->createApplication = fn (array $attributes) => ManagedResources::whileApplying(fn () => Application::factory()->create([
        'ports_exposes' => '3000',
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id, 'destination_type' => $this->fx['destination']->getMorphClass(),
        ...$attributes,
    ]));
    $this->deploy = fn (Application $application) => $this->postJson(route('resource.layout.action', ['type' => 'application', 'uuid' => $application->uuid, 'action' => 'deploy']));
    $this->saveSetting = fn (Application $application) => $this->postJson(route('project.application.environment-variables.settings', [
        'project_uuid' => $this->fx['project']->uuid,
        'environment_uuid' => $this->fx['environment']->uuid,
        'application_uuid' => $application->uuid,
    ]), ['setting' => 'is_env_sorting_enabled', 'value' => true]);
    $this->actingAs($this->fx['user']);
});

it('queues a deployment of a managed Docker Compose application before its Compose file is loaded', function () {
    $application = ($this->createApplication)(['name' => 'stack', 'config_key' => 'stack', 'build_pack' => 'dockercompose', 'docker_compose_raw' => null]);

    ($this->deploy)($application)
        ->assertOk()
        ->assertJsonPath('live.needsComposeFile', false)
        ->assertJsonPath('redirect', fn ($redirect) => filled($redirect));

    expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->count())->toBe(1);
});

it('does not queue a deployment of an unmanaged Docker Compose application before its Compose file is loaded', function () {
    $application = ($this->createApplication)(['name' => 'manual', 'build_pack' => 'dockercompose', 'docker_compose_raw' => null]);

    ($this->deploy)($application)
        ->assertOk()
        ->assertJsonPath('live.needsComposeFile', true)
        ->assertJsonPath('toasts.0.description', 'Please load a Compose file first.');

    expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->count())->toBe(0);
});

it('does not save an environment variable setting of a managed application', function () {
    $application = ($this->createApplication)(['name' => 'api', 'config_key' => 'api']);
    $application->settings->forceFill(['is_env_sorting_enabled' => false])->saveQuietly();

    ($this->saveSetting)($application)->assertForbidden();

    expect($application->settings()->first()->is_env_sorting_enabled)->toBeFalse();
});

it('saves an environment variable setting of an unmanaged application', function () {
    $application = ($this->createApplication)(['name' => 'manual']);
    $application->settings->forceFill(['is_env_sorting_enabled' => false])->saveQuietly();

    ($this->saveSetting)($application)->assertOk();

    expect($application->settings()->first()->is_env_sorting_enabled)->toBeTrue();
});
