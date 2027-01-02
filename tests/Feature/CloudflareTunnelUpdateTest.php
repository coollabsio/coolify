<?php

use App\Actions\Server\ConfigureCloudflared;
use App\Jobs\CoolifyTask;
use App\Livewire\Server\CloudflareTunnel;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use App\Support\RemoteProcessCommand;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Livewire\Livewire;
use Spatie\Activitylog\Models\Activity;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    config(['constants.ssh.mux_enabled' => false]);
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
        'ip' => 'ssh.example.com',
    ]);
    $this->server->settings->update(['is_cloudflare_tunnel' => true]);
});

function actingAsCloudflareTunnelUpdateUser(Team $team, string $role): void
{
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => $role]);
    test()->actingAs($user);
    session(['currentTeam' => $team]);
}

test('update pulls and recreates cloudflared from the compose file that older versions wrote to /tmp', function () {
    actingAsCloudflareTunnelUpdateUser($this->team, 'owner');
    Process::fake(['*' => Process::result(output: '/tmp/cloudflared')]);

    Livewire::test(CloudflareTunnel::class, ['server_uuid' => $this->server->uuid])
        ->call('updateCloudflareTunnel')
        ->assertDispatched('cloudflare-tunnel-update-started');

    Queue::assertPushed(CoolifyTask::class);
    $command = RemoteProcessCommand::read(Activity::query()->latest('id')->firstOrFail());
    expect($command)->toContain('cd /tmp/cloudflared')
        ->toContain("sed -i \"s#^    image: .*#    image: '".ConfigureCloudflared::IMAGE."'#\" docker-compose.yml")
        ->toContain('docker compose pull')
        ->toContain('nohup setsid sh -c');
});

test('setup writes a pinned image on the line that update rewrites', function () {
    $command = RemoteProcessCommand::read(ConfigureCloudflared::run($this->server, 'tunnel-secret', 'ssh.example.com'));
    preg_match("/^echo '([A-Za-z0-9+\\/=]+)' \\|/m", $command, $compose);

    expect(ConfigureCloudflared::IMAGE)->toMatch('/^peakimages\/cloudflared:\d{4}\.\d+\.\d+-v\d+\.\d+\.\d+$/')
        ->and(base64_decode($compose[1]))->toContain("\n    image: '".ConfigureCloudflared::IMAGE."'\n");
});

test('update recreates cloudflared detached for a non-root ssh user on a server without bash', function () {
    actingAsCloudflareTunnelUpdateUser($this->team, 'owner');
    $this->server->update(['user' => 'ubuntu']);
    Process::fake(['*' => Process::result(output: '/data/coolify/cloudflared')]);

    Livewire::test(CloudflareTunnel::class, ['server_uuid' => $this->server->uuid])
        ->call('updateCloudflareTunnel')
        ->assertDispatched('cloudflare-tunnel-update-started');

    $command = RemoteProcessCommand::read(Activity::query()->latest('id')->firstOrFail());
    expect($command)->toContain("cd /data/coolify/cloudflared\n")
        ->toContain("\nsudo docker compose pull\n")
        ->toContain("\nsudo sh -c 'nohup setsid sh -c \"sleep 2; docker compose up -d --force-recreate --remove-orphans\" > /dev/null 2>&1 < /dev/null &'");
});

test('update stops with an error when the cloudflared compose file is missing', function () {
    actingAsCloudflareTunnelUpdateUser($this->team, 'owner');
    Process::fake(['*' => Process::result(output: '')]);

    Livewire::test(CloudflareTunnel::class, ['server_uuid' => $this->server->uuid])
        ->call('updateCloudflareTunnel')
        ->assertNotDispatched('cloudflare-tunnel-update-started');

    Queue::assertNothingPushed();
});

test('members without update rights cannot update the tunnel', function () {
    actingAsCloudflareTunnelUpdateUser($this->team, 'member');
    Process::fake();

    Livewire::test(CloudflareTunnel::class, ['server_uuid' => $this->server->uuid])
        ->call('updateCloudflareTunnel')
        ->assertNotDispatched('cloudflare-tunnel-update-started');

    Process::assertNothingRan();
    Queue::assertNothingPushed();
});
