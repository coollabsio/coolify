<?php

use App\Livewire\Project\Service\FileStorage;
use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Process;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Bus::fake();
    Process::fake();
    InstanceSettings::forceCreate(['id' => 0]);

    $team = Team::factory()->create();
    $owner = User::factory()->create();
    $team->members()->attach($owner, ['role' => 'owner']);
    $this->actingAs($owner);
    session(['currentTeam' => $team]);

    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = $server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $application = Application::factory()->create([
        'environment_id' => $project->environments()->firstOrFail()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    $this->fileMount = LocalFileVolume::create([
        'fs_path' => '/data/app/.env',
        'mount_path' => '/app/.env',
        'content' => 'loaded',
        'is_directory' => false,
        'is_based_on_git' => false,
        'resource_id' => $application->id,
        'resource_type' => $application->getMorphClass(),
    ]);
});

it('does not save content that changed elsewhere after the load', function (string $action) {
    $component = Livewire::test(FileStorage::class, ['fileStorage' => $this->fileMount])
        ->set('content', 'edited in the stale pane');

    LocalFileVolume::findOrFail($this->fileMount->id)->update(['content' => 'saved through the API']);

    $component->call($action)
        ->assertDispatched('error')
        ->assertNotDispatched('success')
        ->assertSet('content', 'saved through the API');

    expect($this->fileMount->fresh()->content)->toBe('saved through the API');
})->with(['submit', 'instantSave']);
