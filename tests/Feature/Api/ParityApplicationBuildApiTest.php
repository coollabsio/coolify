<?php

use App\Enums\ProxyTypes;
use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    config(['app.maintenance.store' => 'array']);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->bearerToken = $this->user->createToken('parity-application-build-a2', ['*'])->plainTextToken;

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->server->forceFill(['proxy' => ['type' => ProxyTypes::NONE->value]])->save();
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->application = Application::factory()->create([
        'name' => 'par-a2-application',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => 'https://par-a2-start.example.com',
        'build_pack' => 'nixpacks',
        'ports_exposes' => '3000',
        'redirect' => 'both',
    ]);
    ApplicationSetting::where('application_id', $this->application->id)->update([
        'is_container_label_readonly_enabled' => true,
        'is_static' => true,
        'is_spa' => false,
    ]);
    $this->application->refresh();
    $this->application->update(['custom_nginx_configuration' => 'sentinel-nginx-config']);
});

function parityA2Headers(string $bearerToken): array
{
    return ['Authorization' => 'Bearer '.$bearerToken];
}

test('PATCH domains saves the domains when the server runs no proxy', function (mixed $domains, ?string $expected) {
    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['domains' => $domains])
        ->assertOk();

    expect($this->application->fresh()->fqdn)->toBe($expected);
})->with([
    'new domains' => ['https://par-a2-new.example.com', 'https://par-a2-new.example.com'],
    'cleared domains' => [null, null],
]);

test('PATCH build_pack static resets is_static, ports_exposes, and nginx configuration like the UI', function () {
    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['build_pack' => 'static'])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->build_pack)->toBe('static')
        ->and($application->settings->is_static)->toBeFalse()
        ->and($application->ports_exposes)->toBe('80')
        ->and($application->custom_nginx_configuration)->toBe(defaultNginxConfiguration());
});

test('PATCH build_pack dockerfile clears is_static and keeps the port', function () {
    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['build_pack' => 'dockerfile'])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->build_pack)->toBe('dockerfile')
        ->and($application->settings->is_static)->toBeFalse()
        ->and($application->ports_exposes)->toBe('3000');
});

test('PATCH build_pack keeps explicit is_static and ports_exposes from the same request', function () {
    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'build_pack' => 'static',
            'is_static' => true,
            'ports_exposes' => '8080',
        ])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->build_pack)->toBe('static')
        ->and($application->settings->is_static)->toBeTrue()
        ->and($application->ports_exposes)->toBe('8080');
});

test('PATCH build_pack dockercompose sets the default Compose location when blank', function () {
    Application::whereKey($this->application->id)->update(['docker_compose_location' => null]);
    expect(Application::whereKey($this->application->id)->value('docker_compose_location'))->toBeNull();

    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['build_pack' => 'dockercompose'])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->build_pack)->toBe('dockercompose')
        ->and($application->docker_compose_location)->toBe('/docker-compose.yaml');
});

test('PATCH is_spa updates the stored nginx configuration', function () {
    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['is_spa' => true])
        ->assertOk();

    expect($this->application->fresh()->settings->is_spa)->toBeTrue()
        ->and($this->application->fresh()->custom_nginx_configuration)->toBe(defaultNginxConfiguration('spa'));

    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['is_spa' => false])
        ->assertOk();

    expect($this->application->fresh()->settings->is_spa)->toBeFalse()
        ->and($this->application->fresh()->custom_nginx_configuration)->toBe(defaultNginxConfiguration());
});

test('PATCH is_spa with the same value keeps the stored nginx configuration', function () {
    $this->application->settings->update(['is_spa' => true]);

    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['is_spa' => true])
        ->assertOk();

    expect($this->application->fresh()->custom_nginx_configuration)->toBe('sentinel-nginx-config');
});

test('PATCH is_spa keeps an explicit custom_nginx_configuration from the same request', function () {
    $custom = "server {\n    listen 80;\n}\n";

    $this->withHeaders(parityA2Headers($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'is_spa' => true,
            'custom_nginx_configuration' => base64_encode($custom),
        ])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->settings->is_spa)->toBeTrue()
        ->and($application->custom_nginx_configuration)->toBe($custom);
});
