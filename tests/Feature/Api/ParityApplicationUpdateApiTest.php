<?php

use App\Enums\ProxyTypes;
use App\Models\Application;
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
    $this->bearerToken = $this->user->createToken('parity-application-update-a', ['*'])->plainTextToken;

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->server->forceFill(['proxy' => ['type' => ProxyTypes::TRAEFIK->value]])->save();
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->application = Application::factory()->create([
        'name' => 'par-a-application',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'fqdn' => 'https://par-a.example.com',
        'ports_exposes' => '80',
        'redirect' => 'both',
    ]);
    $this->application->settings->update(['is_container_label_readonly_enabled' => true]);
    $this->application->refresh();
    $this->application->update([
        'custom_labels' => base64_encode(implode("\n", generateLabelsApplication($this->application->fresh()))),
    ]);
});

function parityAHeaders(string $bearerToken): array
{
    return ['Authorization' => 'Bearer '.$bearerToken];
}

test('PATCH ip_allowlist regenerates managed proxy labels', function () {
    expect((string) $this->application->fresh()->parseContainerLabels())->not->toContain('ipallowlist');

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['ip_allowlist' => '203.0.113.5/32'])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->ip_allowlist)->toBe('203.0.113.5/32')
        ->and((string) $application->parseContainerLabels())
        ->toContain('ipallowlist')
        ->toContain('203.0.113.5/32');
});

test('PATCH rejects limit and health check values that the UI rejects', function (string $field, mixed $value) {
    $before = $this->application->fresh()->{$field};

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [$field => $value])
        ->assertUnprocessable()
        ->assertJsonValidationErrors($field);

    expect($this->application->fresh()->{$field})->toBe($before);
})->with([
    'memory limit text' => ['limits_memory', 'lots'],
    'memory swap limit text' => ['limits_memory_swap', 'lots'],
    'memory reservation text' => ['limits_memory_reservation', 'lots'],
    'swappiness above 100' => ['limits_memory_swappiness', 500],
    'negative CPU shares' => ['limits_cpu_shares', -1],
    'negative health check interval' => ['health_check_interval', -5],
    'zero health check timeout' => ['health_check_timeout', 0],
    'zero health check retries' => ['health_check_retries', 0],
    'fractional health check start period' => ['health_check_start_period', 1.5],
]);

test('PATCH accepts limit and health check values that the UI accepts', function () {
    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'limits_memory' => '512m',
            'limits_memory_swap' => '1g',
            'limits_memory_swappiness' => 60,
            'limits_memory_reservation' => '256m',
            'limits_cpus' => '0.5',
            'limits_cpuset' => '0-2',
            'limits_cpu_shares' => 1024,
            'health_check_interval' => 15,
            'health_check_timeout' => 5,
            'health_check_retries' => 3,
            'health_check_start_period' => 0,
        ])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->limits_memory)->toBe('512m')
        ->and($application->limits_memory_swap)->toBe('1g')
        ->and((int) $application->limits_memory_swappiness)->toBe(60)
        ->and($application->limits_memory_reservation)->toBe('256m')
        ->and($application->limits_cpus)->toBe('0.5')
        ->and($application->limits_cpuset)->toBe('0-2')
        ->and((int) $application->limits_cpu_shares)->toBe(1024)
        ->and((int) $application->health_check_interval)->toBe(15)
        ->and((int) $application->health_check_timeout)->toBe(5)
        ->and((int) $application->health_check_retries)->toBe(3)
        ->and((int) $application->health_check_start_period)->toBe(0);
});

test('application creation rejects limit and health check values that the UI rejects', function () {
    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->postJson('/api/v1/applications/public', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'name' => 'par-a-created',
            'git_repository' => 'https://gitlab.com/coolify/par-a-create',
            'git_branch' => 'main',
            'build_pack' => 'nixpacks',
            'ports_exposes' => '3000',
            'limits_memory' => 'lots',
            'limits_memory_swappiness' => 500,
            'health_check_interval' => -5,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors(['limits_memory', 'limits_memory_swappiness', 'health_check_interval']);

    expect(Application::where('name', 'par-a-created')->exists())->toBeFalse();
});

test('PATCH www redirect adds the missing www domain and regenerates labels', function () {
    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['redirect' => 'www'])
        ->assertOk();

    $application = $this->application->fresh();
    $domains = explode(',', (string) $application->fqdn);
    $labels = (string) $application->parseContainerLabels();

    expect($application->redirect)->toBe('www')
        ->and($domains)->toContain('https://par-a.example.com')
        ->and($domains)->toContain('https://www.par-a.example.com')
        ->and($labels)->toContain('Host(`par-a.example.com`)')
        ->and($labels)->toContain('Host(`www.par-a.example.com`)');
});

test('PATCH non-www redirect adds the missing non-www domain', function () {
    $this->application->update(['fqdn' => 'https://www.par-a.example.com']);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['redirect' => 'non-www'])
        ->assertOk();

    $application = $this->application->fresh();
    $domains = explode(',', (string) $application->fqdn);

    expect($application->redirect)->toBe('non-www')
        ->and($domains)->toContain('https://par-a.example.com')
        ->and($domains)->toContain('https://www.par-a.example.com');
});

test('PATCH redirect refuses when the missing counterpart cannot be added', function () {
    $this->application->update(['fqdn' => 'http://203.0.113.10']);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['redirect' => 'www'])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('redirect');

    $application = $this->application->fresh();

    expect($application->redirect)->toBe('both')
        ->and($application->fqdn)->toBe('http://203.0.113.10');
});

test('PATCH redirect on a compose application is refused', function () {
    $this->application->update([
        'build_pack' => 'dockercompose',
        'fqdn' => null,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
    ]);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['redirect' => 'www'])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('redirect');

    expect($this->application->fresh()->redirect)->toBe('both');
});

test('PATCH rejects domains while container labels are writable', function () {
    $this->application->settings->update(['is_container_label_readonly_enabled' => false]);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['domains' => 'https://par-a-new.example.com'])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('domains');

    expect($this->application->fresh()->fqdn)->toBe('https://par-a.example.com');
});

test('PATCH accepts the stored domains again while container labels are writable', function () {
    $this->application->settings->update(['is_container_label_readonly_enabled' => false]);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['domains' => 'https://par-a.example.com', 'description' => 'changed'])
        ->assertOk();

    expect($this->application->fresh())
        ->fqdn->toBe('https://par-a.example.com')
        ->description->toBe('changed');
});

test('PATCH accepts a memory limit in bytes', function () {
    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['limits_memory' => '536870912'])
        ->assertOk();

    expect($this->application->fresh()->limits_memory)->toBe('536870912');
});

test('PATCH clears pre and post deployment command containers with null or an empty string', function (mixed $value) {
    $this->application->update([
        'pre_deployment_command_container' => 'worker',
        'post_deployment_command_container' => 'worker',
    ]);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'pre_deployment_command_container' => $value,
            'post_deployment_command_container' => $value,
        ])
        ->assertOk();

    $application = $this->application->fresh();

    expect($application->pre_deployment_command_container)->toBeNull()
        ->and($application->post_deployment_command_container)->toBeNull();
})->with([
    'null' => [null],
    'empty string' => [''],
]);

test('PATCH refuses an empty CPU limit', function (string $field, mixed $value) {
    $before = $this->application->fresh()->{$field};

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [$field => $value])
        ->assertUnprocessable()
        ->assertJsonValidationErrors($field);

    expect($this->application->fresh()->{$field})->toBe($before);
})->with([
    'null cpus' => ['limits_cpus', null],
    'null cpu shares' => ['limits_cpu_shares', null],
]);

test('PATCH accepts the Docker memory formats that older clients send', function (string $field, string $value) {
    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [$field => $value])
        ->assertOk();

    expect($this->application->fresh()->{$field})->toBe($value);
})->with([
    'decimal value' => ['limits_memory', '1.5g'],
    'two letter unit' => ['limits_memory', '512mb'],
    'unlimited swap' => ['limits_memory_swap', '-1'],
]);

test('PATCH www redirect routes the added domain to the port of the stored domain', function () {
    $this->application->update(['fqdn' => 'https://par-a.example.com:3000']);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['redirect' => 'www'])
        ->assertOk();

    preg_match_all('/loadbalancer\.server\.port=(\d+)/', (string) $this->application->fresh()->parseContainerLabels(), $ports);
    expect(array_unique($ports[1]))->toBe(['3000']);
});

test('PATCH domains adds the second domain for a stored redirect', function () {
    $this->application->update(['redirect' => 'www', 'fqdn' => 'https://par-a.example.com,https://www.par-a.example.com']);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['domains' => 'https://par-a-new.example.com'])
        ->assertOk();

    expect(explode(',', (string) $this->application->fresh()->fqdn))
        ->toEqualCanonicalizing(['https://par-a-new.example.com', 'https://www.par-a-new.example.com']);
});

test('PATCH keeps the domains when a client sends the stored redirect again', function () {
    $this->application->update(['redirect' => 'www', 'fqdn' => 'https://par-a.example.com']);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['redirect' => 'www', 'description' => 'changed'])
        ->assertOk();

    expect($this->application->fresh())->fqdn->toBe('https://par-a.example.com')->description->toBe('changed');
});

test('PATCH clears the domains of an application with a stored redirect', function () {
    $this->application->update(['redirect' => 'www']);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['domains' => null])
        ->assertOk();

    expect($this->application->fresh()->fqdn)->toBeNull();
});

test('PATCH refuses a change that leaves writable labels without the new domain', function (array $body, string $field, bool $writable) {
    $this->application->settings->update(['is_container_label_readonly_enabled' => ! $writable]);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", $body)
        ->assertUnprocessable()
        ->assertJsonValidationErrors($field);

    expect($this->application->fresh()->fqdn)->toBe('https://par-a.example.com');
})->with([
    'domains with the stored label setting' => [['domains' => 'https://par-a-new.example.com', 'is_container_label_readonly_enabled' => false], 'domains', true],
    'redirect that adds a domain' => [['redirect' => 'www'], 'redirect', true],
]);

test('PATCH changes the domains of a Compose application with writable labels', function () {
    $compose = "services:\n  web:\n    image: nginx:alpine\n";
    $this->application->update(['build_pack' => 'dockercompose', 'fqdn' => null, 'docker_compose_raw' => $compose, 'docker_compose' => $compose]);
    $this->application->settings->update(['is_container_label_readonly_enabled' => false]);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['docker_compose_domains' => [['name' => 'web', 'domain' => 'https://par-a-web.example.com']]])
        ->assertOk();

    expect((string) $this->application->fresh()->docker_compose_domains)->toContain('par-a-web.example.com');
});

test('PATCH accepts domains and a redirect when switching from Compose to static', function () {
    $this->application->update(['build_pack' => 'dockercompose', 'fqdn' => null]);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", [
            'build_pack' => 'static',
            'domains' => 'https://par-a.example.com',
            'redirect' => 'www',
        ])
        ->assertOk();

    $application = $this->application->fresh();
    expect($application->build_pack)->toBe('static')
        ->and($application->redirect)->toBe('www')
        ->and(explode(',', $application->fqdn))->toEqualCanonicalizing(['https://par-a.example.com', 'https://www.par-a.example.com']);
});

test('PATCH rejects application routing fields when switching to Compose', function (string $field, string $value) {
    $this->application->update(['build_pack' => 'nixpacks']);

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['build_pack' => 'dockercompose', $field => $value])
        ->assertUnprocessable()
        ->assertJsonValidationErrors($field);

    expect($this->application->fresh()->build_pack)->toBe('nixpacks');
})->with([['redirect', 'www'], ['domains', 'https://new.example.com']]);

test('PATCH updates the proxy port when static mode ends without changing exposed ports', function (array $changes) {
    $this->application->update(['build_pack' => 'nixpacks']);
    $this->application->settings->update(['is_static' => true]);
    $this->application->update(['ports_exposes' => '3000']);
    expect((string) $this->application->fresh()->parseContainerLabels())->toContain('loadbalancer.server.port=80');

    $this->withHeaders(parityAHeaders($this->bearerToken))
        ->patchJson("/api/v1/applications/{$this->application->uuid}", $changes)
        ->assertOk();

    $application = $this->application->fresh();
    expect($application->ports_exposes)->toBe('3000')
        ->and((string) $application->parseContainerLabels())->toContain('loadbalancer.server.port=3000')
        ->not->toContain('loadbalancer.server.port=80');
})->with([
    'switch to Dockerfile' => [['build_pack' => 'dockerfile']],
    'disable static mode' => [['is_static' => false]],
]);
