<?php

use App\Livewire\Project\Application\Advanced;
use App\Livewire\Project\Application\General;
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
    $this->admin = User::factory()->create();
    $this->team->members()->attach($this->admin->id, ['role' => 'admin']);

    $this->shop = Project::factory()->create(['team_id' => $this->team->id]);
    $this->shopProduction = Environment::factory()->create(['project_id' => $this->shop->id]);
    $this->blog = Project::factory()->create(['team_id' => $this->team->id]);
    $this->blogProduction = Environment::factory()->create(['project_id' => $this->blog->id]);

    $shopServer = Server::factory()->create(['team_id' => $this->team->id]);
    $this->shopDestination = StandaloneDocker::where('server_id', $shopServer->id)->firstOrFail();
    $blogServer = Server::factory()->create(['team_id' => $this->team->id]);
    $this->blogDestination = StandaloneDocker::where('server_id', $blogServer->id)->firstOrFail();

    $this->shopApp = buildServerGrantApplication($this->shopProduction, $this->shopDestination, [
        'build_pack' => 'dockerfile',
        'docker_registry_image_name' => 'registry.example.com/shop',
    ]);
    // The blog runs an image from the registry that a build server can push to.
    $this->blogApp = buildServerGrantApplication($this->blogProduction, $this->blogDestination, [
        'build_pack' => 'dockerimage',
        'docker_registry_image_name' => 'registry.example.com/blog',
        'docker_registry_image_tag' => 'v1',
    ]);

    // The developer preset: write and deploy on the shop project only.
    $this->developer = User::factory()->create();
    $this->team->members()->attach($this->developer->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'project', 'uuid' => $this->shop->uuid, 'levels' => ['write', 'deploy']]]),
    ]);
    $this->developerToken = buildServerGrantToken($this->developer, $this->team, [['scope' => 'project', 'uuid' => $this->shop->uuid]]);
    $this->adminToken = buildServerGrantToken($this->admin, $this->team);
});

afterEach(function () {
    Server::flushIdentityMap();
});

function buildServerGrantApplication(Environment $environment, StandaloneDocker $destination, array $attributes = []): Application
{
    return Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'ports_exposes' => '3000',
        'base_directory' => '/',
        'redirect' => 'both',
        'static_image' => 'nginx:alpine',
        'is_http_basic_auth_enabled' => false,
        ...$attributes,
    ]);
}

function buildServerGrantToken(User $user, Team $team, ?array $scopes = null): string
{
    $token = $user->createToken('build-server-grant-test', ['read', 'write', 'deploy'], null, $team->id);
    $token->accessToken->forceFill(['scopes' => $scopes])->save();

    return $token->plainTextToken;
}

function buildServerGrantApi(string $token, string $method, string $uri, array $data = [])
{
    app('auth')->forgetGuards();

    return test()->withHeaders(['Authorization' => 'Bearer '.$token])->json($method, $uri, $data);
}

describe('build server setting', function () {
    test('a project-scoped member cannot turn on the build server through the API', function () {
        buildServerGrantApi($this->developerToken, 'PATCH', "/api/v1/applications/{$this->shopApp->uuid}", ['use_build_server' => true])
            ->assertForbidden();

        expect($this->shopApp->settings->fresh()->is_build_server_enabled)->toBeFalse();
    });

    test('a project-scoped member cannot create an application that builds on the build server', function () {
        buildServerGrantApi($this->developerToken, 'POST', '/api/v1/applications/dockerfile', [
            'project_uuid' => $this->shop->uuid,
            'environment_uuid' => $this->shopProduction->uuid,
            'server_uuid' => $this->shopDestination->server->uuid,
            'dockerfile' => base64_encode("FROM nginx:alpine\n"),
            'use_build_server' => true,
        ])->assertForbidden();

        expect(Application::query()->where('environment_id', $this->shopProduction->id)->count())->toBe(1);
    });

    test('a project-scoped member can still save an application that an admin set to build on the build server', function () {
        $this->shopApp->settings->forceFill(['is_build_server_enabled' => true])->save();

        buildServerGrantApi($this->developerToken, 'PATCH', "/api/v1/applications/{$this->shopApp->uuid}", ['use_build_server' => true, 'description' => 'Shop'])
            ->assertOk();

        expect($this->shopApp->fresh()->description)->toBe('Shop');
    });

    test('a team admin can turn on the build server', function () {
        buildServerGrantApi($this->adminToken, 'PATCH', "/api/v1/applications/{$this->shopApp->uuid}", ['use_build_server' => true])
            ->assertOk();

        expect($this->shopApp->settings->fresh()->is_build_server_enabled)->toBeTrue();
    });

    test('a project-scoped member cannot turn on the build server in the UI', function (string $component) {
        $this->actingAs($this->developer);
        session(['currentTeam' => $this->team]);

        Livewire::test($component, ['application' => $this->shopApp])
            ->set('isBuildServerEnabled', true)
            ->call('instantSave');

        expect($this->shopApp->settings->fresh()->is_build_server_enabled)->toBeFalse();
    })->with(['general' => [General::class], 'advanced' => [Advanced::class]]);

    test('a refused build server toggle in the UI is not saved by a later action of the same request', function (string $laterMethod) {
        $this->actingAs($this->developer);
        session(['currentTeam' => $this->team]);

        Livewire::test(Advanced::class, ['application' => $this->shopApp])
            ->update(
                calls: [
                    ['method' => 'instantSave', 'params' => [], 'path' => ''],
                    ['method' => $laterMethod, 'params' => [], 'path' => ''],
                ],
                updates: ['isBuildServerEnabled' => true],
            );

        expect($this->shopApp->settings->fresh()->is_build_server_enabled)->toBeFalse();
    })->with(['saveStopGracePeriod', 'saveRollingUpdateDrainSeconds']);
});

describe('Docker image name', function () {
    test('a project-scoped member cannot use the image name of an application outside the grant', function () {
        buildServerGrantApi($this->developerToken, 'PATCH', "/api/v1/applications/{$this->shopApp->uuid}", ['docker_registry_image_name' => 'registry.example.com/blog'])
            ->assertForbidden();

        expect($this->shopApp->fresh()->docker_registry_image_name)->toBe('registry.example.com/shop');
    });

    test('Docker Hub aliases of an image name count as the same image', function () {
        $this->blogApp->forceFill(['docker_registry_image_name' => 'acme/blog'])->save();

        buildServerGrantApi($this->developerToken, 'PATCH', "/api/v1/applications/{$this->shopApp->uuid}", ['docker_registry_image_name' => 'docker.io/acme/blog'])
            ->assertForbidden();
    });

    test('a project-scoped member cannot create an application with that image name', function () {
        buildServerGrantApi($this->developerToken, 'POST', '/api/v1/applications/dockerfile', [
            'project_uuid' => $this->shop->uuid,
            'environment_uuid' => $this->shopProduction->uuid,
            'server_uuid' => $this->shopDestination->server->uuid,
            'dockerfile' => base64_encode("FROM nginx:alpine\n"),
            'docker_registry_image_name' => 'registry.example.com/blog',
        ])->assertForbidden();

        expect(Application::query()->where('environment_id', $this->shopProduction->id)->count())->toBe(1);
    });

    test('a project-scoped member cannot switch a Docker image application with that name to a build pack that pushes', function () {
        $runner = buildServerGrantApplication($this->shopProduction, $this->shopDestination, [
            'build_pack' => 'dockerimage',
            'docker_registry_image_name' => 'registry.example.com/blog',
        ]);

        buildServerGrantApi($this->developerToken, 'PATCH', "/api/v1/applications/{$runner->uuid}", ['build_pack' => 'dockerfile'])
            ->assertForbidden();

        expect($runner->fresh()->build_pack)->toBe('dockerimage');
    });

    test('a project-scoped member cannot use that image name in the UI', function () {
        $this->actingAs($this->developer);
        session(['currentTeam' => $this->team]);

        Livewire::test(General::class, ['application' => $this->shopApp])
            ->set('description', 'Changed description')
            ->set('dockerRegistryImageName', 'registry.example.com/blog')
            ->call('submit')
            ->assertHasErrors('dockerRegistryImageName')
            ->assertSet('description', 'Changed description')
            ->assertSet('dockerRegistryImageName', 'registry.example.com/blog');

        $saved = $this->shopApp->fresh();
        expect($saved->docker_registry_image_name)->toBe('registry.example.com/shop')
            ->and($saved->description)->not->toBe('Changed description');
    });

    test('a refused image name in the UI is not saved by a later action of the same request', function () {
        $this->actingAs($this->developer);
        session(['currentTeam' => $this->team]);

        Livewire::test(General::class, ['application' => $this->shopApp])
            ->update(
                calls: [
                    ['method' => 'instantSave', 'params' => [], 'path' => ''],
                    ['method' => 'resetDefaultLabels', 'params' => [true], 'path' => ''],
                ],
                updates: ['dockerRegistryImageName' => 'registry.example.com/blog'],
            );

        expect($this->shopApp->fresh()->docker_registry_image_name)->toBe('registry.example.com/shop');
    });

    test('a refused build pack change in the UI is not saved by a later action of the same request', function () {
        $runner = buildServerGrantApplication($this->shopProduction, $this->shopDestination, [
            'build_pack' => 'dockerimage',
            'docker_registry_image_name' => 'registry.example.com/blog',
        ]);
        $this->actingAs($this->developer);
        session(['currentTeam' => $this->team]);

        Livewire::test(General::class, ['application' => $runner])
            ->update(
                calls: [['method' => 'resetDefaultLabels', 'params' => [true], 'path' => '']],
                updates: ['buildPack' => 'dockerfile'],
            )
            ->assertSet('buildPack', 'dockerimage');

        expect($runner->fresh()->build_pack)->toBe('dockerimage');
    });

    test('a refused build pack change in the UI shows the saved build pack again', function () {
        $runner = buildServerGrantApplication($this->shopProduction, $this->shopDestination, [
            'build_pack' => 'dockerimage',
            'docker_registry_image_name' => 'registry.example.com/blog',
        ]);
        $this->actingAs($this->developer);
        session(['currentTeam' => $this->team]);

        Livewire::test(General::class, ['application' => $runner])
            ->set('buildPack', 'dockerfile')
            ->assertSet('buildPack', 'dockerimage');

        expect($runner->fresh()->build_pack)->toBe('dockerimage');
    });

    test('a team admin can build the image that another project runs', function () {
        buildServerGrantApi($this->adminToken, 'PATCH', "/api/v1/applications/{$this->shopApp->uuid}", ['docker_registry_image_name' => 'registry.example.com/blog'])
            ->assertOk();

        expect($this->shopApp->fresh()->docker_registry_image_name)->toBe('registry.example.com/blog');
    });

    test('a project-scoped member can build the image that an application of the grant runs', function () {
        buildServerGrantApplication($this->shopProduction, $this->shopDestination, [
            'build_pack' => 'dockerimage',
            'docker_registry_image_name' => 'registry.example.com/shop-runner',
        ]);

        buildServerGrantApi($this->developerToken, 'PATCH', "/api/v1/applications/{$this->shopApp->uuid}", ['docker_registry_image_name' => 'registry.example.com/shop-runner'])
            ->assertOk();
    });
});
