<?php

use App\Actions\Application\StopApplication;
use App\Models\Application;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentVariable;
use App\Models\IntegrationToken;
use App\Models\SecretManagerLink;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia;

/*
 * Resource features of next in the Svelte UI: the coolify.json export of Resource operations, the Stopping countdown
 * of the status, the coolify.json chip and read-only state of managed resources, the "Production value" and
 * "coolify.json" badges of variables, and the named secret manager sources.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->fx = projectConfigFixture();
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    $this->application = Application::factory()->create([
        'name' => 'api', 'ports_exposes' => '3000', 'build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx',
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id, 'destination_type' => $this->fx['destination']->getMorphClass(),
    ])->fresh();
    $this->path = "/project/{$this->fx['project']->uuid}/environment/{$this->fx['environment']->uuid}/application/{$this->application->uuid}";
    $this->member = User::factory()->create();
    $this->fx['team']->members()->attach($this->member->id, ['role' => 'member']);
    $this->actingAs($this->fx['user']);
});

it('exports one resource as coolify.json for a team admin only', function () {
    $this->get("{$this->path}/resource-operations")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->where('sectionProps.exportUrl', "{$this->path}/resource-operations/export"));

    $file = $this->postJson("{$this->path}/resource-operations/export")->assertOk()->json('file');
    $config = json_decode($file, true);
    expect($file)->toEndWith("\n")
        ->and(array_keys($config['resources'] ?? []))->toBe(['api']);

    $this->actingAs($this->member);
    $this->get("{$this->path}/resource-operations")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->where('sectionProps.exportUrl', null));
    $this->postJson("{$this->path}/resource-operations/export")->assertForbidden();
});

it('shows the Stopping countdown in the status after a stop', function () {
    Queue::fake();
    $this->travelTo(now()->startOfMinute());
    $statusUrl = "/resources/layout/application/{$this->application->uuid}/status";
    expect($this->getJson($statusUrl)->assertOk()->json('stopProgress'))->toBeNull();

    $this->postJson("/resources/layout/application/{$this->application->uuid}/actions/stop")->assertOk();
    StopApplication::assertPushed();

    $this->travel(4)->seconds();
    $timeout = $this->application->settings->stopGracePeriodSeconds();
    expect($this->getJson($statusUrl)->assertOk()->json('stopProgress'))->toMatchArray(['timeout' => $timeout, 'secondsLeft' => $timeout - 4]);
});

it('shows the coolify.json chip, the read-only state, and the variable badge of a managed resource', function () {
    EnvironmentConfigLink::factory()->create(['environment_id' => $this->fx['environment']->id, 'mode' => 'git', 'repository' => 'acme/infra', 'branch' => 'main', 'file_path' => 'coolify.json']);
    ManagedResources::forgetLinks();
    $managed = ManagedResources::whileApplying(fn () => Application::factory()->create([
        'name' => 'web', 'config_key' => 'web', 'ports_exposes' => '3000', 'build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx',
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id, 'destination_type' => $this->fx['destination']->getMorphClass(),
    ])->fresh());
    ManagedResources::whileApplying(fn () => EnvironmentVariable::create([
        'key' => 'API_TOKEN', 'value' => '', 'config_meta' => ['form' => 'required'],
        'resourceable_type' => $managed->getMorphClass(), 'resourceable_id' => $managed->id,
    ]));
    $path = "/project/{$this->fx['project']->uuid}/environment/{$this->fx['environment']->uuid}/application/{$managed->uuid}";

    $this->get("{$path}/environment-variables")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('layout.configLink.isGit', true)
            ->where('layout.configLink.repository', 'acme/infra')
            ->where('layout.configLink.branch', 'main')
            ->where('layout.configLink.url', "/project/{$this->fx['project']->uuid}/environment/{$this->fx['environment']->uuid}/configuration")
            ->where('layout.canUpdate', false)
            ->where('sectionProps.table.rows.0.env.key', 'API_TOKEN')
            ->where('sectionProps.table.rows.0.env.configForm', 'required')
            ->where('sectionProps.table.rows.0.env.configValueMissing', true));

    $this->get("{$this->path}/environment-variables")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page->where('layout.configLink', null));
});

it('lists the named secret manager sources read-only', function () {
    $token = IntegrationToken::factory()->create(['team_id' => $this->fx['team']->id, 'name' => 'Prod vault']);
    SecretManagerLink::create([
        'name' => 'billing',
        'resourceable_type' => $this->application->getMorphClass(),
        'resourceable_id' => $this->application->id,
        'integration_token_id' => $token->id,
        'settings' => [],
    ]);

    $this->get("{$this->path}/environment-variables")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.secretManager.otherSources.0.name', 'billing')
            ->where('sectionProps.secretManager.otherSources.0.tokenName', 'Prod vault')
            ->where('sectionProps.secretManager.otherSources.0.reference', '{{vault.billing.KEY}}'));
});
