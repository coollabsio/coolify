<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    Server::flushIdentityMap();

    $this->team = Team::factory()->create();
    $owner = User::factory()->create();
    $this->team->members()->attach($owner->id, ['role' => 'owner']);
    $member = User::factory()->create();
    $this->team->members()->attach($member->id, ['role' => 'member']);
    session(['currentTeam' => $this->team]);

    $this->ownerSensitiveToken = $owner->createToken('owner-sensitive', ['read', 'read:sensitive'], teamId: $this->team->id)->plainTextToken;
    $this->memberToken = $member->createToken('member-read', ['read'], teamId: $this->team->id)->plainTextToken;

    $key = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $key->id]);
    $this->server->forceFill(['server_metadata' => ['migration' => [
        'status' => 'failed',
        'error' => 'transfer error text',
        'log' => [['at' => '2026-12-01T00:00:00+00:00', 'level' => 'error', 'message' => 'transfer log text']],
    ]]])->save();
    $this->server->settings->forceFill([
        'patch_check_result' => ['osId' => 'ubuntu', 'package_manager' => 'apt', 'total_updates' => 1, 'updates' => [['package' => 'openssl']]],
        'patch_check_error' => 'patch check error text',
    ])->save();

    $destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $project->environments()->firstOrFail()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
});

function adminOnlyServerPaths(): array
{
    return [
        'server' => [fn () => '/api/v1/servers/'.test()->server->uuid, ''],
        'servers list' => [fn () => '/api/v1/servers', '0.'],
        'application' => [fn () => '/api/v1/applications/'.test()->application->uuid, 'destination.server.'],
    ];
}

test('a member token gets no transfer log, transfer error, or patch report of a server', function (Closure $path, string $prefix) {
    $response = $this->withToken($this->memberToken)->getJson($path())->assertOk();

    if ($prefix !== '0.') {
        $response->assertJsonPath("{$prefix}server_metadata.migration.status", 'failed')
            ->assertJsonMissingPath("{$prefix}server_metadata.migration.log")
            ->assertJsonMissingPath("{$prefix}server_metadata.migration.error");
    }
    if ($prefix !== 'destination.server.') {
        $response->assertJsonPath("{$prefix}settings.is_reachable", false)
            ->assertJsonMissingPath("{$prefix}settings.patch_check_result")
            ->assertJsonMissingPath("{$prefix}settings.patch_check_error");
    }
})->with(adminOnlyServerPaths());

test('an owner token with read:sensitive still gets the transfer log and the patch report', function () {
    $this->withToken($this->ownerSensitiveToken)
        ->getJson('/api/v1/servers/'.$this->server->uuid)
        ->assertOk()
        ->assertJsonPath('server_metadata.migration.error', 'transfer error text')
        ->assertJsonPath('server_metadata.migration.log.0.message', 'transfer log text')
        ->assertJsonPath('settings.patch_check_result.updates.0.package', 'openssl')
        ->assertJsonPath('settings.patch_check_error', 'patch check error text');
});
