<?php

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;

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
