<?php

use App\Jobs\VolumeBackupJob;
use App\Models\Application;
use App\Models\EnvironmentConfigLink;
use App\Models\LocalPersistentVolume;
use App\Models\ScheduledVolumeBackup;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia;

/*
 * Storage backups of a resource that coolify.json manages stay editable in the Svelte UI
 * (Web\Resource\VolumeBackups\VolumeBackupController checks `manageBackups`, like Livewire).
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    $this->fx = projectConfigFixture();
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    EnvironmentConfigLink::factory()->create(['environment_id' => $this->fx['environment']->id, 'mode' => 'git', 'branch' => 'main', 'file_path' => 'coolify.json']);
    $this->managed = ManagedResources::whileApplying(fn () => Application::factory()->create([
        'name' => 'api', 'config_key' => 'api', 'ports_exposes' => '3000', 'static_image' => 'nginx:alpine',
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id, 'destination_type' => $this->fx['destination']->getMorphClass(),
    ]));
    $this->volume = ManagedResources::whileApplying(fn () => LocalPersistentVolume::create([
        'name' => 'data', 'mount_path' => '/data',
        'resource_id' => $this->managed->id, 'resource_type' => $this->managed->getMorphClass(),
    ]));
    $this->parameters = [
        'project_uuid' => $this->fx['project']->uuid,
        'environment_uuid' => $this->fx['environment']->uuid,
        'application_uuid' => $this->managed->uuid,
    ];
});

it('creates, saves, and runs a storage backup schedule of a managed application', function () {
    $this->actingAs($this->fx['user']);

    $this->postJson(route('project.application.backup.create', $this->parameters), [
        'targetKey' => 'volume:'.$this->volume->id,
        'frequency' => 'daily',
    ])->assertOk()->assertJsonPath('redirect', fn ($redirect) => filled($redirect));
    $backup = ScheduledVolumeBackup::query()->sole();

    $this->get(route('project.application.backup.show', [...$this->parameters, 'backup_uuid' => $backup->uuid]))
        ->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->where('schedule.canUpdate', true));

    $this->postJson(route('project.application.backup.run', [...$this->parameters, 'backup_uuid' => $backup->uuid]))->assertOk();
    Queue::assertPushed(VolumeBackupJob::class);
});

it('does not let a member create a storage backup schedule of a managed application', function () {
    $member = User::factory()->create();
    $this->fx['team']->members()->attach($member->id, ['role' => 'member']);
    $this->actingAs($member);

    $this->postJson(route('project.application.backup.create', $this->parameters), [
        'targetKey' => 'volume:'.$this->volume->id,
        'frequency' => 'daily',
    ])->assertForbidden();

    expect(ScheduledVolumeBackup::query()->count())->toBe(0);
});
