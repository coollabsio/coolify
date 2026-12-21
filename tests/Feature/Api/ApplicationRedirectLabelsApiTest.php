<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $plainTextToken = Str::random(40);
    $token = $this->user->tokens()->create([
        'name' => 'redirect-labels-api-test-'.Str::random(6),
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
        'team_id' => $this->team->id,
    ]);
    $this->bearerToken = $token->getKey().'|'.$plainTextToken;

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->first();
    $environment = Environment::factory()->create([
        'project_id' => Project::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'fqdn' => 'https://example.com,https://www.example.com',
        'ports_exposes' => '80',
        'redirect' => 'both',
    ]);
    $this->application->settings->update([
        'is_container_label_readonly_enabled' => true,
        'is_force_https_enabled' => true,
    ]);
    $this->application->update([
        'custom_labels' => base64_encode(implode("\n", generateLabelsApplication($this->application->fresh()))),
    ]);
});

function patchApplicationForLabels(string $bearerToken, string $uuid, array $payload)
{
    return test()->withHeaders(['Authorization' => 'Bearer '.$bearerToken])
        ->patchJson("/api/v1/applications/{$uuid}", $payload);
}

test('regenerates labels with the www to non-www redirect when redirect changes', function () {
    expect((string) $this->application->fresh()->parseContainerLabels())->not->toContain('to-non-www');

    patchApplicationForLabels($this->bearerToken, $this->application->uuid, ['redirect' => 'non-www'])
        ->assertOk();

    expect((string) $this->application->fresh()->parseContainerLabels())->toContain('to-non-www.redirectregex');
});

test('regenerates labels without the https redirect when force https is turned off', function () {
    expect((string) $this->application->fresh()->parseContainerLabels())->toContain('middlewares=redirect-to-https');

    patchApplicationForLabels($this->bearerToken, $this->application->uuid, ['is_force_https_enabled' => false])
        ->assertOk();

    expect((string) $this->application->fresh()->parseContainerLabels())->not->toContain('middlewares=redirect-to-https');
});

test('keeps custom labels on redirect change when readonly labels are disabled', function () {
    $this->application->settings->update(['is_container_label_readonly_enabled' => false]);
    $this->application->update(['custom_labels' => base64_encode('my.custom=label')]);

    patchApplicationForLabels($this->bearerToken, $this->application->uuid, ['redirect' => 'non-www', 'is_force_https_enabled' => false])
        ->assertOk();

    expect((string) $this->application->fresh()->parseContainerLabels())->toBe('my.custom=label');
});
