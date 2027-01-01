<?php

use App\Enums\ServerRole;
use App\Jobs\ConfigureDnsRecordJob;
use App\Livewire\Project\New\GiteaPrivateRepository;
use App\Livewire\Project\New\GithubPrivateRepository;
use App\Livewire\Project\New\GithubPrivateRepositoryDeployKey;
use App\Livewire\Project\New\GitlabPrivateRepository;
use App\Livewire\Project\New\PublicGitRepository;
use App\Models\Application;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Livewire\Features\SupportTesting\Testable;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->destination = StandaloneDocker::factory()->create([
        'server_id' => $this->server->id,
        'name' => 'dest-flows',
        'network' => 'coolify-flows',
    ]);

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

function repositoryFlowTarget(Testable $component): Testable
{
    return $component
        ->set('parameters', ['project_uuid' => test()->project->uuid, 'environment_uuid' => test()->environment->uuid])
        ->set('query', ['destination' => test()->destination->uuid]);
}

function publicRepositoryFlow(): Testable
{
    return repositoryFlowTarget(Livewire::test(PublicGitRepository::class, ['type' => 'public']))
        ->set('repository_url', 'https://github.com/acme/web')
        ->set('git_repository', 'https://github.com/acme/web')
        ->set('git_branch', 'main');
}

function githubAppRepositoryFlow(): Testable
{
    openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]), $pemKey);
    $githubApp = GithubApp::create([
        'name' => 'GitHub App',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'custom_user' => 'git',
        'custom_port' => 22,
        'app_id' => 12345,
        'installation_id' => 67890,
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'webhook_secret' => 'webhook-secret',
        'private_key_id' => PrivateKey::create(['name' => 'Key', 'private_key' => $pemKey, 'team_id' => test()->team->id])->id,
        'team_id' => test()->team->id,
        'is_system_wide' => false,
    ]);
    Http::fake([
        'https://api.github.com/app/installations/67890/access_tokens' => Http::response(['token' => 'installation-token'], 201),
        'https://api.github.com/installation/repositories*' => Http::response([
            'total_count' => 1,
            'repositories' => [['id' => 1, 'name' => 'web', 'owner' => ['login' => 'acme']]],
        ], 200),
    ]);

    return repositoryFlowTarget(Livewire::test(GithubPrivateRepository::class, ['type' => 'private-gh-app']))
        ->call('loadRepositories', $githubApp->id)
        ->set('selected_repository_owner', 'acme')
        ->set('selected_repository_repo', 'web')
        ->set('selected_branch_name', 'main');
}

function gitlabRepositoryFlow(): Testable
{
    $gitlabApp = GitlabApp::create([
        'name' => 'GitLab',
        'api_url' => 'https://1.1.1.1/api/v4',
        'html_url' => 'https://1.1.1.1',
        'custom_user' => 'git',
        'custom_port' => 22,
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'webhook_token' => 'webhook-token',
        'access_token' => 'access-token',
        'refresh_token' => 'refresh-token',
        'expires_at' => time() + 3600,
        'team_id' => test()->team->id,
        'is_system_wide' => false,
        'is_public' => false,
    ]);
    Http::fake(['1.1.1.1/api/v4/*' => Http::response([['name' => 'main']], 200)]);

    return repositoryFlowTarget(Livewire::test(GitlabPrivateRepository::class, ['type' => 'private-gitlab-app']))
        ->set('gitlab_app_id', $gitlabApp->id)
        ->set('selected_project_id', 42)
        ->set('selected_repository_path', 'acme/web')
        ->set('selected_branch_name', 'main');
}

test('changing the Git App branch discards the previous scan before the rescan completes', function (string $flow, string $pack) {
    $this->server->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    $this->server->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->save();
    fakeRemoteProcesses(['*acme/web*' => Process::result(json_encode([
        'dockerfiles' => ['Dockerfile.prod'],
        'dockerfilePorts' => ['Dockerfile.prod' => 8080],
        'dockerComposeFiles' => ['compose.yaml'],
        'envFiles' => ['.env.example' => 'APP_MODE=production'],
    ]))]);

    $flow()->call('detectRepository')->assertNotDispatched('error')
        ->assertSet('port', 8080)
        ->set('build_pack', $pack)
        ->call('confirmEnvImport')
        ->set('selected_branch_name', 'dev')
        ->call('submit')->assertRedirect();

    $app = Application::sole();
    expect($app->git_branch)->toBe('dev')
        ->and($app->environment_variables()->where('key', 'APP_MODE')->exists())->toBeFalse()
        ->and($app->dockerfile_location)->toBeNull()
        ->and($app->docker_compose_location)->toBe('/docker-compose.yaml')
        ->and((string) $app->ports_exposes)->toBe('3000');
})->with(['gitlabRepositoryFlow', 'githubAppRepositoryFlow'])->with(['dockerfile', 'dockercompose']);

test('GitLab Smart Scan saves the Compose file and imports only confirmed variables', function (bool $confirm) {
    $this->server->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    $this->server->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->save();
    fakeRemoteProcesses(['*1.1.1.1/acme/web.git*' => Process::result(json_encode([
        'dockerComposeFiles' => ['compose.yaml'],
        'envFiles' => ['.env.example' => "APP_MODE=demo\nREGION=west"],
    ]))]);

    $form = gitlabRepositoryFlow()->call('detectRepository')->assertNotDispatched('error');
    if ($confirm) {
        $form->set('envExampleVars.APP_MODE', 'production')->call('confirmEnvImport');
    }
    $form->call('submit')->assertRedirect();

    $app = Application::sole();
    expect($app->build_pack)->toBe('dockercompose')
        ->and($app->docker_compose_location)->toBe('/compose.yaml')
        ->and($app->environment_variables()->orderBy('key')->pluck('value', 'key')->all())
        ->toBe($confirm ? ['APP_MODE' => 'production', 'REGION' => 'west'] : []);
})->with([true, false]);

test('switching GitLab repositories discards confirmed variables when the next scan is refused', function () {
    $this->server->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    $this->server->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->save();
    fakeRemoteProcesses(['*1.1.1.1/acme/web.git*' => Process::result(json_encode([
        'dockerfiles' => ['Dockerfile'],
        'envFiles' => ['.env.example' => 'APP_MODE=demo'],
    ]))]);

    $form = gitlabRepositoryFlow()
        ->set('repositories', collect([['id' => 43, 'path_with_namespace' => 'acme/api']]))
        ->call('detectRepository')->assertNotDispatched('error')
        ->assertSet('envExampleVars.APP_MODE', 'demo')
        ->call('confirmEnvImport')
        ->set('build_pack', 'nixpacks');

    $this->server->settings->forceFill(['is_reachable' => false])->save();
    Server::flushIdentityMap();
    $form->set('selected_project_id', 43)
        ->assertSet('selectedDockerfile', null)
        ->assertSet('envExampleVars', [])
        ->assertSet('envImported', false)
        ->call('detectRepository')->assertDispatched('error')
        ->call('submit')->assertRedirect();

    $app = Application::sole();
    expect($app->git_repository)->toBe('acme/api')
        ->and($app->build_pack)->toBe('nixpacks')
        ->and($app->environment_variables()->where('key', 'APP_MODE')->count())->toBe(0);
});

test('GitLab Smart Scan saves the selected Dockerfile and its port in a subdirectory', function () {
    $this->server->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id]);
    $this->server->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->save();
    fakeRemoteProcesses(['*1.1.1.1/acme/web.git*HEAD:apps/web*' => Process::result(json_encode([
        'dockerfiles' => ['Dockerfile', 'Dockerfile.prod'],
        'dockerfilePorts' => ['Dockerfile' => 8000, 'Dockerfile.prod' => 8080],
    ]))]);

    gitlabRepositoryFlow()
        ->set('base_directory', '/apps/web')
        ->call('detectRepository')
        ->set('selectedDockerfile', 'Dockerfile.prod')
        ->call('submit')->assertRedirect();

    $app = Application::sole();
    expect($app->build_pack)->toBe('dockerfile')
        ->and($app->dockerfile_location)->toBe('/Dockerfile.prod')
        ->and((string) $app->ports_exposes)->toBe('8080');
});

function giteaRepositoryFlow(): Testable
{
    // Http::GitSource() pins DNS before Http::fake() answers, so use an IP literal.
    $giteaApp = GiteaApp::create([
        'name' => 'Gitea',
        'api_url' => 'https://1.1.1.1/api/v1',
        'html_url' => 'https://1.1.1.1',
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'access_token' => 'access-token',
        'refresh_token' => 'refresh-token',
        'expires_at' => time() + 3600,
        'team_id' => test()->team->id,
        'is_system_wide' => false,
        'is_public' => false,
    ]);
    Http::fake([
        '1.1.1.1/api/v1/user/repos*' => Http::response([
            ['id' => 42, 'name' => 'web', 'full_name' => 'acme/web', 'default_branch' => 'main', 'html_url' => 'https://1.1.1.1/acme/web', 'owner' => ['login' => 'acme']],
        ], 200),
    ]);

    return repositoryFlowTarget(Livewire::test(GiteaPrivateRepository::class, ['type' => 'private-gitea-app']))
        ->call('loadRepositories', $giteaApp->id)
        ->set('selected_branch_name', 'main');
}

dataset('repository flows', [
    'public repository' => 'publicRepositoryFlow',
    'github app' => 'githubAppRepositoryFlow',
    'gitlab' => 'gitlabRepositoryFlow',
    'gitea' => 'giteaRepositoryFlow',
]);

test('repository flows keep the entered base directory', function (string $flow) {
    $flow()
        ->set('build_pack', 'dockerfile')
        ->set('base_directory', '/apps/api')
        ->call('submit');

    expect(Application::query()->sole()->base_directory)->toBe('/apps/api');
})->with('repository flows');

test('repository flows reject an invalid base directory', function (string $flow) {
    $flow()
        ->set('build_pack', 'dockerfile')
        ->set('base_directory', '/apps; rm -rf /')
        ->call('submit');

    expect(Application::query()->count())->toBe(0);
})->with('repository flows');

test('repository flows do not create an application on a build-only server', function (string $flow) {
    $this->server->settings->update(['server_role' => ServerRole::BUILD]);
    Server::flushIdentityMap();

    $flow()->call('submit');

    expect(Application::query()->count())->toBe(0);
})->with('repository flows');

test('repository flows queue a dns record for the generated domain when automatic dns is on', function (string $flow) {
    $this->server->update(['ip' => '203.0.113.10']);
    $this->server->settings->update(['wildcard_domain' => 'https://apps.example.com']);
    Server::flushIdentityMap();
    $token = IntegrationToken::factory()->for($this->team)->create(['provider' => 'cloudflare', 'token' => 'cf-secret-value', 'capabilities' => ['dns']]);
    DnsProviderZone::factory()->for($token)->create(['provider_zone_id' => 'zone-1', 'name' => 'example.com']);

    $flow()->call('submit');

    $application = Application::query()->sole();
    $hostname = parse_url($application->fqdn, PHP_URL_HOST);
    expect($hostname)->toEndWith('.apps.example.com');
    Queue::assertPushed(ConfigureDnsRecordJob::class, fn (ConfigureDnsRecordJob $job): bool => $job->hostname === $hostname
        && $job->content === '203.0.113.10' && $job->resourceId === $application->id);
})->with('repository flows');

function deployKeyRepositoryFlow(): Testable
{
    $privateKey = PrivateKey::create(['name' => 'Deploy key', 'private_key' => PrivateKey::generateNewKeyPair()['private_key'], 'team_id' => test()->team->id]);

    return repositoryFlowTarget(Livewire::test(GithubPrivateRepositoryDeployKey::class, ['type' => 'private-deploy-key']))
        ->call('setPrivateKey', $privateKey->id)
        ->set('repository_url', 'git@github.com:acme/web.git')
        ->set('branch', 'main');
}

dataset('repository flows with a publish directory', [
    'public repository' => 'publicRepositoryFlow',
    'deploy key' => 'deployKeyRepositoryFlow',
    'github app' => 'githubAppRepositoryFlow',
    'gitlab' => 'gitlabRepositoryFlow',
    'gitea' => 'giteaRepositoryFlow',
]);

test('repository flows keep the entered publish directory', function (string $flow) {
    $flow()
        ->set('build_pack', 'static')
        ->set('publish_directory', '/dist/web')
        ->call('submit');

    expect(Application::query()->sole()->publish_directory)->toBe('/dist/web');
})->with('repository flows with a publish directory');

test('repository flows reject a publish directory that is not a plain path', function (string $flow, string $publishDirectory) {
    $flow()
        ->set('build_pack', 'static')
        ->set('publish_directory', $publishDirectory)
        ->call('submit');

    expect(Application::query()->count())->toBe(0);
})->with('repository flows with a publish directory')->with([
    'new line' => ["/dist\nRUN true #"],
    'shell characters' => ['/dist; true'],
]);
