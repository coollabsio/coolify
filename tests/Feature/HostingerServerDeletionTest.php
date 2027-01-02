<?php

use App\Actions\Server\DeleteServer;
use App\Actions\Server\RemoveServer;
use App\Models\CloudProviderToken;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Services\ServerTransfer\ServerTransferClaimer;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    config(['app.maintenance.store' => 'array']);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    Http::preventStrayRequests();

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $token = $this->user->createToken('server-delete', ['write', 'deploy', 'delete']);
    $token->accessToken->forceFill(['team_id' => $this->team->id])->save();
    $this->bearerToken = $token->plainTextToken;

    $this->privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->hostingerToken = CloudProviderToken::factory()->create([
        'team_id' => $this->team->id,
        'provider' => 'hostinger',
        'token' => 'hostinger-test-token',
    ]);

    $this->events = [];
    $test = $this;
    Process::fake(function ($process) use ($test) {
        $script = remoteProcessScript($process);
        if (str_contains($script, 'coolify-sentinel')) {
            $test->events[] = 'sentinel';
        }
        if (str_contains($script, 'authorized_keys')) {
            $test->events[] = 'ssh-key';
        }
        if (isset($test->serviceUuid) && str_contains($script, $test->serviceUuid)) {
            $test->events[] = 'resource';
        }

        return Process::result(output: '');
    });
});

afterEach(function () {
    Server::flushIdentityMap();
});

function hostingerDeletionServer(object $test, array $attributes = []): Server
{
    return Server::factory()->create([
        'team_id' => $test->team->id,
        'private_key_id' => $test->privateKey->id,
        'cloud_provider_token_id' => $test->hostingerToken->id,
        'hostinger_virtual_machine_id' => 17923,
        'ip' => '203.0.113.71',
        ...$attributes,
    ]);
}

function hostingerDeletionService(object $test, Server $server): Service
{
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true, 'is_sentinel_enabled' => true]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $test->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $service = Service::factory()->create([
        'environment_id' => $environment->id,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    ServiceApplication::create(['service_id' => $service->id, 'name' => 'web', 'image' => 'nginx:alpine']);
    $test->serviceUuid = $service->uuid;

    return $service;
}

function fakeHostingerDeletionApi(object $test): void
{
    Http::fake([
        'https://developers.hostinger.com/api/vps/v1/virtual-machines/17923' => function () use ($test) {
            $test->events[] = 'hostinger-vm';

            return Http::response(['id' => 17923, 'subscription_id' => 'sub-1']);
        },
        'https://developers.hostinger.com/api/billing/v1/subscriptions/sub-1/auto-renewal/disable' => function () use ($test) {
            $test->events[] = 'hostinger-disable';

            return Http::response(['id' => 'sub-1', 'is_auto_renewed' => false]);
        },
    ]);
}

function assertHostingerDeletionOrdered(object $test): void
{
    expect($test->events)->toContain('resource')
        ->and($test->events)->toContain('sentinel')
        ->and($test->events)->toContain('hostinger-vm');

    $hostingerAt = array_search('hostinger-vm', $test->events, true);
    expect(array_search('resource', $test->events, true))->toBeLessThan($hostingerAt)
        ->and(array_search('sentinel', $test->events, true))->toBeLessThan($hostingerAt);
}

it('removes the resource containers and stops Sentinel before the Hostinger call through the API', function () {
    $server = hostingerDeletionServer($this);
    $service = hostingerDeletionService($this, $server);
    fakeHostingerDeletionApi($this);

    $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
        ->deleteJson("/api/v1/servers/{$server->uuid}?force=true&delete_from_provider=true")
        ->assertOk()
        ->assertJson(['message' => 'Server deleted.']);

    assertHostingerDeletionOrdered($this);
    Http::assertSent(fn ($request) => $request->method() === 'DELETE' && str_contains($request->url(), '/auto-renewal/disable'));
    expect(Service::withTrashed()->find($service->id))->toBeNull()
        ->and(Server::withTrashed()->find($server->id))->toBeNull();
});

it('keeps the resource containers on Hostinger when remove_resources_from_server is false through the API', function () {
    $server = hostingerDeletionServer($this);
    $service = hostingerDeletionService($this, $server);
    fakeHostingerDeletionApi($this);

    $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
        ->deleteJson("/api/v1/servers/{$server->uuid}?force=true&delete_from_provider=true&remove_resources_from_server=false")
        ->assertOk();

    expect($this->events)->not->toContain('resource')
        ->and(Service::withTrashed()->find($service->id))->toBeNull();
    Http::assertSent(fn ($request) => $request->method() === 'DELETE' && str_contains($request->url(), '/auto-renewal/disable'));
});

it('stops Sentinel before removing the SSH key through the API for Hostinger', function () {
    $server = hostingerDeletionServer($this);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true, 'is_sentinel_enabled' => true]);
    fakeHostingerDeletionApi($this);

    $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
        ->deleteJson("/api/v1/servers/{$server->uuid}?delete_from_provider=true&remove_ssh_key=true")
        ->assertOk();

    expect($this->events)->toBe(['sentinel', 'ssh-key', 'hostinger-vm', 'hostinger-disable']);
    Http::assertSent(fn ($request) => $request->method() === 'DELETE' && str_contains($request->url(), '/auto-renewal/disable'));
    expect(Server::withTrashed()->find($server->id))->toBeNull();
});

it('returns 422 and keeps the Hostinger server and renewal when SSH key removal fails', function () {
    $server = hostingerDeletionServer($this);
    $server->settings()->update(['is_reachable' => true]);
    fakeHostingerDeletionApi($this);
    Process::fake(fn () => Process::result(errorOutput: 'Permission denied', exitCode: 1));

    $this->withToken($this->bearerToken)
        ->deleteJson("/api/v1/servers/{$server->uuid}?delete_from_provider=true&remove_ssh_key=true")
        ->assertStatus(422)
        ->assertJson(['message' => 'The SSH key was not removed from the server, so the server was not deleted: Permission denied']);

    expect(Server::find($server->id))->not->toBeNull();
    Http::assertNothingSent();
});

it('keeps the same remove_ssh_key checks through the API for a Hostinger server', function (string $case, string $message) {
    $server = hostingerDeletionServer($this);
    if ($case === 'resources') {
        hostingerDeletionService($this, $server);
    }
    fakeHostingerDeletionApi($this);

    $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
        ->deleteJson("/api/v1/servers/{$server->uuid}?force=true&delete_from_provider=true&remove_ssh_key=true")
        ->assertStatus(422)
        ->assertJson(['message' => $message]);

    Process::assertNothingRan();
    Http::assertNothingSent();
})->with([
    'resources' => ['resources', 'Delete the resources of the server first, then delete the server with remove_ssh_key.'],
    'not reachable' => ['not reachable', 'The server is not reachable, so the SSH key cannot be removed from it. Delete the server without remove_ssh_key.'],
]);

it('removes the resource containers and stops Sentinel before the Hostinger call', function () {
    $server = hostingerDeletionServer($this);
    $service = hostingerDeletionService($this, $server);
    fakeHostingerDeletionApi($this);
    $server->delete();
    Server::flushIdentityMap();

    DeleteServer::run(
        serverId: $server->id,
        cloudProviderTokenId: $this->hostingerToken->id,
        teamId: $this->team->id,
        deleteFromHostinger: true,
        hostingerVirtualMachineId: 17923,
    );

    assertHostingerDeletionOrdered($this);
    Http::assertSent(fn ($request) => $request->method() === 'DELETE' && str_contains($request->url(), '/auto-renewal/disable'));
    expect(Service::withTrashed()->find($service->id))->toBeNull()
        ->and(Server::withTrashed()->find($server->id))->toBeNull();
});

it('keeps the resource containers on Hostinger when remove_resources_from_server is false', function () {
    $server = hostingerDeletionServer($this);
    $service = hostingerDeletionService($this, $server);
    fakeHostingerDeletionApi($this);
    $server->delete();
    Server::flushIdentityMap();

    DeleteServer::run(
        serverId: $server->id,
        cloudProviderTokenId: $this->hostingerToken->id,
        teamId: $this->team->id,
        deleteFromHostinger: true,
        hostingerVirtualMachineId: 17923,
        removeResourcesFromServer: false,
    );

    expect($this->events)->not->toContain('resource')
        ->and(Service::withTrashed()->find($service->id))->toBeNull();
    Http::assertSent(fn ($request) => $request->method() === 'DELETE' && str_contains($request->url(), '/auto-renewal/disable'));
});

it('stops Sentinel before removing the SSH key through the delete dialog for Hostinger', function () {
    $server = hostingerDeletionServer($this);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true, 'is_sentinel_enabled' => true]);
    $server = Server::query()->with('settings')->findOrFail($server->id);
    fakeHostingerDeletionApi($this);

    $error = RemoveServer::run($server, [
        'delete_from_hostinger' => true,
        'remove_ssh_key' => true,
    ]);

    expect($error)->toBeNull()
        ->and($this->events)->toBe(['sentinel', 'ssh-key', 'hostinger-vm', 'hostinger-disable']);
    Http::assertSent(fn ($request) => $request->method() === 'DELETE' && str_contains($request->url(), '/auto-renewal/disable'));
    expect(Server::withTrashed()->find($server->id))->toBeNull();
});

it('does not remove resource containers from a server that Hetzner deletes', function () {
    $hetznerToken = CloudProviderToken::factory()->create([
        'team_id' => $this->team->id,
        'provider' => 'hetzner',
        'token' => 'hetzner-test-token',
    ]);
    $server = hostingerDeletionServer($this, [
        'hostinger_virtual_machine_id' => null,
        'hetzner_server_id' => 12345,
        'cloud_provider_token_id' => $hetznerToken->id,
    ]);
    $service = hostingerDeletionService($this, $server);
    Http::fake(['https://api.hetzner.cloud/v1/servers/12345' => Http::response([])]);
    $server->delete();
    Server::flushIdentityMap();

    DeleteServer::run(
        serverId: $server->id,
        deleteFromHetzner: true,
        hetznerServerId: 12345,
        cloudProviderTokenId: $hetznerToken->id,
        teamId: $this->team->id,
    );

    expect($this->events)->not->toContain('resource')
        ->and(Service::withTrashed()->find($service->id))->toBeNull()
        ->and(Server::withTrashed()->find($server->id))->toBeNull();
    Http::assertSent(fn ($request) => $request->method() === 'DELETE' && str_contains($request->url(), '/servers/12345'));
});

it('does not touch a transferred Hostinger server when it is deleted', function () {
    $server = hostingerDeletionServer($this);
    $service = hostingerDeletionService($this, $server);
    app(ServerTransferClaimer::class)->markTransferred($server, targetInstanceUrl: 'https://target.test');
    $server = Server::query()->with('settings')->findOrFail($server->id);
    Http::fake();

    DeleteServer::run(
        serverId: $server->id,
        cloudProviderTokenId: $this->hostingerToken->id,
        teamId: $this->team->id,
        deleteFromHostinger: true,
        hostingerVirtualMachineId: 17923,
    );

    expect($this->events)->toBeEmpty()
        ->and(Service::withTrashed()->find($service->id))->toBeNull();
    Process::assertNothingRan();
    Http::assertNothingSent();
});
