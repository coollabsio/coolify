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
use Livewire\Exceptions\MethodNotFoundException;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'is_dns_validation_enabled' => false]);
    config(['constants.ssh.mux_enabled' => false, 'app.maintenance.store' => 'array']);
    Process::fake();

    $this->team = Team::factory()->create();
    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $this->application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $this->team->id])->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
        'fqdn' => 'https://app.example.com',
        'ports_exposes' => '80',
    ])->fresh();
});

test('a read-only member cannot run the domain checks of the General page', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    $domains = implode(',', array_map(fn (int $index): string => "https://host-{$index}.example.com", range(1, 500)));

    expect(fn () => Livewire::test(General::class, ['application' => $this->application])
        ->set('fqdn', $domains)
        ->call('checkFqdns'))
        ->toThrow(MethodNotFoundException::class);
    expect($this->application->fresh()->fqdn)->toBe('https://app.example.com');
});
