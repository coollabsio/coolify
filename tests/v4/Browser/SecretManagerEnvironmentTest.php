<?php

use App\Models\Environment;
use App\Models\IntegrationToken;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

dataset('user interfaces', ['livewire', 'svelte']);

it('shows which resources lose access and saves the project selection after filtering', function (string $ui) {
    config()->set('ui.stack', $ui);
    $stack = seedBrowserResourceStack();
    Environment::factory()->create(['project_id' => $stack['project']->id, 'name' => 'production-only']);
    $staging = Environment::factory()->create(['project_id' => $stack['project']->id, 'name' => 'Staging']);
    $app = createBrowserApplication($stack, ['name' => 'Orders API']);
    $token = IntegrationToken::factory()->create([
        'team_id' => 0,
        'provider' => 'doppler',
        'name' => 'Orders',
        'capabilities' => ['secrets'],
    ]);
    $app->secretManagerLinks()->create(['name' => 'default', 'integration_token_id' => $token->id]);

    visit('/login?ui=livewire')->fill('email', 'test@example.com')->fill('password', 'password')
        ->click('Login')->assertSee('Dashboard')
        ->navigate('/security/integration-tokens')
        ->click('[aria-label="Edit Orders"]')
        ->assertSee('All team environments')
        ->click('button:visible:has-text("All team environments")')
        ->click('[role="option"]:visible:has-text("Selected environments")')
        ->assertSee('Orders API')
        ->assertSee('No environments selected')
        ->click('button:visible:has-text("Select all")')
        ->assertDontSee('Orders API')
        ->click('button:visible:has-text("Clear all")')
        ->assertSee('Orders API')
        ->assertSee('No environments selected')
        ->click('button:visible:has-text("Select all")')
        ->assertDontSee('Orders API')
        ->assertSee('production-only')
        ->fill('environmentSearch', 'stag')
        ->assertDontSee('production-only')
        ->click('label:visible:has-text("staging")')
        ->click('button:visible:has-text("Validate and save")')
        ->assertSee('Integration token updated successfully')
        ->screenshot(filename: "secret-manager-environment-access-{$ui}");

    expect($token->allowsEnvironment(0, $stack['environment']->id))->toBeTrue()
        ->and($token->allowsEnvironment(0, $staging->id))->toBeFalse();
})->with('user interfaces');

it('gives access only to the environments that the search shows', function (string $ui) {
    config()->set('ui.stack', $ui);
    $stack = seedBrowserResourceStack();
    $staging = Environment::factory()->create(['project_id' => $stack['project']->id, 'name' => 'staging']);
    $token = secretManagerToken('Orders');

    openSecretManagerToken('Orders')
        ->click('button:visible:has-text("All team environments")')
        ->click('[role="option"]:visible:has-text("Selected environments")')
        ->assertSee('No environments selected')
        ->fill('environmentSearch', 'stag')
        ->click('button:visible:has-text("Select all")')
        ->assertDontSee('No environments selected')
        ->screenshot(filename: "secret-manager-environment-search-{$ui}")
        ->click('button:visible:has-text("Validate and save")')
        ->assertSee('Integration token updated successfully');

    expect($token->allowsEnvironment(0, $staging->id))->toBeTrue()
        ->and($token->allowsEnvironment(0, $stack['environment']->id))->toBeFalse();
})->with('user interfaces');

it('keeps the access of environments that the search hides', function (string $ui) {
    config()->set('ui.stack', $ui);
    $stack = seedBrowserResourceStack();
    $staging = Environment::factory()->create(['project_id' => $stack['project']->id, 'name' => 'staging']);
    $app = createBrowserApplication($stack, ['name' => 'Orders API']);
    $token = secretManagerToken('Orders');
    $token->syncEnvironmentAccess([]);
    $app->secretManagerLinks()->create(['name' => 'default', 'integration_token_id' => $token->id]);

    openSecretManagerToken('Orders')
        ->assertSee('No environments selected')
        ->fill('environmentSearch', $stack['project']->name)
        ->click('button:visible:has-text("Select all")')
        ->assertDontSee('No environments selected')
        ->click('button:visible:has-text("Validate and save")')
        ->assertSee('Integration token updated successfully')
        ->fill('environmentSearch', $stack['environment']->name)
        ->click('button:visible:has-text("Clear all")')
        ->assertSee('Orders API')
        ->click('button:visible:has-text("Validate and save")')
        ->assertDontSee('Orders API');

    expect($token->allowsEnvironment(0, $staging->id))->toBeTrue()
        ->and($token->allowsEnvironment(0, $stack['environment']->id))->toBeFalse();
})->with('user interfaces');

it('does not save the token when Enter is pressed in the environment search', function (string $ui) {
    config()->set('ui.stack', $ui);
    seedBrowserResourceStack();
    $token = secretManagerToken('Orders');

    openSecretManagerToken('Orders')
        ->click('button:visible:has-text("All team environments")')
        ->click('[role="option"]:visible:has-text("Selected environments")')
        ->assertSee('No environments selected')
        ->fill('environmentSearch', 'prod')
        ->keys('environmentSearch', 'Enter')
        ->click('button:visible:has-text("Select all")')
        ->assertDontSee('No environments selected');

    expect($token->fresh()->restrict_to_environments)->toBeFalse();
})->with('user interfaces');

it('lists omitted sources when the clone destination changes or the environment is new', function (string $ui) {
    config()->set('ui.stack', $ui);
    $stack = seedBrowserResourceStack();
    Environment::factory()->create(['project_id' => $stack['project']->id, 'name' => 'staging']);
    $app = createBrowserApplication($stack, ['name' => 'Orders API']);
    $token = IntegrationToken::factory()->create(['team_id' => 0, 'provider' => 'doppler', 'capabilities' => ['secrets']]);
    $token->syncEnvironmentAccess([$stack['environment']->uuid]);
    $app->secretManagerLinks()->create(['name' => 'orders-source', 'integration_token_id' => $token->id]);

    $page = visit('/login?ui=livewire')->fill('email', 'test@example.com')->fill('password', 'password')
        ->click('Login')->assertSee('Dashboard')
        ->navigate(applicationConfigurationUrl($stack['project'], $stack['environment'], $app).'/resource-operations')
        ->assertSee('Clone resource')
        ->assertDontSee('orders-source');

    selectListboxOption($page, 'clone-resource-environment', 'staging');
    $page->assertSee('orders-source')
        ->navigate(route('project.clone-me', ['project_uuid' => $stack['project']->uuid, 'environment_uuid' => $stack['environment']->uuid], false))
        ->assertSee('Orders API / orders-source')
        ->screenshot(filename: "secret-manager-clone-{$ui}");
})->with('user interfaces');

it('explains why a secret manager source blocks a move', function (string $ui) {
    config()->set('ui.stack', $ui);
    $stack = seedBrowserResourceStack();
    Environment::factory()->create(['project_id' => $stack['project']->id, 'name' => 'staging']);
    $app = createBrowserApplication($stack, ['name' => 'Orders API']);
    $token = secretManagerToken('Orders');
    $token->syncEnvironmentAccess([$stack['environment']->uuid]);
    $app->secretManagerLinks()->create(['name' => 'orders-source', 'integration_token_id' => $token->id]);

    $page = visit('/login?ui=livewire')->fill('email', 'test@example.com')->fill('password', 'password')
        ->click('Login')->assertSee('Dashboard')
        ->navigate(applicationConfigurationUrl($stack['project'], $stack['environment'], $app).'/resource-operations')
        ->assertSee('Move resource')
        ->assertDontSee('orders-source');

    selectListboxOption($page, 'move-resource-project', $stack['project']->name.' (current)');
    selectListboxOption($page, 'move-resource-environment', 'staging');
    $page->assertSee('These secret manager sources block the move')
        ->assertSee('orders-source')
        ->click('button.button:visible:has-text("Move resource")')
        ->assertSee('These secret manager sources are unavailable in the target environment: orders-source')
        ->screenshot(filename: "secret-manager-move-{$ui}");

    expect($app->fresh()->environment_id)->toBe($stack['environment']->id);
})->with('user interfaces');

it('hides the details of a revoked source and offers only a replacement', function (string $ui) {
    config()->set('ui.stack', $ui);
    $stack = seedBrowserResourceStack();
    $app = createBrowserApplication($stack, ['name' => 'Orders API']);
    $revoked = secretManagerToken('Revoked token');
    $revoked->syncEnvironmentAccess([]);
    secretManagerToken('Allowed token');
    $app->secretManagerLinks()->create(['name' => 'default', 'integration_token_id' => $revoked->id]);

    visit('/login?ui=livewire')->fill('email', 'test@example.com')->fill('password', 'password')
        ->click('Login')->assertSee('Dashboard')
        ->navigate(applicationConfigurationUrl($stack['project'], $stack['environment'], $app).'/environment-variables')
        ->assertSee('Access to this source has been revoked for this environment.')
        ->assertSee('Replace token')
        ->assertDontSee('Revoked token')
        ->screenshot(filename: "secret-manager-revoked-{$ui}")
        ->click('button:visible:has-text("Select a secret manager token")')
        ->click('[role="option"]:visible:has-text("Allowed token")')
        ->assertDontSee('Access to this source has been revoked for this environment.');

    expect($app->secretManagerLink()->first()->integrationToken->name)->toBe('Allowed token');
})->with('user interfaces');

function secretManagerToken(string $name): IntegrationToken
{
    return IntegrationToken::factory()->create([
        'team_id' => 0,
        'provider' => 'doppler',
        'name' => $name,
        'capabilities' => ['secrets'],
    ]);
}

function openSecretManagerToken(string $name): mixed
{
    return visit('/login?ui=livewire')->fill('email', 'test@example.com')->fill('password', 'password')
        ->click('Login')->assertSee('Dashboard')
        ->navigate('/security/integration-tokens')
        ->click("[aria-label=\"Edit {$name}\"]")
        ->assertSee('Environment access');
}
