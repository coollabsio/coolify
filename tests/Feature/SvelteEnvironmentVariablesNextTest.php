<?php

use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Inertia\Testing\AssertableInertia;

/*
 * The environment variable features of next in the Svelte section (Sections\EnvironmentVariablesSection and
 * EnvironmentVariables\EnvironmentVariableController): bulk availability, the preview value of a new variable,
 * the "Production value" badge, and variables scoped to Docker Compose services.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    Server::flushIdentityMap();

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->owner->teams()->attach($this->team, ['role' => 'owner']);
    $this->member = User::factory()->create();
    $this->member->teams()->attach($this->team, ['role' => 'member']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = $server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = $project->environments()->firstOrFail();
    $this->createApplication = fn (array $attributes = []) => Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
        ...$attributes,
    ])->fresh();
    $this->pathOf = fn (Application $application) => "/project/{$project->uuid}/environment/{$environment->uuid}/application/{$application->uuid}";
    $this->variable = fn (Application $application, string $key, array $attributes = []) => EnvironmentVariable::create([
        'key' => $key,
        'value' => 'value',
        'is_preview' => false,
        'is_buildtime' => true,
        'is_runtime' => true,
        'resourceable_type' => Application::class,
        'resourceable_id' => $application->id,
        ...$attributes,
    ])->fresh();

    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
});

it('turns off build time availability of the selected variables of the resource only', function () {
    $application = ($this->createApplication)();
    $other = ($this->createApplication)();
    $first = ($this->variable)($application, 'FIRST');
    $second = ($this->variable)($application, 'SECOND');
    $magic = ($this->variable)($application, 'SERVICE_FQDN_APP');
    $foreign = ($this->variable)($other, 'FOREIGN');

    $this->postJson(($this->pathOf)($application).'/environment-variables/availability', [
        'field' => 'is_buildtime',
        'value' => false,
        'ids' => [$first->id, $magic->id, $foreign->id],
    ])->assertOk()
        ->assertJsonPath('updated', 1)
        ->assertJsonPath('toasts.0.description', 'Build time availability updated for 1 environment variable.');

    expect($first->fresh()->is_buildtime)->toBeFalse()
        ->and($second->fresh()->is_buildtime)->toBeTrue()
        ->and($magic->fresh()->is_buildtime)->toBeTrue()
        ->and($foreign->fresh()->is_buildtime)->toBeTrue();
});

it('refuses a bulk availability change of a member and a field other than build time or runtime', function () {
    $application = ($this->createApplication)();
    $variable = ($this->variable)($application, 'FIRST');
    $url = ($this->pathOf)($application).'/environment-variables/availability';

    $this->postJson($url, ['field' => 'is_literal', 'value' => true, 'ids' => [$variable->id]])->assertUnprocessable();

    $this->actingAs($this->member);
    $this->postJson($url, ['field' => 'is_runtime', 'value' => false, 'ids' => [$variable->id]])->assertForbidden();

    expect($variable->fresh()->is_literal)->toBeFalse()
        ->and($variable->fresh()->is_runtime)->toBeTrue();
});

it('adds a variable without its production value in previews when the user leaves the preview value empty', function () {
    $application = ($this->createApplication)(['git_repository' => 'coollabsio/coolify-examples']);
    $url = ($this->pathOf)($application).'/environment-variables/add';
    $payload = ['value' => 'secret', 'is_multiline' => false, 'is_literal' => false, 'is_runtime' => true, 'is_buildtime' => true];

    $this->postJson($url, [...$payload, 'key' => 'EMPTY_IN_PREVIEW', 'copy_value_to_preview' => false])->assertOk()->assertJsonPath('saved', true);
    $this->postJson($url, [...$payload, 'key' => 'COPIED_TO_PREVIEW', 'copy_value_to_preview' => true])->assertOk()->assertJsonPath('saved', true);

    $previews = $application->environment_variables_preview()->get()->keyBy('key');
    expect($previews['EMPTY_IN_PREVIEW']->value)->toBeEmpty()
        ->and($previews['COPIED_TO_PREVIEW']->value)->toBe('secret');

    $this->get(($this->pathOf)($application).'/environment-variables?env_scope=preview')->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.canLeavePreviewValueEmpty', true)
            ->where('sectionProps.table.rows', fn ($rows) => collect($rows)->mapWithKeys(fn ($row) => [$row['env']['key'] => $row['env']['sameAsProduction']])->all() === [
                'EMPTY_IN_PREVIEW' => false,
                'COPIED_TO_PREVIEW' => true,
            ]));
});

it('limits a variable of a Docker Compose application to the chosen containers', function () {
    $application = ($this->createApplication)([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  app:\n    image: nginx:alpine\n  db:\n    image: postgres:16\n",
    ]);
    $variable = ($this->variable)($application, 'API_KEY');
    $url = ($this->pathOf)($application)."/environment-variables/{$variable->id}/update";
    $form = ['key' => 'API_KEY', 'value' => 'value', 'comment' => null, 'is_multiline' => false, 'is_literal' => false, 'is_runtime' => true, 'is_buildtime' => true];

    $this->postJson($url, [...$form, 'allContainers' => false, 'compose_services' => ['worker']])
        ->assertUnprocessable()
        ->assertJsonPath('errors', fn ($errors) => ($errors['compose_services.0'][0] ?? null) === 'The container "worker" is not in the Compose file.');
    $this->postJson($url, [...$form, 'allContainers' => false, 'compose_services' => []])->assertUnprocessable();
    expect($variable->fresh()->compose_services)->toBeNull();

    $this->postJson($url, [...$form, 'allContainers' => false, 'compose_services' => ['db']])->assertOk()->assertJsonPath('saved', true);
    expect($variable->fresh()->compose_services)->toBe(['db']);

    $this->get(($this->pathOf)($application).'/environment-variables')->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.table.rows.0.env.containers', ['names' => ['app', 'db'], 'saved' => ['db'], 'stale' => []]));

    $this->postJson($url, [...$form, 'allContainers' => true, 'compose_services' => ['db']])->assertOk();
    expect($variable->fresh()->compose_services)->toBeNull();
});

it('refuses an unknown container in the developer view and saves nothing', function () {
    $application = ($this->createApplication)([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  app:\n    image: nginx:alpine\n",
    ]);
    ($this->variable)($application, 'API_KEY');

    $this->postJson(($this->pathOf)($application).'/environment-variables/bulk', [
        'variables' => "# coolify: containers=worker\nAPI_KEY=changed",
    ])->assertOk()
        ->assertJsonPath('saved', false)
        ->assertJsonPath('toasts.0.description', 'API_KEY: unknown container &quot;worker&quot;. Containers in the Compose file: app.');

    expect($application->environment_variables()->where('key', 'API_KEY')->sole()->value)->toBe('value');

    $this->postJson(($this->pathOf)($application).'/environment-variables/bulk', [
        'variables' => "# coolify: containers=app\nAPI_KEY=changed",
    ])->assertOk()->assertJsonPath('saved', true);

    $saved = $application->environment_variables()->where('key', 'API_KEY')->sole();
    expect($saved->value)->toBe('changed')
        ->and($saved->compose_services)->toBe(['app']);
});

it('keeps null and an empty text apart when a variable stays empty', function (?string $stored) {
    $application = ($this->createApplication)([
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  app:\n    image: nginx:alpine\n    environment:\n      GREETING: \${GREETING:-hello}\n",
    ]);
    $variable = ($this->variable)($application, 'GREETING', ['value' => $stored]);
    $url = ($this->pathOf)($application).'/environment-variables';

    $this->postJson("{$url}/{$variable->id}/update", [
        'key' => 'GREETING', 'value' => '', 'comment' => 'A note', 'is_multiline' => false, 'is_literal' => false, 'is_runtime' => true, 'is_buildtime' => true,
    ])->assertOk()->assertJsonPath('saved', true);
    expect($variable->fresh()->value)->toBe($stored)
        ->and($variable->fresh()->comment)->toBe('A note');

    $this->postJson("{$url}/bulk", ['variables' => 'GREETING='])->assertOk()->assertJsonPath('saved', true);
    expect($variable->fresh()->value)->toBe($stored);

    $this->postJson("{$url}/{$variable->id}/compose-default")->assertOk();
    expect($variable->fresh()->value)->toBeNull();
})->with(['null' => [null], 'empty text' => ['']]);

it('hides the endpoint variables of a service, which the Domains page edits', function () {
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = $project->environments()->firstOrFail();
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = $server->standaloneDockers()->firstOrFail();
    $service = Service::factory()->create([
        'environment_id' => $environment->id,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => "services:\n  garage:\n    image: dxflrs/garage:v2.5.0\n",
    ]);
    ServiceApplication::create(['name' => 'garage', 'service_id' => $service->id, 'image' => 'dxflrs/garage:v2.5.0']);
    foreach (['GARAGE_S3_API_URL' => 'https://s3.example.com', 'GARAGE_WEB_URL' => 'https://web.example.com', 'GARAGE_ADMIN_URL' => 'https://admin.example.com', 'OWN_SETTING' => 'x'] as $key => $value) {
        $service->environment_variables()->create(['key' => $key, 'value' => $value]);
    }
    expect($service->fresh()->endpointVariableKeys())->not->toBe([]);

    $this->get("/project/{$project->uuid}/environment/{$environment->uuid}/service/{$service->uuid}/environment-variables?env_view=dev")->assertOk()
        ->assertInertia(fn (AssertableInertia $page) => $page
            ->where('sectionProps.table.rows', fn ($rows) => collect($rows)->pluck('env.key')->all() === ['OWN_SETTING'])
            ->where('sectionProps.devView.variables', fn (string $text) => ! str_contains($text, 'GARAGE_') && str_contains($text, 'OWN_SETTING=x')));
});
