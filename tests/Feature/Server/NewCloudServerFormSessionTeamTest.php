<?php

use App\Livewire\Server\New\ByDigitalOcean;
use App\Livewire\Server\New\ByHetzner;
use App\Livewire\Server\New\ByHostinger;
use App\Livewire\Server\New\ByVultr;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Once;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['id' => 0]));

    // The team with the cloud provider tokens and the cloud-init script.
    $this->team = Team::factory()->create();
    $this->team->members()->attach(User::factory()->create()->id, ['role' => 'owner']);
    $this->script = CloudInitScript::query()->create([
        'team_id' => $this->team->id,
        'name' => 'Bootstrap',
        'script' => "#cloud-config\nusers:\n  - name: deploy\n    passwd: team-cloud-init-secret\n",
    ]);

    // A user of that team who also owns the personal team every user gets.
    $this->user = User::factory()->create();
    $this->ownTeam = $this->user->teams()->sole();

    Http::preventStrayRequests();
    Http::fake(['*' => Http::response([], 200)]);
});

function newCloudServerFormActAs(User $user, Team $sessionTeam): void
{
    test()->actingAs($user->fresh());
    session(['currentTeam' => $sessionTeam]);
    Cache::flush();
    Once::flush();
}

function newCloudServerFormToken(Team $team, string $provider): CloudProviderToken
{
    return CloudProviderToken::factory()->create(['team_id' => $team->id, 'provider' => $provider]);
}

dataset('cloud provider forms', [
    'hetzner' => [ByHetzner::class, 'hetzner', 'loadHetznerData'],
    'vultr' => [ByVultr::class, 'vultr', 'loadVultrData'],
    'digital-ocean' => [ByDigitalOcean::class, 'digitalocean', 'loadDigitalOceanData'],
    'hostinger' => [ByHostinger::class, 'hostinger', 'loadHostingerData'],
]);

test('a form opened on an own team does not list the tokens of a team where the user is a member', function (string $component, string $provider) {
    newCloudServerFormToken($this->team, $provider);
    $this->team->members()->attach($this->user->id, ['role' => 'member']);

    newCloudServerFormActAs($this->user, $this->ownTeam);
    $form = Livewire::test($component)->assertOk();

    newCloudServerFormActAs($this->user, $this->team);

    $form->call('loadTokens')->assertForbidden();
})->with('cloud provider forms');

test('a form opened on an own team does not read the cloud-init scripts of a team where the user is a member', function (string $component, string $action) {
    $this->team->members()->attach($this->user->id, ['role' => 'member']);

    newCloudServerFormActAs($this->user, $this->ownTeam);
    $form = Livewire::test($component)->assertOk();

    newCloudServerFormActAs($this->user, $this->team);

    if ($action === 'list') {
        $form->call('loadSavedCloudInitScripts')->assertForbidden();
    } else {
        $form->set('selected_cloud_init_script_id', $this->script->id)->assertForbidden();
    }
})->with([
    'hetzner' => [ByHetzner::class],
    'vultr' => [ByVultr::class],
    'digital-ocean' => [ByDigitalOcean::class],
])->with(['list', 'select']);

test('a demoted admin cannot use the team token from a form that is still open', function (string $component, string $provider, string $loadProviderData, string $sessionTeam) {
    $token = newCloudServerFormToken($this->team, $provider);
    $this->team->members()->attach($this->user->id, ['role' => 'admin']);

    newCloudServerFormActAs($this->user, $this->team);
    $form = Livewire::test($component)->assertOk()->set('selected_token_id', $token->id)->assertOk();

    $this->team->members()->updateExistingPivot($this->user->id, ['role' => 'member']);

    // Either still on the team of the token, or on the own team where the user may see cloud provider tokens.
    newCloudServerFormActAs($this->user, $sessionTeam === 'own team' ? $this->ownTeam : $this->team);

    $form->call($loadProviderData)->assertForbidden();

    Http::assertNothingSent();
})->with('cloud provider forms')->with(['team of the token', 'own team']);

test('an admin keeps using the form on the team it was opened for', function (string $component, string $provider, string $loadProviderData) {
    $token = newCloudServerFormToken($this->team, $provider);
    $this->team->members()->attach($this->user->id, ['role' => 'admin']);

    newCloudServerFormActAs($this->user, $this->team);

    Livewire::test($component)
        ->assertOk()
        ->call('loadTokens')
        ->assertOk()
        ->set('selected_token_id', $token->id)
        ->call($loadProviderData)
        ->assertOk();

    Http::assertSent(fn ($request) => $request->hasHeader('Authorization', 'Bearer '.$token->token));
})->with('cloud provider forms');
