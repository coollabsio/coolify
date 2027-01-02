<?php

use App\Enums\ProxyTypes;
use App\Livewire\Project\Application\Advanced;
use App\Livewire\Project\Application\General;
use App\Models\Application;
use App\Models\ApplicationPreview;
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
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->bearerToken = $this->user->createToken('compose-basic-auth', ['*'])->plainTextToken;
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

afterEach(fn () => Server::flushIdentityMap());

function composeBasicAuthApplication(array $overrides = []): Application
{
    return Application::factory()->create([
        'environment_id' => test()->environment->id,
        'destination_id' => test()->destination->id,
        'destination_type' => test()->destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'static_image' => 'nginx:alpine',
        'redirect' => 'both',
        'base_directory' => '/',
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n    expose: ['80']\n  api.v1:\n    image: nginx:alpine\n    expose: ['80']\n  worker:\n    image: busybox\n",
        'docker_compose_domains' => json_encode([
            'web' => ['domain' => 'https://app.example.com,http://plain.example.com/docs'],
            'api.v1' => ['domain' => 'https://app.example.com/api'],
        ]),
        'is_http_basic_auth_enabled' => true,
        'http_basic_auth_username' => 'de$mo',
        'http_basic_auth_password' => 'pa$$word',
        'http_basic_auth_bcrypt_cost' => 4,
        ...$overrides,
    ]);
}

/** The labels as Docker stores them: Docker Compose reads "$$" as "$" and rejects or replaces a single "$". */
function composeContainerLabels(Application $application, string $service, int $pullRequestId = 0, ?int $previewId = null): array
{
    $labels = collect($application->parse($pullRequestId, $previewId)['services'][$service]['labels'])
        ->mapWithKeys(fn (string $label) => [str($label)->before('=')->value() => str($label)->after('=')->value()]);
    $labels->each(fn (string $value, string $key) => expect(str_replace('$$', '', $key.$value))->not->toContain('$'));

    return $labels->mapWithKeys(fn (string $value, string $key) => [str_replace('$$', '$', $key) => str_replace('$$', '$', $value)])->all();
}

/** The credentials that each public Traefik router of the labels asks for. A router that only redirects to HTTPS is left out. */
function traefikRouterCredentials(array $labels): array
{
    return collect($labels)
        ->filter(fn (string $value, string $key) => preg_match('/^traefik\.http\.routers\.[^.]+\.middlewares$/', $key) === 1)
        ->reject(fn (string $value) => str_contains($value, 'redirect-to-https'))
        ->map(fn (string $value) => collect(explode(',', $value))
            ->map(fn (string $name) => $labels["traefik.http.middlewares.{$name}.basicauth.users"] ?? null)
            ->filter()->first())
        ->values()->all();
}

it('asks for the password on every domain of a compose application behind Traefik', function () {
    $application = composeBasicAuthApplication();

    $credentials = [
        ...traefikRouterCredentials(composeContainerLabels($application, 'web')),
        ...traefikRouterCredentials(composeContainerLabels($application, 'api.v1')),
    ];

    expect($credentials)->toHaveCount(3);
    foreach ($credentials as $users) {
        [$username, $hash] = explode(':', (string) $users, 2) + [1 => ''];
        expect($username)->toBe('de$mo')
            ->and(password_verify('pa$$word', $hash))->toBeTrue();
    }
    expect(implode("\n", array_keys(composeContainerLabels($application, 'worker'))))->not->toContain('basicauth');
});

it('uses its own Traefik middleware for each compose service, so different hashes do not conflict', function () {
    $services = composeBasicAuthApplication()->parse()['services'];
    $middlewares = fn (string $service) => collect($services[$service]['labels'])
        ->filter(fn (string $label) => str_contains($label, '.basicauth.users='))
        ->map(fn (string $label) => str($label)->before('=')->value())->values()->all();

    expect($middlewares('web'))->toHaveCount(1)
        ->and($middlewares('api.v1'))->toHaveCount(1)
        ->and($middlewares('web'))->not->toBe($middlewares('api.v1'));
});

it('asks for the password on every domain of a compose application behind Caddy', function (string $algorithm) {
    $this->server->forceFill(['proxy' => [
        'type' => ProxyTypes::CADDY->value,
        'status' => 'running',
        'last_saved_settings' => 'applied',
        'last_applied_settings' => 'applied',
        'last_saved_proxy_configuration' => "services:\n  caddy:\n    image: 'lucaslorentz/caddy-docker-proxy:2.13-alpine'\n",
    ]])->save();
    Server::flushIdentityMap();
    $application = composeBasicAuthApplication([
        'http_basic_auth_hash_algorithm' => $algorithm,
        'http_basic_auth_argon2id_memory_cost' => 8192,
        'http_basic_auth_argon2id_time_cost' => 1,
    ]);

    $services = $application->parse()['services'];
    $hashes = collect(['web', 'api.v1'])
        ->flatMap(fn (string $service) => $services[$service]['labels'])
        ->filter(fn (string $label) => preg_match('/^caddy_\d+\.basic_auth\.de\$\$mo="/', $label) === 1)
        ->map(fn (string $label) => str_replace('$$', '$', trim(str($label)->after('=')->value(), '"')))
        ->values();

    // Caddy merges the services of one host into one site and rejects a user with two different hashes.
    expect($hashes)->toHaveCount(3)
        ->and($hashes->unique())->toHaveCount(1)
        ->and(password_get_info($hashes->first())['algoName'])->toBe($algorithm)
        ->and(password_verify('pa$$word', $hashes->first()))->toBeTrue();
})->with(['bcrypt', 'argon2id']);

it('asks for the password on a preview of a compose application', function () {
    $application = composeBasicAuthApplication();
    $preview = ApplicationPreview::create([
        'application_id' => $application->id,
        'pull_request_id' => 7,
        'pull_request_html_url' => 'https://github.com/example/repo/pull/7',
        'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://7.app.example.com']]),
    ]);

    $service = collect($application->parse(7, $preview->id)['services'])->keys()->first(fn (string $name) => str_starts_with($name, 'web'));
    $credentials = traefikRouterCredentials(composeContainerLabels($application, $service, 7, $preview->id));

    expect($credentials)->toHaveCount(1)
        ->and(password_verify('pa$$word', str($credentials[0])->after(':')->value()))->toBeTrue();
});

it('adds no basic authentication to a compose application that has it off', function () {
    expect(json_encode(composeBasicAuthApplication(['is_http_basic_auth_enabled' => false])->parse()))
        ->not->toContain('basicauth');
});

it('refuses basic authentication through the API when Coolify does not generate the proxy labels', function (bool $isRaw, string $parsingVersion) {
    $application = composeBasicAuthApplication(['is_http_basic_auth_enabled' => false]);
    $application->forceFill(['compose_parsing_version' => $parsingVersion])->save();
    $application->settings->update(['is_raw_compose_deployment_enabled' => $isRaw]);

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['is_http_basic_auth_enabled' => true])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('is_http_basic_auth_enabled');

    expect($application->refresh()->is_http_basic_auth_enabled)->toBeFalse();
})->with([
    'raw compose deployment' => [true, '3'],
    'old parser version' => [false, '2'],
]);

it('refuses a change to raw compose deployment through the API while basic authentication is on', function () {
    $application = composeBasicAuthApplication();

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['is_raw_compose_deployment_enabled' => true])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('is_http_basic_auth_enabled');
    expect($application->settings->refresh()->is_raw_compose_deployment_enabled)->toBeFalse();

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['is_raw_compose_deployment_enabled' => true, 'is_http_basic_auth_enabled' => false])
        ->assertOk();
    expect($application->settings->refresh()->is_raw_compose_deployment_enabled)->toBeTrue();
});

it('accepts basic authentication for a compose application through the API', function () {
    $application = composeBasicAuthApplication(['is_http_basic_auth_enabled' => false]);

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['is_http_basic_auth_enabled' => true])
        ->assertOk();

    expect($application->refresh()->is_http_basic_auth_enabled)->toBeTrue();
});

it('keeps managed compose deployment in the dashboard while basic authentication is on', function () {
    $application = composeBasicAuthApplication();
    $this->actingAs($this->user);

    Livewire::test(Advanced::class, ['application' => $application])
        ->set('isRawComposeDeploymentEnabled', true)
        ->call('instantSave')
        ->assertDispatched('error');

    expect($application->settings->refresh()->is_raw_compose_deployment_enabled)->toBeFalse();
});

it('turns basic authentication of a compose application off in the dashboard', function () {
    $application = composeBasicAuthApplication();
    $this->actingAs($this->user);

    Livewire::test(General::class, ['application' => $application])
        ->set('isHttpBasicAuthEnabled', false)
        ->call('instantSave')
        ->assertHasNoErrors();

    expect($application->refresh()->is_http_basic_auth_enabled)->toBeFalse()
        ->and($application->docker_compose)->not->toContain('basicauth');
});

it('keeps the build pack in the dashboard when the Compose deployment does not support basic authentication', function () {
    $application = composeBasicAuthApplication(['build_pack' => 'nixpacks', 'fqdn' => 'https://app.example.com', 'ports_exposes' => '3000']);
    $application->settings->update(['is_raw_compose_deployment_enabled' => true]);
    $this->actingAs($this->user);

    Livewire::test(General::class, ['application' => $application])
        ->set('buildPack', 'dockercompose')
        ->assertDispatched('error');

    expect($application->refresh()->build_pack)->toBe('nixpacks')
        ->and($application->is_http_basic_auth_enabled)->toBeTrue();
});

it('refuses basic authentication in the dashboard for a raw compose deployment', function () {
    $application = composeBasicAuthApplication(['is_http_basic_auth_enabled' => false]);
    $application->settings->update(['is_raw_compose_deployment_enabled' => true]);
    $this->actingAs($this->user);

    Livewire::test(General::class, ['application' => $application])
        ->set('isHttpBasicAuthEnabled', true)
        ->call('instantSave')
        ->assertDispatched('error');

    expect($application->refresh()->is_http_basic_auth_enabled)->toBeFalse();
});

it('saves other settings of a raw compose application that already has basic authentication on', function () {
    $application = composeBasicAuthApplication();
    $application->settings->update(['is_raw_compose_deployment_enabled' => true]);
    $this->actingAs($this->user);

    Livewire::test(General::class, ['application' => $application])
        ->set('description', 'New description')
        ->call('submit')
        ->assertNotDispatched('error');

    expect($application->refresh()->description)->toBe('New description');
});

it('refuses a new raw compose application with basic authentication', function () {
    $this->withToken($this->bearerToken)
        ->postJson('/api/v1/applications/public', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'git_repository' => 'https://github.com/coollabsio/coolify-examples',
            'git_branch' => 'main',
            'build_pack' => 'dockercompose',
            'is_raw_compose_deployment_enabled' => true,
            'is_http_basic_auth_enabled' => true,
            'http_basic_auth_username' => 'demo',
            'http_basic_auth_password' => 'password',
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('is_http_basic_auth_enabled');

    expect(Application::count())->toBe(0);
});

it('escapes the Caddy key, username and hash in a compose application', function () {
    $labels = composeBasicAuthApplication(['http_basic_auth_username' => 'de$mo@example.com'])->parse()['services']['web']['labels'];
    $users = collect($labels)->filter(fn (string $label) => preg_match('/^caddy_\d+\.basicauth\./', $label) === 1);

    expect($users)->toHaveCount(2);
    $users->each(function (string $label) {
        expect(preg_match('/^caddy_\d+\.basicauth\.\{\$\$COOLIFY_NO_VALUE\}="de\$\$mo@example\.com" "(\$\$2y\$\$04\$\$[^$"]+)"$/', $label, $match))->toBe(1)
            ->and(password_verify('pa$$word', str_replace('$$', '$', $match[1])))->toBeTrue();
    });
});
