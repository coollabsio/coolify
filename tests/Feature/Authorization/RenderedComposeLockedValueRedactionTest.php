<?php

use App\Livewire\Project\Application\General;
use App\Livewire\Project\Service\EditCompose;
use App\Livewire\Project\Service\StackForm;
use App\Livewire\Project\Shared\EnvironmentVariable\All;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

const LOCKED_COMPOSE_RAW = <<<'YAML'
services:
  web:
    image: nginx:alpine
    environment:
      LOCKED_TOKEN: ""
      PLAIN_TOKEN: ""
      TEAM_SECRET: '{{team.TEAM_SECRET}}'
      SERVER_SECRET: '{{server.SERVER_SECRET}}'
YAML;

beforeEach(function () {
    Queue::fake();
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    SharedEnvironmentVariable::create([
        'type' => 'team',
        'key' => 'TEAM_SECRET',
        'value' => 'team-shared-locked-secret',
        'team_id' => $this->team->id,
        'is_shown_once' => true,
    ]);

    SharedEnvironmentVariable::create([
        'type' => 'server',
        'key' => 'SERVER_SECRET',
        'value' => 'server-shared-locked-secret',
        'team_id' => $this->team->id,
        'server_id' => $server->id,
        'is_shown_once' => true,
    ]);

    $this->service = Service::factory()->create([
        'environment_id' => $this->environment->id,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => LOCKED_COMPOSE_RAW,
    ]);
    $this->application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => LOCKED_COMPOSE_RAW,
    ]);

    foreach ([$this->service, $this->application] as $resource) {
        $resource->environment_variables()->create(['key' => 'LOCKED_TOKEN', 'value' => 'env-locked-secret-value', 'is_shown_once' => true]);
        $resource->environment_variables()->create(['key' => 'PLAIN_TOKEN', 'value' => 'plain-visible-value']);
        $resource->parse();
        $resource->refresh();
    }
});

function lockedComposeApiToken(): string
{
    $plainTextToken = Str::random(40);
    $token = test()->owner->tokens()->create([
        'name' => 'test-token',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['read', 'read:sensitive'],
        'team_id' => test()->team->id,
    ]);

    return $token->getKey().'|'.$plainTextToken;
}

function expectLockedValuesRedacted(?string $text): void
{
    expect($text)->not->toContain('env-locked-secret-value')
        ->not->toContain('team-shared-locked-secret')
        ->not->toContain('server-shared-locked-secret')
        ->toContain('<locked>')
        ->toContain('plain-visible-value');
}

function expectStoredComposeKeepsRealValues(Application|Service $resource): void
{
    expect($resource->fresh()->docker_compose)
        ->not->toContain('<locked>')
        ->toContain('env-locked-secret-value')
        ->toContain('team-shared-locked-secret')
        ->toContain('server-shared-locked-secret');
}

it('writes the locked values into the generated compose that deployments use', function (string $resource) {
    expectStoredComposeKeepsRealValues($this->{$resource});
})->with(['service', 'application']);

it('hides locked values in the service compose that an owner sees', function (string $component) {
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    $livewire = Livewire::test($component, ['service' => $this->service, 'serviceId' => $this->service->id]);

    expectLockedValuesRedacted($livewire->get('dockerCompose'));
    expect(json_encode($livewire->snapshot).$livewire->html())
        ->not->toContain('env-locked-secret-value')
        ->not->toContain('team-shared-locked-secret')
        ->not->toContain('server-shared-locked-secret');
})->with(['stack form' => [StackForm::class], 'compose editor' => [EditCompose::class]]);

it('hides locked values in the application compose that an owner sees', function () {
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    $livewire = Livewire::test(General::class, ['application' => $this->application]);

    expectLockedValuesRedacted($livewire->get('dockerCompose'));
    expect(json_encode($livewire->snapshot).$livewire->html())
        ->not->toContain('env-locked-secret-value')
        ->not->toContain('team-shared-locked-secret')
        ->not->toContain('server-shared-locked-secret');
});

it('keeps the real generated compose when an owner saves the service stack form', function () {
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    Livewire::test(StackForm::class, ['service' => $this->service])
        ->call('submit')
        ->assertHasNoErrors();

    expectStoredComposeKeepsRealValues($this->service);
});

it('keeps the real generated compose when an owner saves the application form', function () {
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    Livewire::test(General::class, ['application' => $this->application])
        ->call('submit')
        ->assertHasNoErrors();

    expectStoredComposeKeepsRealValues($this->application);
});

it('hides locked values in the generated compose returned by the API', function (string $resource) {
    $path = $resource === 'service'
        ? '/api/v1/services/'.$this->service->uuid
        : '/api/v1/applications/'.$this->application->uuid;

    $response = $this->withToken(lockedComposeApiToken())->getJson($path)->assertOk();

    expectLockedValuesRedacted($response->json('docker_compose'));
    expect($response->json('docker_compose_raw'))->toBe(LOCKED_COMPOSE_RAW);
})->with(['service', 'application']);

it('hides locked values in the generated compose returned by the resource list API', function () {
    $response = $this->withToken(lockedComposeApiToken())->getJson('/api/v1/resources')->assertOk();

    foreach ([$this->service, $this->application] as $resource) {
        expectLockedValuesRedacted(collect($response->json())->firstWhere('uuid', $resource->uuid)['docker_compose']);
    }
});

it('hides locked values in the generated compose returned by the environment API', function (string $relation, string $resource) {
    $response = $this->withToken(lockedComposeApiToken())
        ->getJson("/api/v1/projects/{$this->project->uuid}/{$this->environment->uuid}")
        ->assertOk();

    expectLockedValuesRedacted($response->json("{$relation}.0.docker_compose"));
    expect($response->json("{$relation}.0.uuid"))->toBe($this->{$resource}->uuid)
        ->and($response->json("{$relation}.0.docker_compose_raw"))->toBe(LOCKED_COMPOSE_RAW);
})->with([
    'service' => ['services', 'service'],
    'application' => ['applications', 'application'],
]);

describe('a reader who cannot read a referenced shared variable', function () {
    beforeEach(function () {
        SharedEnvironmentVariable::create([
            'type' => 'team',
            'key' => 'TEAM_PLAIN',
            'value' => 'team-unlocked-secret',
            'team_id' => $this->team->id,
        ]);
        SharedEnvironmentVariable::create([
            'type' => 'team',
            'key' => 'TEAM_VIA_VARIABLE',
            'value' => 'team-secret-via-variable',
            'team_id' => $this->team->id,
        ]);
        foreach ([$this->service, $this->application] as $resource) {
            $resource->forceFill(['docker_compose_raw' => LOCKED_COMPOSE_RAW."\n      TEAM_PLAIN: '{{team.TEAM_PLAIN}}'\n"])->saveQuietly();
            // A variable of the resource that references a shared variable fills an empty compose value.
            $resource->environment_variables()->where('key', 'PLAIN_TOKEN')->first()->update(['value' => '{{team.TEAM_VIA_VARIABLE}}']);
            $resource->parse();
            $resource->refresh();
        }

        $this->reader = User::factory()->create();
        $this->team->members()->attach($this->reader->id, ['role' => 'member', 'access' => json_encode([
            ['scope' => 'resource', 'uuid' => $this->service->uuid, 'levels' => ['read', 'read:sensitive']],
            ['scope' => 'resource', 'uuid' => $this->application->uuid, 'levels' => ['read', 'read:sensitive']],
        ])]);
    });

    it('hides its value in the generated compose returned by the API', function (string $resource) {
        expect($this->{$resource}->fresh()->docker_compose)->toContain('team-unlocked-secret')->toContain('team-secret-via-variable');

        $token = $this->reader->createToken('reader', ['read', 'read:sensitive'], null, $this->team->id);
        $token->accessToken->forceFill(['scopes' => [
            ['scope' => 'resource', 'uuid' => $this->service->uuid],
            ['scope' => 'resource', 'uuid' => $this->application->uuid],
        ]])->save();
        $token = $token->plainTextToken;
        $path = $resource === 'service' ? '/api/v1/services/' : '/api/v1/applications/';

        $compose = $this->withToken($token)->getJson($path.$this->{$resource}->uuid)->assertOk()->json('docker_compose');

        expect($compose)->not->toContain('team-unlocked-secret')->not->toContain('team-secret-via-variable')->toContain('<locked>');
    })->with(['service', 'application']);

    it('shows its value to an owner', function (string $resource) {
        $path = $resource === 'service' ? '/api/v1/services/' : '/api/v1/applications/';

        expect($this->withToken(lockedComposeApiToken())->getJson($path.$this->{$resource}->uuid)->assertOk()->json('docker_compose'))
            ->toContain('team-unlocked-secret')->toContain('team-secret-via-variable');
    })->with(['service', 'application']);
});

it('clears the generated compose when the build pack changes away from Docker Compose', function () {
    $this->application->update(['build_pack' => 'dockerfile']);

    expect($this->application->fresh()->docker_compose)->toBeNull()
        ->and($this->application->fresh()->docker_compose_raw)->toBeNull();
});

describe('an application with only a generated compose', function () {
    beforeEach(function () {
        $this->application->forceFill(['docker_compose_raw' => null])->saveQuietly();
        $this->application->refresh();
    });

    it('hides locked values on the environment variables page', function () {
        $this->actingAs($this->owner);
        session(['currentTeam' => $this->team]);

        $livewire = Livewire::test(All::class, ['resource' => $this->application])->call('loadEnvironmentVariables');

        expect(json_encode($livewire->snapshot).$livewire->html())
            ->toContain('PLAIN_TOKEN')
            ->not->toContain('env-locked-secret-value')
            ->not->toContain('team-shared-locked-secret')
            ->not->toContain('server-shared-locked-secret');
    });

    it('hides locked shared values in the generated compose returned by the API', function () {
        expectLockedValuesRedacted($this->withToken(lockedComposeApiToken())
            ->getJson('/api/v1/applications/'.$this->application->uuid)->assertOk()->json('docker_compose'));
    });
});

it('hides the whole locked value when another locked value overlaps its start', function (string $resource) {
    // The text of this locked value ends with the first characters of the locked shared variable.
    $this->{$resource}->environment_variables()->create(['key' => 'OVERLAP', 'value' => 'TEAM_SECRET: team', 'is_shown_once' => true]);
    $path = $resource === 'service' ? '/api/v1/services/' : '/api/v1/applications/';

    $compose = $this->withToken(lockedComposeApiToken())->getJson($path.$this->{$resource}->uuid)->assertOk()->json('docker_compose');

    expect($compose)->not->toContain('shared-locked-secret')
        ->toContain('<locked>');
})->with(['service', 'application']);
