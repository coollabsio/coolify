<?php

use App\Livewire\Project\Application\Advanced;
use App\Livewire\Project\Application\General;
use App\Livewire\Project\Application\Heading;
use App\Livewire\Project\Application\Previews;
use App\Livewire\Project\Application\Rollback;
use App\Livewire\Project\New\SimpleDockerfile;
use App\Livewire\Project\Shared\Destination;
use App\Livewire\Project\Shared\ResourceOperations;
use App\Livewire\Tags\Show as TagPage;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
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
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Http;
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

/** A server of the team that only builds. */
function buildServerTestBuilder(Team $team, bool $reachable = true): Server
{
    $builder = Server::factory()->create(['team_id' => $team->id]);
    $builder->settings()->update(['is_reachable' => $reachable, 'is_usable' => $reachable, 'server_role' => 'build', 'is_build_server' => true]);

    return $builder;
}

const BUILD_SERVER_TEST_REFUSAL = 'This application builds on a build server of the team. You need write access on the whole team to deploy it.';

test('a member with access to one project cannot deploy an application that builds on a build server', function (Closure $deploy, bool $reachable = true) {
    buildServerTestBuilder($this->team, $reachable);
    $this->shopApp->settings->update(['is_build_server_enabled' => true]);
    $this->shopApp->update(['docker_registry_image_name' => 'acme/shop']);
    $rolledBack = ApplicationDeploymentQueue::create(['application_id' => $this->shopApp->id, 'deployment_uuid' => 'deployed-before', 'status' => 'finished', 'commit' => str_repeat('a', 40), 'pull_request_id' => 0, 'server_id' => $this->destination->server_id, 'destination_id' => $this->destination->id]);
    $deployments = fn (): int => ApplicationDeploymentQueue::whereKeyNot($rolledBack->id)->count();

    expect($deploy($this, 'developer'))->toContain(BUILD_SERVER_TEST_REFUSAL)
        ->and($deployments())->toBe(0);

    expect($deploy($this, 'admin'))->not->toContain(BUILD_SERVER_TEST_REFUSAL)
        ->and($deployments())->toBe(1);
})->with(function () {
    $api = fn (string $method, string $path, array $data = [], int $refused = 403): Closure => function ($test, string $user) use ($method, $path, $data, $refused): string {
        app('auth')->forgetGuards();
        $response = $test->withToken($test->{"{$user}Token"})->json($method, '/api/v1'.str_replace('{uuid}', $test->shopApp->uuid, $path), $data);
        expect($response->status())->toBe($user === 'admin' ? 200 : $refused, $response->content());

        return json_encode($response->json(), JSON_UNESCAPED_SLASHES);
    };
    $mcp = fn (string $tool, array $arguments): Closure => function ($test, string $user) use ($tool, $arguments): string {
        app('auth')->forgetGuards();
        InstanceSettings::query()->update(['is_mcp_server_enabled' => true]);
        Once::flush();

        return $test->withToken($test->{"{$user}Token"})
            ->withHeaders(['Accept' => 'application/json, text/event-stream'])
            ->postJson('/mcp', ['jsonrpc' => '2.0', 'id' => 1, 'method' => 'tools/call', 'params' => ['name' => $tool, 'arguments' => str_replace('{uuid}', $test->shopApp->uuid, $arguments)]])
            ->assertOk()->content();
    };
    // The page stays open while the session is on a team that the user owns.
    $page = fn (string $component, string $action, array $parameters = []): Closure => function ($test, string $user) use ($component, $action, $parameters): string {
        $otherTeam = Team::factory()->create();
        $otherTeam->members()->attach($test->{$user}->id, ['role' => 'owner']);
        $test->actingAs($test->{$user}->fresh());
        session(['currentTeam' => $otherTeam]);
        $page = Livewire::test($component, ['application' => $test->shopApp->fresh()]);
        $page->set('parameters', ['project_uuid' => $test->shop->uuid, 'environment_uuid' => $test->shopApp->environment->uuid, 'application_uuid' => $test->shopApp->uuid]);

        return json_encode($page->call($action, ...$parameters)->effects['dispatches'] ?? [], JSON_UNESCAPED_SLASHES);
    };

    return [
        'start through the API' => [$api('POST', '/applications/{uuid}/start')],
        'start while the build server is not reachable' => [$api('POST', '/applications/{uuid}/start'), false],
        'restart through the API' => [$api('POST', '/applications/{uuid}/restart')],
        'rollback through the API' => [$api('POST', '/applications/{uuid}/rollback', ['commit' => str_repeat('a', 40)])],
        'save and deploy through the API' => [$api('PATCH', '/applications/{uuid}', ['description' => 'x', 'instant_deploy' => true])],
        'deploy several resources through the API' => [$api('POST', '/deploy?uuid={uuid}', refused: 200)],
        'deploy through MCP' => [$mcp('deploy', ['uuid' => '{uuid}'])],
        'restart through MCP' => [$mcp('control', ['resource' => 'application', 'action' => 'restart', 'uuid' => '{uuid}'])],
        'deploy on the page' => [$page(Heading::class, 'deploy')],
        'restart on the page' => [$page(Heading::class, 'restart')],
        'rollback on the page' => [$page(Rollback::class, 'rollbackImage', [str_repeat('a', 40)])],
        'preview on the page' => [$page(Previews::class, 'deploy', [7])],
    ];
});

test('a redeploy of a tag reports the refused applications and deploys the others', function (bool $withOtherApplication) {
    buildServerTestBuilder($this->team);
    $this->shopApp->settings->update(['is_build_server_enabled' => true]);
    $this->shopApp->update(['name' => 'shop web', 'docker_registry_image_name' => 'acme/shop']);
    $tag = Tag::create(['name' => 'shop', 'team_id' => $this->team->id]);
    $this->shopApp->tags()->attach($tag->id);
    $deployed = [];
    if ($withOtherApplication) {
        $other = ($this->newApplication)($this->shopApp->environment);
        $other->tags()->attach($tag->id);
        $deployed = [(string) $other->id];
    }
    $this->actingAs($this->developer);
    session(['currentTeam' => $this->team]);

    $page = Livewire::test(TagPage::class, ['tagName' => 'shop'])->call('redeployAll')
        ->assertDispatched('error', 'Some applications were not deployed.', 'shop web: '.BUILD_SERVER_TEST_REFUSAL);
    $withOtherApplication ? $page->assertDispatched('success') : $page->assertNotDispatched('success');

    expect(ApplicationDeploymentQueue::pluck('application_id')->map(fn ($id) => (string) $id)->all())->toBe($deployed);
})->with(['only a refused application' => [false], 'a refused and a permitted application' => [true]]);

test('a member with access to one project can deploy an application that builds on its own server', function (array $settings, array $attributes, string $role) {
    buildServerTestBuilder($this->team);
    $this->shopApp->settings->update($settings);
    $this->shopApp->update($attributes);
    $this->destination->server->settings()->update(['server_role' => $role]);

    $response = $this->withToken($this->developerToken)->postJson("/api/v1/applications/{$this->shopApp->uuid}/start");

    $response->assertOk();
    expect(ApplicationDeploymentQueue::count())->toBe(1);
})->with([
    'without the setting' => [['is_build_server_enabled' => false], [], 'both'],
    'an image that needs no build' => [['is_build_server_enabled' => true], ['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx'], 'deployment'],
]);

test('a member with access to one project cannot deploy to a server that only runs applications built elsewhere', function () {
    buildServerTestBuilder($this->team);
    $this->destination->server->settings()->update(['server_role' => 'deployment']);

    $this->withToken($this->developerToken)->postJson("/api/v1/applications/{$this->shopApp->uuid}/start")
        ->assertForbidden()->assertJsonPath('message', BUILD_SERVER_TEST_REFUSAL);
});

test('a member with access to one project cannot copy the volumes of an application that builds on a build server', function () {
    buildServerTestBuilder($this->team);
    $this->shopApp->settings->update(['is_build_server_enabled' => true]);

    $this->withToken($this->developerToken)->postJson("/api/v1/applications/{$this->shopApp->uuid}/clone", ['destination_uuid' => $this->destination->uuid, 'clone_volumes' => true])
        ->assertForbidden()->assertJsonPath('message', BUILD_SERVER_TEST_REFUSAL);
    expect(Application::where('name', 'like', 'clone-of-%')->exists())->toBeFalse();
});

const BUILD_SERVER_TEST_CHANGE_REFUSAL = 'You need write access on the whole team to build on the build servers of the team.';

test('only a user with access to the whole team can make an application use a build server', function (array $application, Closure $change, bool $allowed, string $user) {
    fakeRemoteProcesses([]);
    Http::fake();
    buildServerTestBuilder($this->team, reachable: false);
    // A server for deployments only, that runs a database of the shop, so the grant covers it.
    $this->runner = Server::factory()->create(['team_id' => $this->team->id]);
    $this->runner->settings()->update(['is_reachable' => true, 'is_usable' => true, 'server_role' => 'deployment']);
    $this->runnerNetwork = StandaloneDocker::where('server_id', $this->runner->id)->sole();
    StandalonePostgresql::create(['name' => 'shop-db', 'postgres_password' => 'secret', 'environment_id' => $this->shopApp->environment_id, 'destination_id' => $this->runnerNetwork->id, 'destination_type' => $this->runnerNetwork->getMorphClass()]);
    $this->destination->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->shopApp->settings->update(['is_build_server_enabled' => $application['build_server'] ?? false]);
    $this->shopApp->update(['ports_exposes' => '3000', 'redirect' => 'both', ...array_diff_key($application, ['build_server' => 1, 'second_server' => 1])]);
    if ($application['second_server'] ?? false) {
        $this->shopApp->additional_networks()->attach($this->runnerNetwork->id, ['server_id' => $this->runner->id]);
    }
    $state = fn (): array => [
        DB::table('applications')->orderBy('id')->get(['uuid', 'build_pack', 'docker_registry_image_name', 'destination_id'])->all(),
        DB::table('application_settings')->orderBy('id')->get(['application_id', 'is_build_server_enabled'])->all(),
        DB::table('additional_destinations')->orderBy('id')->get(['application_id', 'server_id'])->all(),
    ];
    $before = $state();

    $works = $allowed || $user === 'admin';
    $answer = $change($this, $user);
    expect(str_contains($answer, BUILD_SERVER_TEST_CHANGE_REFUSAL))->toBe(! $works, substr($answer, 0, 500))
        ->and($state() == $before)->toBe(! $works, substr($answer, 0, 500));
})->with(function () {
    $api = fn (string $method, string $path, Closure|array $data): Closure => fn ($test, string $user): string => $test->withToken($test->{"{$user}Token"})
        ->json($method, '/api/v1'.str_replace('{uuid}', $test->shopApp->uuid, $path), is_array($data) ? $data : $data($test))->content();
    $page = fn (Closure $open, array $values, string $action = '', ?Closure $parameters = null): Closure => function ($test, string $user) use ($open, $values, $action, $parameters): string {
        $test->actingAs($test->{$user}->fresh());
        session(['currentTeam' => $test->team]);
        $page = $open($test);
        foreach ($values as $name => $value) {
            $page->set($name, $value);
        }
        $action !== '' && $page->call($action, ...($parameters ? $parameters($test) : []));

        return json_encode($page->effects['dispatches'] ?? [], JSON_UNESCAPED_SLASHES);
    };
    $general = fn ($test) => Livewire::test(General::class, ['application' => $test->shopApp->fresh()]);
    $servers = fn ($test) => Livewire::test(Destination::class, ['resource' => $test->shopApp->fresh()]);
    $runner = fn ($test): array => [$test->runnerNetwork->id, $test->runner->id];
    $onRunner = fn ($test): array => ['destination_uuid' => $test->runnerNetwork->uuid];
    $image = ['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'build_server' => true];
    $built = ['build_pack' => 'nixpacks', 'docker_registry_image_name' => 'acme/shop'];
    $noImage = ['build_pack' => 'nixpacks', 'docker_registry_image_name' => null];
    $new = fn ($test): array => [
        'project_uuid' => $test->shop->uuid, 'environment_name' => $test->shopApp->environment->name, 'server_uuid' => $test->runner->uuid,
        'git_repository' => 'https://git.example.com/acme/shop', 'git_branch' => 'main', 'ports_exposes' => '3000', 'build_pack' => 'nixpacks',
    ];

    return [
        'the build pack through the API' => [$image, $api('PATCH', '/applications/{uuid}', ['build_pack' => 'nixpacks']), false],
        'the build pack of an application that uses one already' => [['build_server' => true] + $built, $api('PATCH', '/applications/{uuid}', ['build_pack' => 'railpack']), true],
        'the build pack without the setting' => [['build_server' => false] + $image, $api('PATCH', '/applications/{uuid}', ['build_pack' => 'nixpacks']), true],
        'the build pack on the page' => [$image, $page($general, ['buildPack' => 'nixpacks']), false],
        'the image of an application with a second server on the page' => [['second_server' => true] + $built, $page($general, ['dockerRegistryImageName' => ''], 'submit'), false],
        'a second server that builds through the API' => [$noImage, $api('POST', '/applications/{uuid}/destinations', $onRunner), false],
        'a second server that pulls the image' => [$built, $api('POST', '/applications/{uuid}/destinations', $onRunner), true],
        'a second server that builds on the page' => [$noImage, $page($servers, [], 'addServer', $runner), false],
        'another main server on the page' => [['second_server' => true] + $built, $page($servers, [], 'promote', $runner), false],
        'a new application through the API' => [$built, $api('POST', '/applications/public', $new), false],
        'a new Dockerfile application on the page' => [$built, $page(fn ($test) => Livewire::withQueryParams(['destination' => $test->runnerNetwork->uuid])
            ->test(SimpleDockerfile::class, ['type' => 'dockerfile'])
            ->set('parameters', ['project_uuid' => $test->shop->uuid, 'environment_uuid' => $test->shopApp->environment->uuid]), ['dockerfile' => "FROM nginx\n"], 'submit'), false],
        'a copy through the API' => [$built, $api('POST', '/applications/{uuid}/clone', $onRunner), false],
        'a copy on the page' => [$built, $page(fn ($test) => Livewire::test(ResourceOperations::class, ['resource' => $test->shopApp->fresh()]), [], 'cloneTo', fn ($test) => [$test->runnerNetwork->uuid]), false],
    ];
})->with(['developer', 'admin']);
