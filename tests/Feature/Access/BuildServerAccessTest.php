<?php

use App\Livewire\Project\Application\Advanced;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Gate;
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
    $shopProduction = Environment::factory()->create(['project_id' => $this->shop->id]);
    $blog = Project::factory()->create(['team_id' => $this->team->id]);
    $blogProduction = Environment::factory()->create(['project_id' => $blog->id]);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $newApplication = fn (Environment $environment, array $attributes = []) => Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
        ...$attributes,
    ]);
    $this->shopApp = $newApplication($shopProduction);
    $this->blogApp = $newApplication($blogProduction, ['docker_registry_image_name' => 'acme/blog']);
    $this->blogProduction = $blogProduction;
    $this->destination = $destination;
    $this->newApplication = $newApplication;

    // Write and deploy on the shop project only.
    $this->developer = User::factory()->create();
    $this->team->members()->attach($this->developer->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'project', 'uuid' => $this->shop->uuid, 'levels' => ['write', 'deploy']]]),
    ]);
    $token = $this->developer->createToken('build-server-test', ['read', 'write', 'deploy'], null, $this->team->id);
    $token->accessToken->forceFill(['scopes' => [['scope' => 'project', 'uuid' => $this->shop->uuid]]])->save();
    $this->developerToken = $token->plainTextToken;
    $this->adminToken = $this->admin->createToken('build-server-test', ['root'], null, $this->team->id)->plainTextToken;
});

afterEach(function () {
    Server::flushIdentityMap();
});

function buildServerTestPatch(string $token, Application $application, array $data)
{
    app('auth')->forgetGuards();

    return test()->withHeaders(['Authorization' => 'Bearer '.$token])
        ->patchJson("/api/v1/applications/{$application->uuid}", $data);
}

test('a project-scoped member cannot turn on build servers through the API', function () {
    buildServerTestPatch($this->developerToken, $this->shopApp, ['use_build_server' => true])->assertForbidden();

    expect((bool) $this->shopApp->settings->fresh()->is_build_server_enabled)->toBeFalse();
});

test('a team admin can turn on build servers, and a project-scoped member can keep or turn them off', function () {
    buildServerTestPatch($this->adminToken, $this->shopApp, ['use_build_server' => true])->assertOk();
    expect((bool) $this->shopApp->settings->fresh()->is_build_server_enabled)->toBeTrue();

    buildServerTestPatch($this->developerToken, $this->shopApp, ['use_build_server' => true])->assertOk();
    buildServerTestPatch($this->developerToken, $this->shopApp, ['use_build_server' => false])->assertOk();

    expect((bool) $this->shopApp->settings->fresh()->is_build_server_enabled)->toBeFalse();
});

test('a project-scoped member cannot turn on build servers on the advanced page', function () {
    $this->actingAs($this->developer);
    session(['currentTeam' => $this->team]);

    Livewire::test(Advanced::class, ['application' => $this->shopApp])
        ->set('isBuildServerEnabled', true)
        ->call('instantSave');

    expect((bool) $this->shopApp->settings->fresh()->is_build_server_enabled)->toBeFalse();
});

test('build servers for a new resource need write on the whole team of its environment, not of the session team', function () {
    $otherTeam = Team::factory()->create();
    $otherTeam->members()->attach([$this->developer->id => ['role' => 'owner'], $this->admin->id => ['role' => 'owner']]);
    $shopEnvironment = $this->shopApp->environment;

    $this->actingAs($this->developer);
    session(['currentTeam' => $otherTeam]);
    expect(Gate::allows('useBuildServers', $shopEnvironment))->toBeFalse()
        ->and(Gate::allows('useTeamCredentials', $shopEnvironment))->toBeFalse();

    $this->actingAs($this->admin);
    expect(Gate::allows('useBuildServers', $shopEnvironment))->toBeTrue()
        ->and(Gate::allows('useTeamCredentials', $shopEnvironment))->toBeTrue();
});

test('a project-scoped member cannot use the image name of an application outside the grant', function (string $imageName) {
    $response = buildServerTestPatch($this->developerToken, $this->shopApp, ['docker_registry_image_name' => $imageName]);

    $response->assertForbidden();
    expect($response->json('message'))->not->toContain($this->blogApp->name)
        ->and($this->shopApp->fresh()->docker_registry_image_name)->not->toBe($imageName);
})->with(['acme/blog', 'docker.io/acme/blog', 'index.docker.io/acme/blog']);

test('a project-scoped member cannot use the image of a database, service, or Compose application outside the grant', function (string $resource, string $imageName) {
    $onBlog = [
        'environment_id' => $this->blogProduction->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ];
    $service = fn () => Service::factory()->create($onBlog);
    match ($resource) {
        'postgresql' => StandalonePostgresql::create([...$onBlog, 'name' => 'blog-db', 'image' => 'registry.example.com:5000/blog-db:16', 'postgres_password' => 'secret']),
        'mysql' => StandaloneMysql::create([...$onBlog, 'name' => 'blog-mysql', 'image' => 'registry.example.com:5000/blog-db@sha256:'.str_repeat('a', 64), 'mysql_root_password' => 'secret', 'mysql_password' => 'secret']),
        'service application' => ServiceApplication::create(['service_id' => $service()->id, 'name' => 'web', 'image' => 'registry.example.com:5000/blog-db:v1']),
        'service database' => ServiceDatabase::create(['service_id' => $service()->id, 'name' => 'db', 'image' => 'registry.example.com:5000/blog-db']),
        'compose application' => ($this->newApplication)($this->blogProduction, [
            'build_pack' => 'dockercompose',
            'docker_compose_raw' => "services:\n  web:\n    image: 'registry.example.com:5000/blog-db:v1'\n",
        ]),
        'compose application with a variable tag' => ($this->newApplication)($this->blogProduction, [
            'build_pack' => 'dockercompose',
            'docker_compose_raw' => "services:\n  web:\n    image: 'registry.example.com:5000/blog-db:\${TAG:-latest}'\n",
        ]),
        'compose application with a variable image' => ($this->newApplication)($this->blogProduction, [
            'build_pack' => 'dockercompose',
            'docker_compose_raw' => "services:\n  web:\n    image: '\${DB_IMAGE-registry.example.com:5000/blog-db:v1}'\n",
        ]),
        'compose application with an image from its variables' => tap(($this->newApplication)($this->blogProduction, [
            'build_pack' => 'dockercompose',
            'docker_compose_raw' => "services:\n  web:\n    image: '\${REGISTRY}/blog-db:v1'\n",
        ]), fn (Application $application) => EnvironmentVariable::create([
            'key' => 'REGISTRY', 'value' => 'registry.example.com:5000', 'is_preview' => true,
            'resourceable_type' => Application::class, 'resourceable_id' => $application->id,
        ])),
        'service application with an image from its variables' => tap($service(), function (Service $blogService) {
            ServiceApplication::create(['service_id' => $blogService->id, 'name' => 'web', 'image' => '${WEB_IMAGE}']);
            EnvironmentVariable::create([
                'key' => 'WEB_IMAGE', 'value' => 'registry.example.com:5000/blog-db:v1',
                'resourceable_type' => Service::class, 'resourceable_id' => $blogService->id,
            ]);
        }),
        // Docker Compose accepts more collection aliases than the default limit of Symfony YAML.
        'compose application with many aliases' => ($this->newApplication)($this->blogProduction, [
            'build_pack' => 'dockercompose',
            'docker_compose_raw' => "x-env: &env {A: b}\nx-refs: [".implode(', ', array_fill(0, Application::MAX_DOCKER_COMPOSE_COLLECTION_ALIASES, '*env'))."]\nservices:\n  web:\n    image: 'registry.example.com:5000/blog-db:v1'\n",
        ]),
    };

    $response = buildServerTestPatch($this->developerToken, $this->shopApp, ['docker_registry_image_name' => $imageName]);

    $response->assertForbidden();
    expect($this->shopApp->fresh()->docker_registry_image_name)->not->toBe($imageName);

    buildServerTestPatch($this->adminToken, $this->shopApp, ['docker_registry_image_name' => $imageName])->assertOk();
    expect($this->shopApp->fresh()->docker_registry_image_name)->toBe($imageName);
})->with([
    ['postgresql', 'registry.example.com:5000/blog-db'],
    ['mysql', 'registry.example.com:5000/blog-db'],
    ['service application', 'registry.example.com:5000/blog-db'],
    ['service database', 'registry.example.com:5000/blog-db'],
    ['compose application', 'registry.example.com:5000/blog-db'],
    ['compose application with many aliases', 'registry.example.com:5000/blog-db'],
    ['compose application with a variable tag', 'registry.example.com:5000/blog-db'],
    ['compose application with a variable image', 'registry.example.com:5000/blog-db'],
    ['compose application with an image from its variables', 'registry.example.com:5000/blog-db'],
    ['service application with an image from its variables', 'registry.example.com:5000/blog-db'],
]);

test('a project-scoped member can use an image name that only resources inside the grant run', function () {
    StandalonePostgresql::create([
        'environment_id' => $this->shopApp->environment_id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'name' => 'shop-db',
        'image' => 'registry.example.com:5000/shop-db:16',
        'postgres_password' => 'secret',
    ]);

    buildServerTestPatch($this->developerToken, $this->shopApp, ['docker_registry_image_name' => 'registry.example.com:5000/shop-db'])->assertOk();
    expect($this->shopApp->fresh()->docker_registry_image_name)->toBe('registry.example.com:5000/shop-db');
});

test('image references resolve to their registry repository without tag and digest', function (string $image, string $repository) {
    expect(Application::imageRepository($image))->toBe($repository);
})->with([
    ['postgres:16-alpine', 'docker.io/library/postgres'],
    ['127.0.0.1:5000/q-db:v1', '127.0.0.1:5000/q-db'],
    ['127.0.0.1:5000/q-db', '127.0.0.1:5000/q-db'],
    ['ghcr.io/acme/db@sha256:abc', 'ghcr.io/acme/db'],
    ['ghcr.io/acme/db:16@sha256:abc', 'ghcr.io/acme/db'],
]);

test('image names resolve to their registry repository', function (string $imageName, string $repository) {
    expect(Application::registryRepository($imageName))->toBe($repository);
})->with([
    ['nginx', 'docker.io/library/nginx'],
    ['library/nginx', 'docker.io/library/nginx'],
    ['docker.io/nginx', 'docker.io/library/nginx'],
    ['acme/shop', 'docker.io/acme/shop'],
    ['registry-1.docker.io/acme/shop', 'docker.io/acme/shop'],
    ['ghcr.io/acme/shop', 'ghcr.io/acme/shop'],
    ['localhost:5000/shop', 'localhost:5000/shop'],
    ['acme/team/shop', 'docker.io/acme/team/shop'],
]);
