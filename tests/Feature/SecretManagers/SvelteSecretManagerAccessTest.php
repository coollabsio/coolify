<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Inertia\Testing\AssertableInertia;

/*
 * The "Secret manager" part of the Svelte environment variables page when the token of a source does not allow the
 * environment of the resource (EnvironmentVariables\SecretManagerController). The Livewire page has the same rules
 * in SecretManagerLinksComponentTest.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    Server::flushIdentityMap();
    Http::fake(['https://vault.example.com/*' => Http::response(['data' => ['data' => ['API_KEY' => 'secret-value', 'DB_PASSWORD' => 'secret-value']]])]);

    $this->team = Team::factory()->create();
    $owner = User::factory()->create();
    $owner->teams()->attach($this->team, ['role' => 'owner']);
    $this->member = User::factory()->create();
    $this->member->teams()->attach($this->team, ['role' => 'member']);

    $destination = Server::factory()->create(['team_id' => $this->team->id])->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = $project->environments()->firstOrFail();
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
    ]);
    $this->path = "/project/{$project->uuid}/environment/{$environment->uuid}/application/{$this->application->uuid}";

    $this->createToken = fn (string $name, string $provider = 'vault', string $secret = 'hvs.token') => IntegrationToken::factory()->create([
        'team_id' => $this->team->id,
        'name' => $name,
        'provider' => $provider,
        'token' => $secret,
        'capabilities' => ['secrets'],
        'metadata' => $provider === 'vault' ? ['base_url' => 'https://vault.example.com'] : null,
    ]);
    $this->token = ($this->createToken)('Production Vault');
    $this->settings = ['mount' => 'secret', 'path' => 'private-path'];
    $this->application->secretManagerLink()->create(['integration_token_id' => $this->token->id, 'settings' => $this->settings]);

    $this->actingAs($owner);
    session(['currentTeam' => $this->team]);
});

it('hides the details of revoked sources from the page', function (string $role) {
    $this->application->secretManagerLinks()->create(['name' => 'urls', 'integration_token_id' => $this->token->id, 'settings' => $this->settings]);
    $this->token->syncEnvironmentAccess([]);
    if ($role === 'member') {
        $this->actingAs($this->member);
    }

    $response = $this->get("{$this->path}/environment-variables")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.secretManager.link', ['unavailable' => true])
            ->where('sectionProps.secretManager.otherSources', [['name' => 'urls', 'reference' => '{{vault.urls.KEY}}', 'unavailable' => true]])
            ->where('sectionProps.secretManager.hasTokens', false)
            ->where('sectionProps.secretManager.tokens', []));

    expect($response->getContent())->not->toContain('Production Vault')
        ->not->toContain('private-path')
        ->not->toContain($this->token->uuid);
})->with(['owner', 'member']);

it('shows the details of sources that the environment can use', function () {
    $this->application->secretManagerLinks()->create(['name' => 'urls', 'integration_token_id' => $this->token->id]);
    $this->token->syncEnvironmentAccess([$this->application->environment->uuid]);

    $this->get("{$this->path}/environment-variables")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.secretManager.link.unavailable', false)
            ->where('sectionProps.secretManager.link.tokenUuid', $this->token->uuid)
            ->where('sectionProps.secretManager.link.tokenName', 'Production Vault')
            ->where('sectionProps.secretManager.link.settings', $this->settings)
            ->where('sectionProps.secretManager.otherSources.0.unavailable', false)
            ->where('sectionProps.secretManager.otherSources.0.tokenName', 'Production Vault'));
});

it('refuses to use a source after its access is removed while the page is open', function () {
    $this->postJson("{$this->path}/secret-manager/keys")->assertOk()->assertJsonPath('keys', ['API_KEY', 'DB_PASSWORD']);
    $this->postJson("{$this->path}/secret-manager/reference", ['key' => 'API_KEY'])->assertOk()->assertJsonPath('toasts.0.type', 'success');
    $this->token->syncEnvironmentAccess([]);

    $this->postJson("{$this->path}/secret-manager/keys")->assertOk()->assertExactJson(['unavailable' => true, 'toasts' => []]);
    $this->postJson("{$this->path}/secret-manager/reference", ['key' => 'DB_PASSWORD'])->assertOk()->assertExactJson(['toasts' => []]);
    $this->postJson("{$this->path}/secret-manager/import")->assertOk()->assertExactJson(['toasts' => []]);
    $this->postJson("{$this->path}/secret-manager/settings", ['settings' => ['mount' => 'secret', 'path' => 'other-path']])->assertOk()->assertExactJson(['toasts' => []]);

    expect($this->application->environment_variables()->pluck('key')->all())->toBe(['API_KEY'])
        ->and($this->application->secretManagerLink()->first()->settings)->toBe($this->settings);
    Http::assertSentCount(1);
});

it('replaces a revoked source without its old settings', function (array $payload) {
    $new = ($this->createToken)('Sandbox Vault');
    $this->token->syncEnvironmentAccess([]);

    $this->postJson("{$this->path}/secret-manager/token", ['integration_token_uuid' => $new->uuid, ...$payload])
        ->assertOk()->assertJsonPath('toasts.0.type', 'success');

    $link = $this->application->secretManagerLink()->first();
    expect($link->integration_token_id)->toBe($new->id)
        ->and($link->settings)->toBeNull();
})->with([
    'settings left out' => [[]],
    'settings of an open page' => [['settings' => ['mount' => 'secret', 'path' => 'private-path']]],
]);

it('keeps the settings only for a token of the same provider and type', function (string $provider, string $secret, array $settings, string $newProvider, string $newSecret, ?array $expected) {
    $old = ($this->createToken)('Old', $provider, $secret);
    $new = ($this->createToken)('New', $newProvider, $newSecret);
    $this->application->secretManagerLink()->update(['integration_token_id' => $old->id, 'settings' => $settings]);

    $this->postJson("{$this->path}/secret-manager/token", ['integration_token_uuid' => $new->uuid])
        ->assertOk()->assertJsonPath('toasts.0.type', 'success');

    expect($this->application->secretManagerLink()->first()->settings)->toBe($expected);
})->with([
    'same provider' => ['vault', 'hvs.old', ['mount' => 'secret', 'path' => 'app'], 'vault', 'hvs.new', ['mount' => 'secret', 'path' => 'app']],
    'other provider' => ['vault', 'hvs.old', ['mount' => 'secret', 'path' => 'app'], 'infisical', 'secret', null],
    'other Doppler token type' => ['doppler', 'dp.st.old', ['project' => 'app', 'config' => 'prd'], 'doppler', 'dp.sa.new', null],
]);

it('refuses a token that does not allow the environment', function () {
    $new = ($this->createToken)('Sandbox Vault');
    $new->syncEnvironmentAccess([]);

    $this->postJson("{$this->path}/secret-manager/token", ['integration_token_uuid' => $new->uuid])->assertOk()->assertExactJson(['toasts' => []]);

    expect($this->application->secretManagerLink()->first()->integration_token_id)->toBe($this->token->id);
});

it('removes a revoked source', function () {
    $this->token->syncEnvironmentAccess([]);

    $this->postJson("{$this->path}/secret-manager/remove")->assertOk()->assertJsonPath('toasts.0.type', 'success');

    expect($this->application->secretManagerLinks()->exists())->toBeFalse();
});

it('offers the vault autocomplete only while the environment can use the source', function () {
    $this->get("{$this->path}/environment-variables")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->where('sectionProps.autocomplete.hasVaultSource', true));
    // The key names are cached now.
    $this->postJson("{$this->path}/environment-variables/vault-keys")->assertOk()->assertExactJson(['keys' => ['API_KEY', 'DB_PASSWORD']]);
    $this->token->syncEnvironmentAccess([]);

    $this->get("{$this->path}/environment-variables")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.autocomplete.hasVaultSource', false)
            ->where('sectionProps.autocomplete.vaultKeysUrl', null));
    $this->postJson("{$this->path}/environment-variables/vault-keys")->assertStatus(429)->assertJsonMissingPath('keys');
});
