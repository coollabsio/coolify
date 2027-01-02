<?php

use App\Enums\ProxyTypes;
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
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true, 'is_dns_validation_enabled' => false]));
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->bearerToken = $this->user->createToken('basic-auth-credentials', ['*'])->plainTextToken;
    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

afterEach(fn () => Server::flushIdentityMap());

function basicAuthCredentialsApplication(array $overrides = []): Application
{
    return Application::factory()->create([
        'environment_id' => test()->environment->id,
        'destination_id' => test()->destination->id,
        'destination_type' => test()->destination->getMorphClass(),
        'build_pack' => 'dockerfile',
        'fqdn' => 'https://app.example.com',
        'static_image' => 'nginx:alpine',
        'redirect' => 'both',
        'base_directory' => '/',
        'is_http_basic_auth_enabled' => true,
        'http_basic_auth_username' => 'demo',
        'http_basic_auth_password' => 'secret',
        'http_basic_auth_bcrypt_cost' => 4,
        ...$overrides,
    ]);
}

it('refuses empty credentials in the dashboard while basic authentication is on', function (string $property, string $column, string $value, string $action) {
    $application = basicAuthCredentialsApplication();

    Livewire::actingAs($this->user)
        ->test(General::class, ['application' => $application])
        ->set($property, $value)
        ->call($action)
        ->assertDispatched('error', fn (string $event, array $parameters) => str_contains(json_encode($parameters), 'is required for HTTP basic authentication'));

    expect($application->fresh()->{$column})->toBe($application->{$column});
})->with([
    'username' => ['httpBasicAuthUsername', 'http_basic_auth_username', ''],
    'username of spaces' => ['httpBasicAuthUsername', 'http_basic_auth_username', '  '],
    'password' => ['httpBasicAuthPassword', 'http_basic_auth_password', ''],
])->with(['submit', 'instantSave']);

it('turns basic authentication on in the dashboard before the credentials are filled in', function () {
    $application = basicAuthCredentialsApplication([
        'is_http_basic_auth_enabled' => false, 'http_basic_auth_username' => null, 'http_basic_auth_password' => null,
    ]);

    Livewire::actingAs($this->user)
        ->test(General::class, ['application' => $application])
        ->set('isHttpBasicAuthEnabled', true)
        ->call('instantSave')
        ->set('httpBasicAuthUsername', 'demo@example.com')
        ->set('httpBasicAuthPassword', 'secret')
        ->call('submit')
        ->assertNotDispatched('error');

    expect($application->fresh())
        ->is_http_basic_auth_enabled->toBeTruthy()
        ->http_basic_auth_username->toBe('demo@example.com')
        ->and(base64_decode($application->fresh()->custom_labels))->toContain('"demo@example.com" "$2y$', 'basicauth.users=demo@example.com:$2y$');
});

it('saves an application without credentials in the dashboard while basic authentication is off', function () {
    $application = basicAuthCredentialsApplication([
        'is_http_basic_auth_enabled' => false, 'http_basic_auth_username' => null, 'http_basic_auth_password' => null,
    ]);

    Livewire::actingAs($this->user)
        ->test(General::class, ['application' => $application])
        ->set('description', 'changed')
        ->call('submit')
        ->assertNotDispatched('error');

    expect($application->fresh()->description)->toBe('changed');
});

it('refuses an empty username through the API', function (?string $username) {
    $application = basicAuthCredentialsApplication();

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['http_basic_auth_username' => $username])
        ->assertUnprocessable()
        ->assertJsonStructure(['errors' => ['http_basic_auth_username']]);

    expect($application->fresh()->http_basic_auth_username)->toBe('demo');
})->with(['empty' => '', 'spaces' => '  ', 'null' => null]);

it('refuses to turn basic authentication on through the API without credentials', function (mixed $enabled) {
    $application = basicAuthCredentialsApplication([
        'is_http_basic_auth_enabled' => false, 'http_basic_auth_username' => null, 'http_basic_auth_password' => null,
    ]);

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['is_http_basic_auth_enabled' => $enabled])
        ->assertUnprocessable()
        ->assertJsonStructure(['errors' => ['http_basic_auth_username', 'http_basic_auth_password']]);

    expect($application->fresh()->is_http_basic_auth_enabled)->toBeFalsy();
})->with(['true' => true, 'number' => 1, 'text' => '1']);

it('refuses a new application with basic authentication and no credentials', function (array $credentials, array $errors) {
    $response = $this->withToken($this->bearerToken)
        ->postJson('/api/v1/applications/dockerimage', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'docker_registry_image_name' => 'nginx',
            'ports_exposes' => '80',
            'is_http_basic_auth_enabled' => true,
            ...$credentials,
        ]);

    $response->assertUnprocessable();
    expect(array_keys($response->json('errors')))->toBe($errors)
        ->and(Application::count())->toBe(0);
})->with([
    'none' => [[], ['http_basic_auth_username', 'http_basic_auth_password']],
    'none, turned on with a number' => [['is_http_basic_auth_enabled' => 1], ['http_basic_auth_username', 'http_basic_auth_password']],
    'none, turned on with text' => [['is_http_basic_auth_enabled' => '1'], ['http_basic_auth_username', 'http_basic_auth_password']],
    'empty username' => [['http_basic_auth_username' => '', 'http_basic_auth_password' => 'secret'], ['http_basic_auth_username']],
]);

it('writes a changed username to the proxy labels when the dashboard saves it', function () {
    $application = basicAuthCredentialsApplication();
    $application->forceFill(['custom_labels' => base64_encode(implode("\n", generateLabelsApplication($application)))])->save();

    Livewire::actingAs($this->user)
        ->test(General::class, ['application' => $application])
        ->set('httpBasicAuthUsername', 'demo@example.com')
        ->call('submit')
        ->assertNotDispatched('error');

    expect(base64_decode($application->fresh()->custom_labels))->toContain('"demo@example.com" "$2y$')
        ->not->toContain('.demo="');
});

dataset('usernames Caddy cannot use', [
    'environment variable' => 'a{$HOME}',
    'backtick and quote' => 'a`"b',
    'quote and backtick' => 'a"b`c',
    'backtick and a backslash at the end' => 'a`b\\',
    'backtick at the start' => '`a',
    'number sign at the start' => '#a',
    'backslash before a brace' => 'a\}b',
]);

it('refuses a username that Caddy cannot use in the dashboard', function (string $username) {
    $this->server->forceFill(['proxy' => ['type' => ProxyTypes::CADDY->value, 'status' => 'running']])->save();
    Server::flushIdentityMap();
    $application = basicAuthCredentialsApplication();

    Livewire::actingAs($this->user)
        ->test(General::class, ['application' => $application])
        ->set('httpBasicAuthUsername', $username)
        ->call('submit')
        ->assertDispatched('error', fn (string $event, array $parameters) => str_contains(json_encode($parameters), 'Caddy proxy cannot read this username'));

    expect($application->fresh()->http_basic_auth_username)->toBe('demo');
})->with('usernames Caddy cannot use');

it('refuses a username that Caddy cannot use through the API', function (string $username) {
    $this->server->forceFill(['proxy' => ['type' => ProxyTypes::CADDY->value, 'status' => 'running']])->save();
    Server::flushIdentityMap();
    $application = basicAuthCredentialsApplication();
    $stored = basicAuthCredentialsApplication(['is_http_basic_auth_enabled' => false, 'http_basic_auth_username' => $username]);
    $credentials = ['is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => $username, 'http_basic_auth_password' => 'secret'];

    $this->withToken($this->bearerToken);
    $responses = [
        $this->patchJson("/api/v1/applications/{$application->uuid}", ['http_basic_auth_username' => $username]),
        $this->patchJson("/api/v1/applications/{$stored->uuid}", ['is_http_basic_auth_enabled' => true]),
        $this->postJson('/api/v1/applications/dockerimage', [
            'project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid, 'server_uuid' => $this->server->uuid,
            'docker_registry_image_name' => 'nginx', 'ports_exposes' => '80', ...$credentials,
        ]),
    ];

    foreach ($responses as $response) {
        $response->assertUnprocessable();
        expect(array_keys($response->json('errors')))->toBe(['http_basic_auth_username']);
    }
    expect($application->fresh()->http_basic_auth_username)->toBe('demo')
        ->and($stored->fresh()->is_http_basic_auth_enabled)->toBeFalsy()
        ->and(Application::count())->toBe(2);
})->with('usernames Caddy cannot use');

it('keeps such a username working on a server with Traefik', function (string $username) {
    $application = basicAuthCredentialsApplication(['http_basic_auth_username' => $username]);

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['http_basic_auth_username' => $username, 'is_http_basic_auth_enabled' => true])
        ->assertOk();

    expect(implode("\n", generateLabelsApplication($application->fresh())))->toContain(".basicauth.users={$username}:\$2y$");
})->with('usernames Caddy cannot use');

it('accepts other special characters in a username on a server with Caddy', function (string $username) {
    $this->server->forceFill(['proxy' => ['type' => ProxyTypes::CADDY->value, 'status' => 'running']])->save();
    Server::flushIdentityMap();
    $application = basicAuthCredentialsApplication();

    $this->withToken($this->bearerToken)
        ->patchJson("/api/v1/applications/{$application->uuid}", ['http_basic_auth_username' => $username])
        ->assertOk();

    expect($application->fresh()->http_basic_auth_username)->toBe($username);
})->with(['braces' => 'demo{user}', 'backslash at the end' => 'demo\\', 'backtick' => 'a`b', 'quote' => 'a"b', 'number sign' => 'a#b']);
