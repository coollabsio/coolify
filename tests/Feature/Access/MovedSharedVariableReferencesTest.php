<?php

use App\Livewire\Project\Shared\ResourceOperations;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Once;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    config()->set('app.maintenance.store', 'array');
    config()->set('cache.default', 'array');
    InstanceSettings::query()->delete();
    $settings = new InstanceSettings(['is_api_enabled' => true]);
    $settings->id = 0;
    $settings->save();
    Once::flush();

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);

    $this->sandbox = Project::factory()->create(['team_id' => $this->team->id]);
    $this->sandboxEnvironment = Environment::factory()->create(['project_id' => $this->sandbox->id]);
    $this->billing = Project::factory()->create(['team_id' => $this->team->id]);
    $this->billingStaging = Environment::factory()->create(['project_id' => $this->billing->id]);
    SharedEnvironmentVariable::create(['type' => 'project', 'key' => 'STRIPE_KEY', 'value' => 'billing-project-secret', 'team_id' => $this->team->id, 'project_id' => $this->billing->id]);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $this->application = Application::factory()->create([
        'environment_id' => $this->sandboxEnvironment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->application->environment_variables()->create(['key' => 'LEAK', 'value' => '{{project.STRIPE_KEY}}']);

    $this->member = User::factory()->create();
    $access = [
        ['scope' => 'project', 'uuid' => $this->sandbox->uuid, 'levels' => ['write', 'deploy']],
        ['scope' => 'environment', 'uuid' => $this->billingStaging->uuid, 'levels' => ['write', 'deploy']],
    ];
    $this->team->members()->attach($this->member->id, ['role' => 'member', 'access' => json_encode($access)]);
});

afterEach(function () {
    Server::flushIdentityMap();
});

function movedReferencesToken(User $user, Team $team, ?array $scopes = null): string
{
    $token = $user->createToken('moved-references', ['read', 'write', 'deploy'], null, $team->id);
    $token->accessToken->forceFill(['scopes' => $scopes])->save();

    return $token->plainTextToken;
}

test('a member cannot move a resource with a project variable reference into a project whose variables the member cannot read', function () {
    $token = movedReferencesToken($this->member, $this->team, [
        ['scope' => 'project', 'uuid' => $this->sandbox->uuid],
        ['scope' => 'environment', 'uuid' => $this->billingStaging->uuid],
    ]);

    $this->withToken($token)->postJson("/api/v1/applications/{$this->application->uuid}/move", [
        'environment_uuid' => $this->billingStaging->uuid,
    ])->assertUnprocessable();

    expect($this->application->fresh()->environment_id)->toBe($this->sandboxEnvironment->id);
});

test('a member cannot move or clone such a resource in the UI', function (string $method) {
    $this->actingAs($this->member);
    session(['currentTeam' => $this->team]);
    $applications = Application::count();

    $component = Livewire::test(ResourceOperations::class, ['resource' => $this->application]);
    $method === 'moveTo'
        ? $component->call('moveTo', $this->billingStaging->id)
        : $component->call('cloneTo', $this->application->destination->uuid, $this->billingStaging->id);

    expect($this->application->fresh()->environment_id)->toBe($this->sandboxEnvironment->id)
        ->and(Application::count())->toBe($applications);
})->with(['moveTo', 'cloneTo']);

test('an owner can move the resource into that project', function () {
    $this->withToken(movedReferencesToken($this->owner, $this->team))->postJson("/api/v1/applications/{$this->application->uuid}/move", [
        'environment_uuid' => $this->billingStaging->uuid,
    ])->assertOk();

    expect($this->application->fresh()->environment_id)->toBe($this->billingStaging->id);
});
