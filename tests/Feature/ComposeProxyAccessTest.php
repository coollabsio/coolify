<?php

use App\Livewire\Project\Application\Advanced;
use App\Livewire\Project\Application\General;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));
    $team = Team::factory()->create();
    $this->user = User::factory()->create();
    $team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $team]);
    $this->bearerToken = $this->user->createToken('compose-proxy-access', ['*'])->plainTextToken;
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id]);
    $this->makeApplication = fn (array $overrides = []): Application => Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'static_image' => 'nginx:alpine',
        'redirect' => 'both',
        'base_directory' => '/',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n  api.v1:\n    image: nginx:alpine\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://app.example.com'],
            'api.v1' => ['domain' => 'https://app.example.com/api'],
        ]),
        'ip_allowlist' => '192.0.2.10,2001:db8::/32',
        ...$overrides,
    ])->refresh();
});

afterEach(fn () => Server::flushIdentityMap());

it('blocks clients outside the IP allowlist on every public Traefik router of a compose application', function () {
    $services = ($this->makeApplication)()->parse()['services'];

    $names = [];
    foreach (['web', 'api.v1'] as $service) {
        $labels = collect($services[$service]['labels']);
        $middleware = $labels->first(fn (string $label) => str_contains($label, '.ipallowlist.sourcerange='));
        expect($middleware)->toEndWith('=192.0.2.10,2001:db8::/32');
        $names[] = $name = str($middleware)->between('middlewares.', '.ipallowlist')->value();
        $routers = $labels->filter(fn (string $label) => preg_match('/^traefik\.http\.routers\.https-[^.]+\.middlewares=/', $label) === 1);
        expect($routers)->toHaveCount(1)
            ->and(explode(',', str($routers->first())->after('=')->value()))->toContain($name);
    }

    expect($names[0])->not->toBe($names[1]);
});

it('blocks clients outside the IP allowlist behind Caddy', function () {
    $labels = collect(($this->makeApplication)()->parse()['services']['web']['labels']);

    expect($labels->contains('caddy_0.@ip_not_allowed=not remote_ip 192.0.2.10 2001:db8::/32'))->toBeTrue()
        ->and($labels->contains(fn (string $label) => str_ends_with($label, '_respond=@ip_not_allowed 403')))->toBeTrue();
});

it('refuses an IP allowlist through the API when Coolify does not generate the proxy labels', function () {
    $application = ($this->makeApplication)(['ip_allowlist' => null]);
    $application->settings->update(['is_raw_compose_deployment_enabled' => true]);

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['ip_allowlist' => '192.0.2.10'])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('ip_allowlist');

    expect($application->refresh()->ip_allowlist)->toBeNull();
});

it('refuses raw compose deployment in the dashboard while an IP allowlist is set', function () {
    $application = ($this->makeApplication)();
    $this->actingAs($this->user);

    Livewire::test(Advanced::class, ['application' => $application])
        ->set('isRawComposeDeploymentEnabled', true)
        ->call('instantSave')
        ->assertDispatched('error');

    expect($application->settings->refresh()->is_raw_compose_deployment_enabled)->toBeFalse();
});

it('refuses access settings on the General page of a raw compose deployment', function () {
    $application = ($this->makeApplication)(['ip_allowlist' => null]);
    $application->settings->update(['is_raw_compose_deployment_enabled' => true]);
    $this->actingAs($this->user);

    Livewire::test(General::class, ['application' => $application])
        ->set('ipAllowlist', '192.0.2.10')
        ->call('submit')
        ->assertDispatched('error');

    expect($application->refresh()->ip_allowlist)->toBeNull();
});

it('keeps the credentials while basic authentication is on', function (string $field, string $column) {
    $application = ($this->makeApplication)([
        'is_http_basic_auth_enabled' => true,
        'http_basic_auth_username' => 'demo',
        'http_basic_auth_password' => 'secret',
    ]);
    $this->actingAs($this->user);

    Livewire::test(General::class, ['application' => $application])
        ->set($field, '')
        ->call('submit');

    expect($application->refresh()->{$column})->not->toBeEmpty();
})->with([
    'username' => ['httpBasicAuthUsername', 'http_basic_auth_username'],
    'password' => ['httpBasicAuthPassword', 'http_basic_auth_password'],
]);
