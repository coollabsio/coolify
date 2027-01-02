<?php

use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Factory as HttpFactory;
use Illuminate\Support\Facades\Http;
use Illuminate\Testing\TestResponse;
use Inertia\Testing\AssertableInertia;

uses(RefreshDatabase::class);

/*
 * The `Environment access` setting on the Svelte integration tokens page (Web\Security\IntegrationTokenController),
 * like Livewire IntegrationTokenForm and IntegrationTokenEditor.
 */

beforeEach(function () {
    InstanceSettings::query()->forceCreate(['id' => 0]);
    Http::fake(['https://api.doppler.com/v3/me' => Http::response(['type' => 'service_token'])]);

    $this->team = Team::factory()->create();
    $this->admin = User::factory()->create();
    $this->admin->teams()->attach($this->team, ['role' => 'admin']);
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);

    $this->project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'Shop']);
    $this->project->environments()->delete();
    $this->production = Environment::factory()->create(['project_id' => $this->project->id, 'name' => 'production', 'uuid' => 'env-production']);
    $this->staging = Environment::factory()->create(['project_id' => $this->project->id, 'name' => 'staging', 'uuid' => 'env-staging']);

    $otherProject = Project::factory()->create(['team_id' => Team::factory()->create()->id, 'name' => 'Other team']);
    $this->foreign = Environment::factory()->create(['project_id' => $otherProject->id, 'name' => 'foreign', 'uuid' => 'env-foreign']);
});

function createSvelteToken(array $input = []): TestResponse
{
    return test()->postJson('/security/integration-tokens', [
        'teamId' => test()->team->id,
        'provider' => 'doppler',
        'name' => 'Orders',
        'token' => 'dp.st.production.secret',
        'capabilities' => ['secrets'],
        'environmentAccess' => null,
        ...$input,
    ]);
}

function updateSvelteToken(IntegrationToken $token, ?array $loaded, mixed $selected, array $input = []): TestResponse
{
    return test()->postJson("/security/integration-tokens/{$token->uuid}", [
        'name' => $token->name,
        'newToken' => '',
        'capabilities' => $token->capabilities,
        'loadedEnvironmentAccess' => $loaded,
        'environmentAccess' => $selected,
        ...$input,
    ]);
}

function svelteSecretToken(?array $access): IntegrationToken
{
    $token = IntegrationToken::factory()->create([
        'team_id' => test()->team->id,
        'provider' => 'doppler',
        'name' => 'Orders',
        'token' => 'dp.st.production.secret',
        'capabilities' => ['secrets'],
    ]);
    $token->syncEnvironmentAccess($access);

    return $token->fresh();
}

test('a new secret manager token gets the chosen environment access', function (?array $selected, ?array $stored) {
    createSvelteToken(['environmentAccess' => $selected])->assertOk();

    expect(IntegrationToken::query()->sole()->environmentAccess())->toBe($stored);
})->with([
    'all team environments' => [null, null],
    'one environment' => [['env-staging'], ['env-staging']],
    'no environment' => [[], []],
    'an environment that was deleted while the form was open' => [['env-staging', 'env-deleted'], ['env-staging']],
    'an environment of another team' => [['env-staging', 'env-foreign'], ['env-staging']],
]);

test('a new token is not saved with an invalid environment access', function (array $input) {
    createSvelteToken($input)->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->has('errors.environmentAccess')->has('tokens', 0));

    expect(IntegrationToken::query()->exists())->toBeFalse();
})->with([
    'text' => [['environmentAccess' => 'env-staging']],
    'a duplicate' => [['environmentAccess' => ['env-staging', 'env-staging']]],
    'keys instead of a list' => [['environmentAccess' => ['a' => 'env-staging']]],
    'a list in the list' => [['environmentAccess' => [['env-staging']]]],
]);

test('a new token is not saved when the environment access is missing', function () {
    $this->postJson('/security/integration-tokens', [
        'teamId' => $this->team->id,
        'provider' => 'doppler',
        'name' => 'Orders',
        'token' => 'dp.st.production.secret',
        'capabilities' => ['secrets'],
    ])->assertOk();

    expect(IntegrationToken::query()->exists())->toBeFalse();
});

test('an admin changes the environment access of a token', function (?array $from, ?array $to) {
    $token = svelteSecretToken($from);

    updateSvelteToken($token, $from, $to)->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->where('tokens.0.environmentAccess', $to));

    expect($token->fresh()->environmentAccess())->toBe($to);
})->with([
    'restrict' => [null, ['env-staging']],
    'move' => [['env-production'], ['env-staging']],
    'block all' => [['env-production'], []],
    'allow all' => [['env-production'], null],
]);

test('a rename from a form that is older than the stored access keeps the stored access', function () {
    $token = svelteSecretToken(['env-staging']);

    updateSvelteToken($token, ['env-production', 'env-staging'], ['env-production', 'env-staging'], ['name' => 'Renamed'])->assertOk();

    expect($token->fresh()->name)->toBe('Renamed')
        ->and($token->fresh()->environmentAccess())->toBe(['env-staging']);
});

test('an access change from a form that is older than the stored access is refused and shows the stored access', function (?array $loaded, ?array $selected) {
    $token = svelteSecretToken(['env-staging']);

    updateSvelteToken($token, $loaded, $selected, ['name' => 'Renamed'])->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('errors.environmentAccess', 'The environment access of this token changed after you opened this page. The current access is shown now. Make your changes again.')
            ->missing('errors.newToken')
            ->where('tokens.0.environmentAccess', ['env-staging']));

    expect($token->fresh()->name)->toBe('Orders')
        ->and($token->fresh()->environmentAccess())->toBe(['env-staging']);
})->with([
    'another list' => [['env-production', 'env-staging'], ['env-production']],
    'opened with all environments' => [null, ['env-production']],
    'to all environments' => [['env-production'], null],
]);

test('a save does not restore access that another admin removes during the provider check', function (?array $loaded, ?array $selected, string $name, string $secret) {
    $token = svelteSecretToken($loaded);
    Http::swap(new HttpFactory);
    Http::fake(['https://api.doppler.com/v3/me' => function () use ($token) {
        $token->fresh()->syncEnvironmentAccess([]);

        return Http::response(['type' => 'service_token']);
    }]);

    updateSvelteToken($token, $loaded, $selected, ['name' => 'Renamed', 'newToken' => 'dp.st.rotated'])->assertOk();

    expect($token->fresh()->environmentAccess())->toBe([])
        ->and($token->fresh()->name)->toBe($name)
        ->and($token->fresh()->token)->toBe($secret);
})->with([
    'a changed access refuses the save' => [['env-production', 'env-staging'], ['env-production'], 'Orders', 'dp.st.production.secret'],
    'a changed access from all environments refuses the save' => [null, ['env-production'], 'Orders', 'dp.st.production.secret'],
    'an unchanged access saves the other fields' => [['env-production', 'env-staging'], ['env-production', 'env-staging'], 'Renamed', 'dp.st.rotated'],
]);

test('an update without the environment access does not give access to all environments', function (string $missing) {
    $token = svelteSecretToken(['env-staging']);
    $input = ['name' => 'Renamed', 'capabilities' => ['secrets'], 'loadedEnvironmentAccess' => ['env-staging'], 'environmentAccess' => ['env-staging']];
    unset($input[$missing]);

    $this->postJson("/security/integration-tokens/{$token->uuid}", $input)->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->has('errors.environmentAccess'));

    expect($token->fresh()->name)->toBe('Orders')
        ->and($token->fresh()->environmentAccess())->toBe(['env-staging']);
})->with(['environmentAccess', 'loadedEnvironmentAccess']);

test('an update never grants an environment of another team', function () {
    $token = svelteSecretToken(['env-staging']);

    updateSvelteToken($token, ['env-staging'], ['env-production', 'env-foreign'])->assertOk();

    expect($token->fresh()->environmentAccess())->toBe(['env-production'])
        ->and($token->fresh()->allowsEnvironment($this->team->id, $this->foreign->id))->toBeFalse();
});

test('a member cannot read or set the environment access', function () {
    $token = svelteSecretToken(['env-staging']);
    $member = User::factory()->create();
    $member->teams()->attach($this->team, ['role' => 'member']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    $this->get('/security/integration-tokens?ui=svelte')->assertForbidden();
    createSvelteToken(['name' => 'Created by member'])->assertForbidden();
    updateSvelteToken($token, ['env-staging'], null)->assertForbidden();

    expect(IntegrationToken::query()->sole()->environmentAccess())->toBe(['env-staging']);
});

test('an admin of another team cannot change the environment access', function () {
    $token = svelteSecretToken(['env-staging']);
    $otherTeam = Team::factory()->create();
    $otherAdmin = User::factory()->create();
    $otherAdmin->teams()->attach($otherTeam, ['role' => 'admin']);
    $this->actingAs($otherAdmin);
    session(['currentTeam' => $otherTeam]);

    updateSvelteToken($token, ['env-staging'], null)->assertNotFound();

    expect($token->fresh()->environmentAccess())->toBe(['env-staging']);
});

test('a DNS token does not store an environment access', function () {
    fakeHetznerDns(zones: [[['id' => 11, 'name' => 'example.com', 'mode' => 'primary']]]);

    createSvelteToken(['provider' => 'hetzner', 'token' => 'hetzner-token', 'capabilities' => ['dns'], 'automaticDns' => true, 'environmentAccess' => ['env-staging']])->assertOk();
    $token = IntegrationToken::query()->sole();
    updateSvelteToken($token, null, ['env-staging'], ['name' => 'Renamed', 'automaticDns' => true])->assertOk();

    expect($token->fresh()->name)->toBe('Renamed')
        ->and($token->fresh()->restrict_to_environments)->toBeFalse()
        ->and($token->environments()->count())->toBe(0);
});

test('the page has the environments of the team and the resources that use each token', function () {
    $token = svelteSecretToken(['env-production']);
    $destination = Server::factory()->create(['team_id' => $this->team->id])->standaloneDockers()->firstOrFail();
    foreach (['Orders API' => $this->production, 'Preview API' => $this->staging] as $name => $environment) {
        Application::factory()->create([
            'name' => $name,
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ])->secretManagerLinks()->create(['name' => 'default', 'integration_token_id' => $token->id]);
    }

    $this->get('/security/integration-tokens?ui=svelte')->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('environmentProjects', [[
            'uuid' => $this->project->uuid,
            'name' => 'Shop',
            'environments' => [['uuid' => 'env-production', 'name' => 'production'], ['uuid' => 'env-staging', 'name' => 'staging']],
        ]])
        ->where('tokens.0.environmentAccess', ['env-production'])
        ->where('tokens.0.resourcesWithAccess', [['environmentUuid' => 'env-production', 'label' => 'Shop / production / Orders API']]));
});

test('the audit log records the environment access of a new token', function (?array $access, array|string $recorded) {
    createSvelteToken(['environmentAccess' => $access])->assertOk();

    expect(AuditEvent::query()->where('event', 'ui.integration_token.created')->sole()->metadata['environment_uuids'])->toBe($recorded);
})->with([
    'all team environments' => [null, 'all'],
    'selected environments' => [['env-staging'], ['env-staging']],
]);
