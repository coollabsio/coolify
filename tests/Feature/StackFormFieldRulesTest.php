<?php

use App\Livewire\Project\Service\StackForm;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = $server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);

    $this->service = Service::factory()->create([
        'docker_compose_raw' => "services:\n  drizzle:\n    image: ghcr.io/drizzle-team/gateway:latest\n",
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'environment_id' => $project->environments()->firstOrFail()->id,
    ]);
    $this->service->forceFill(['connect_to_docker_network' => false])->saveQuietly();
    ServiceApplication::create([
        'uuid' => (string) Str::uuid(),
        'service_id' => $this->service->id,
        'name' => 'drizzle',
        'image' => 'ghcr.io/drizzle-team/gateway:latest',
    ]);
    $this->service->environment_variables()->create(['key' => 'SERVICE_PASSWORD_DRIZZLE', 'value' => 'drizzle-master-secret']);

    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
});

it('ignores validation rules that the browser sends for an extra field', function () {
    Livewire::test(StackForm::class, ['service' => $this->service])
        ->set('fields.SERVICE_PASSWORD_DRIZZLE.rules', 'declined')
        ->set('fields.SERVICE_PASSWORD_DRIZZLE.value', 'new-master-secret')
        ->call('submit');

    expect($this->service->environment_variables()->where('key', 'SERVICE_PASSWORD_DRIZZLE')->value('value'))
        ->toBe('new-master-secret');
});

it('ignores validation rules of an extra field that the browser adds', function () {
    Livewire::test(StackForm::class, ['service' => $this->service])
        ->set('fields.INJECTED', ['key' => 'INJECTED', 'value' => 'x', 'rules' => 'required|declined'])
        ->set('name', 'renamed')
        ->call('submit');

    expect($this->service->fresh()->name)->toBe('renamed');
});

it('keeps the template rules of an extra field that the browser marks as locked', function () {
    Livewire::test(StackForm::class, ['service' => $this->service])
        ->set('fields.SERVICE_PASSWORD_DRIZZLE.isLocked', true)
        ->set('fields.SERVICE_PASSWORD_DRIZZLE.value', '')
        ->set('name', 'renamed')
        ->call('submit');

    expect($this->service->fresh()->name)->not->toBe('renamed')
        ->and($this->service->environment_variables()->where('key', 'SERVICE_PASSWORD_DRIZZLE')->value('value'))
        ->toBe('drizzle-master-secret');
});
