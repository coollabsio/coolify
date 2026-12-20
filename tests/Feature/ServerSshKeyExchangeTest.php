<?php

use App\Livewire\Server\Security\PostQuantumReadiness;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);
    Storage::fake('ssh-keys');
    config(['constants.ssh.mux_enabled' => false]);

    $team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $this->server->settings->update(['is_reachable' => true, 'is_usable' => true]);
});

afterEach(fn () => Server::flushIdentityMap());

it('stores the SSH server software and key exchange from the debug log of ssh', function () {
    Process::fake(function (PendingProcess $process) {
        return str_contains($process->command, 'LogLevel=DEBUG1')
            ? Process::result(errorOutput: "debug1: Remote protocol version 2.0, remote software version OpenSSH_8.2p1 Ubuntu-4ubuntu0.13\ndebug1: kex: algorithm: curve25519-sha256\n")
            : Process::result(output: "---PRETTY_NAME---\nUbuntu 20.04.6 LTS");
    });

    $this->server->gatherServerMetadata();

    expect($this->server->fresh()->server_metadata)->toMatchArray([
        'os' => 'Ubuntu 20.04.6 LTS',
        'ssh_server_software' => 'OpenSSH_8.2p1',
        'ssh_key_exchange' => 'curve25519-sha256',
    ]);
    Process::assertRan(fn (PendingProcess $process) => str_contains($process->command, 'LogLevel=DEBUG1')
        && strpos($process->command, 'LogLevel=DEBUG1') < strpos($process->command, 'LogLevel=ERROR')
        && ! str_contains($process->command, 'ControlMaster'));
});

it('shows the post-quantum SSH algorithms of a server and offers a post-quantum key only from OpenSSH 10.6', function (string $software, string $keyExchange, bool $updateHint, bool $rotate) {
    $user = User::factory()->create();
    $this->server->team->members()->attach($user, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $this->server->team]);
    $this->server->update(['server_metadata' => ['ssh_server_software' => $software, 'ssh_key_exchange' => $keyExchange]]);

    Livewire::test(PostQuantumReadiness::class, ['server_uuid' => $this->server->uuid])
        ->assertSee([$software, $keyExchange])
        ->{$updateHint ? 'assertSee' : 'assertDontSee'}('Update OpenSSH on the server')
        ->{$rotate ? 'assertSee' : 'assertDontSee'}('Rotate key');
})->with([
    'Ubuntu 20.04' => ['OpenSSH_8.2p1', 'curve25519-sha256', true, false],
    'Debian 13' => ['OpenSSH_10.0p2', 'mlkem768x25519-sha256', false, false],
    'Alpine 3.25' => ['OpenSSH_10.6', 'mlkem768x25519-sha256', false, true],
]);
