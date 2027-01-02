<?php

use App\Livewire\Project\Shared\ResourceOperations;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

// The generated compose holds the resolved values. A change to a locked variable must not leave the old value in it,
// because the display redaction only knows the current values.

beforeEach(function () {
    Queue::fake();
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $shared = fn (string $type, string $key, string $value, array $scope) => SharedEnvironmentVariable::create([
        'type' => $type,
        'key' => $key,
        'value' => $value,
        'team_id' => $this->team->id,
        'is_shown_once' => true,
        ...$scope,
    ]);
    $this->teamSecret = $shared('team', 'TEAM_SECRET', 'team-locked-value', []);
    $this->serverSecret = $shared('server', 'SERVER_SECRET', 'server-locked-value', ['server_id' => $this->server->id]);
    $this->environmentSecret = $shared('environment', 'ENV_SECRET', 'environment-locked-value', ['environment_id' => $this->environment->id]);

    $compose = <<<'YAML'
services:
  web:
    image: nginx:alpine
    environment:
      LOCKED_TOKEN: ""
      PLAIN_TOKEN: ""
      TEAM_SECRET: '{{team.TEAM_SECRET}}'
      SERVER_SECRET: '{{server.SERVER_SECRET}}'
      ENV_SECRET: '{{environment.ENV_SECRET}}'
YAML;
    $this->service = Service::factory()->create([
        'environment_id' => $this->environment->id,
        'server_id' => $this->server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => $compose,
    ]);
    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => $compose,
    ]);

    foreach ([$this->service, $this->application] as $resource) {
        $resource->environment_variables()->create(['key' => 'LOCKED_TOKEN', 'value' => 'resource-locked-value', 'is_shown_once' => true]);
        $resource->environment_variables()->create(['key' => 'PLAIN_TOKEN', 'value' => 'plain-value']);
        $resource->parse();
    }

    $plainTextToken = Str::random(40);
    $token = $this->owner->tokens()->create([
        'name' => 'test-token',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['root'],
        'team_id' => $this->team->id,
    ]);
    $this->token = $token->getKey().'|'.$plainTextToken;
});

function storedGeneratedCompose(Application|Service $resource): string
{
    return (string) $resource->fresh()->docker_compose;
}

it('stores the resolved locked values before any change', function (string $resource) {
    expect(storedGeneratedCompose($this->{$resource}))
        ->toContain('team-locked-value')
        ->toContain('server-locked-value')
        ->toContain('environment-locked-value')
        ->toContain('resource-locked-value');
})->with(['service', 'application']);

it('removes the old value of a locked shared variable from the stored compose', function (string $method, Closure $path, array $payload, string $oldValue) {
    $this->withToken($this->token)->json($method, '/api/v1/'.$path($this), $payload)->assertSuccessful();

    expect(storedGeneratedCompose($this->service))->not->toContain($oldValue)
        ->and(storedGeneratedCompose($this->application))->not->toContain($oldValue);
})->with([
    'new value of a team variable' => ['PATCH', fn ($test) => "team/envs/{$test->teamSecret->id}", ['value' => 'team-new-value'], 'team-locked-value'],
    'renamed team variable' => ['PATCH', fn ($test) => "team/envs/{$test->teamSecret->id}", ['key' => 'TEAM_SECRET_2'], 'team-locked-value'],
    'deleted server variable' => ['DELETE', fn ($test) => "servers/{$test->server->uuid}/envs/{$test->serverSecret->id}", [], 'server-locked-value'],
    'new value of an environment variable' => ['PATCH', fn ($test) => "projects/{$test->project->uuid}/environments/{$test->environment->uuid}/envs/{$test->environmentSecret->id}", ['value' => 'environment-new-value'], 'environment-locked-value'],
]);

it('removes the old value of a locked resource variable from the stored compose', function (string $resource, string $method, string $path, array $payload) {
    $model = $this->{$resource};
    $variable = $model->environment_variables()->where('key', 'LOCKED_TOKEN')->firstOrFail();
    $path = str_replace(['{resource}', '{uuid}', '{env}'], [$resource.'s', $model->uuid, $variable->uuid], $path);
    if ($method === 'DELETE') {
        // The API deletes a variable of the Compose file only when another row has its key.
        DB::table('environment_variables')->insert(['uuid' => 'legacy-copy', 'value' => null] + Arr::except($variable->getAttributes(), ['id']));
    }

    $this->withToken($this->token)->json($method, '/api/v1/'.$path, $payload)->assertSuccessful();

    expect(storedGeneratedCompose($model))->not->toContain('resource-locked-value');
})->with(['service', 'application'])->with([
    'new value' => ['PATCH', '{resource}/{uuid}/envs', ['key' => 'LOCKED_TOKEN', 'value' => 'resource-new-value']],
    'deleted while a copy stays' => ['DELETE', '{resource}/{uuid}/envs/{env}', []],
]);

it('removes the value of a variable that gets locked from the stored compose', function (string $resource) {
    $model = $this->{$resource};

    $this->withToken($this->token)
        ->patchJson("/api/v1/{$resource}s/{$model->uuid}/envs", ['key' => 'PLAIN_TOKEN', 'is_shown_once' => true])
        ->assertSuccessful();

    expect(storedGeneratedCompose($model))->not->toContain('plain-value');
})->with(['service', 'application']);

it('keeps the stored compose when an unlocked variable changes', function (string $resource) {
    $model = $this->{$resource};

    $this->withToken($this->token)
        ->patchJson("/api/v1/{$resource}s/{$model->uuid}/envs", ['key' => 'PLAIN_TOKEN', 'value' => 'plain-new-value'])
        ->assertSuccessful();

    expect(storedGeneratedCompose($model))->toContain('resource-locked-value');
})->with(['service', 'application']);

it('removes the values of the old environment from the stored compose of a moved resource', function (string $resource) {
    $target = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    Livewire::test(ResourceOperations::class, ['resource' => $this->{$resource}])
        ->call('moveTo', $target->id)
        ->assertHasNoErrors();

    expect($this->{$resource}->fresh()->environment_id)->toBe($target->id)
        ->and(storedGeneratedCompose($this->{$resource}))->not->toContain('environment-locked-value');
})->with(['service', 'application']);

it('keeps the routing port that only the cleared compose knows for a legacy container', function () {
    $this->server->settings->update(['generate_exact_labels' => false]);
    $destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $legacy = Service::factory()->create([
        'service_type' => null,
        'environment_id' => $this->environment->id,
        'server_id' => $this->server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => "services:\n  web:\n    image: httpd:2.4-alpine\n    environment:\n      - SERVICE_URL_WEB\n",
        'docker_compose' => "services:\n  web:\n    image: httpd:2.4-alpine\n    labels:\n      - traefik.http.services.web.loadbalancer.server.port=3000\n",
    ]);
    ServiceApplication::create(['name' => 'web', 'service_id' => $legacy->id, 'image' => 'httpd:2.4-alpine', 'fqdn' => 'https://legacy.example.com']);

    $this->withToken($this->token)
        ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->uuid}/envs/{$this->environmentSecret->id}", ['value' => 'environment-new-value'])
        ->assertSuccessful();

    expect($legacy->fresh()->docker_compose)->toBeNull();
    $labels = collect($legacy->fresh()->parse()['services']['web']['labels']);
    expect($labels->filter(fn (string $label): bool => str_contains($label, '.loadbalancer.server.port='))->all())
        ->not->toBeEmpty()
        ->each->toEndWith('=3000');
});
