<?php

use App\Enums\ProcessStatus;
use App\Livewire\Project\Service\Heading as ServiceHeading;
use App\Livewire\Project\Service\ResourceCard;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Str;
use Livewire\Livewire;
use Spatie\Activitylog\Models\Activity;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['id' => 0]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'admin']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Status Project',
        'team_id' => $this->team->id,
    ]);
    $environment = $project->environments()->first();

    $this->service = Service::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Status Service',
        'environment_id' => $environment->id,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => 'services: {}',
    ]);

    $this->runningApp = ServiceApplication::create(['name' => 'web', 'service_id' => $this->service->id]);
    $this->runningApp->forceFill(['status' => 'running:healthy'])->save();
    $this->exitedApp = ServiceApplication::create(['name' => 'worker', 'service_id' => $this->service->id]);
    $this->exitedApp->forceFill(['status' => 'exited'])->save();

    $this->parameters = [
        'project_uuid' => $project->uuid,
        'environment_uuid' => $environment->uuid,
        'service_uuid' => $this->service->uuid,
    ];
});

test('the heading shows the status of the selected service resource', function () {
    $service = $this->service->fresh();
    expect($service->status)->not->toBe($this->exitedApp->status);

    Livewire::test(ServiceHeading::class, [
        'service' => $service,
        'parameters' => $this->parameters + ['stack_service_uuid' => $this->exitedApp->uuid],
        'query' => [],
    ])
        ->assertSee('Exited')
        ->assertDontSee('Degraded');
});

test('the heading shows the service status when no resource is selected', function () {
    Livewire::test(ServiceHeading::class, [
        'service' => $this->service->fresh(),
        'parameters' => $this->parameters,
        'query' => [],
    ])
        ->assertSee('Degraded');
});

test('a compose resource row shows the new status when the service status changes', function () {
    $component = Livewire::test(ResourceCard::class, [
        'service' => $this->service->fresh(),
        'resource' => $this->exitedApp->fresh(),
        'parameters' => $this->parameters,
    ])->assertSee('Exited');

    $this->exitedApp->forceFill(['status' => 'running:healthy'])->save();

    $component->dispatch("echo-private:team.{$this->team->id},ServiceStatusChanged")
        ->assertSee('Running')
        ->assertDontSee('Exited');
});

test('a second start of a service is refused while the first one runs', function () {
    Process::fake();
    Activity::create(['log_name' => 'default', 'description' => '[]', 'properties' => ['type_uuid' => $this->service->uuid, 'status' => ProcessStatus::IN_PROGRESS->value]]);

    Livewire::test(ServiceHeading::class, ['service' => $this->service, 'parameters' => $this->parameters, 'query' => []])
        ->call('start')
        ->assertDispatched('error', 'There is a deployment in progress.');

    expect(Activity::query()->count())->toBe(1);
});
