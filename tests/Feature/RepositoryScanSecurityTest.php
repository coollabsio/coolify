<?php

use App\Livewire\Project\New\GithubPrivateRepository;
use App\Livewire\Project\New\GithubPrivateRepositoryDeployKey;
use App\Livewire\Project\New\PublicGitRepository;
use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Services\RepositoryDetector;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Livewire\Features\SupportLockedProperties\CannotUpdateLockedPropertyException;
use Livewire\Features\SupportTesting\Testable;
use Symfony\Component\HttpKernel\Exception\NotFoundHttpException;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->actingAs($this->user);
    session(['currentTeam' => ['id' => $this->team->id]]);
});

test('members cannot start scans in any creation flow', function (string $componentClass) {
    $this->team->members()->attach($this->user->id, ['role' => 'member']);
    $component = new $componentClass;
    expect(fn () => $component->detectRepository())->toThrow(AuthorizationException::class);
})->with([PublicGitRepository::class, GithubPrivateRepository::class, GithubPrivateRepositoryDeployKey::class]);

test('owners cannot use scan base directory traversal', function () {
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $component = new PublicGitRepository;
    $component->git_repository = 'https://github.com/test/repo';
    $component->base_directory = '/../outside';
    expect(fn () => $component->detectRepository())->toThrow(ValidationException::class);
});

test('scan does not run on a destination from another team', function () {
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $otherServer = Server::factory()->create(['team_id' => Team::factory()->create()->id]);
    $otherDestination = $otherServer->standaloneDockers()->firstOrFail();

    Livewire\Livewire::test(RepositoryScanStateTestComponent::class)
        ->set('git_repository', 'https://github.com/test/repo')
        ->set('query', ['destination' => $otherDestination->uuid])
        ->call('detectRepository')
        ->assertDispatched('error', 'Destination not found.')
        ->assertSet('detectionRan', false);
});

test('environment import stores valid keys and skips malformed keys', function () {
    $application = Application::factory()->create(['build_pack' => 'dockerfile']);
    $component = new class extends PublicGitRepository
    {
        public function importInto(Application $application): void
        {
            $this->importDetectedEnvironmentVariables($application);
        }
    };
    $component->envImported = true;
    $component->envExampleVars = ['VALID_KEY' => 'value', 'invalid.key' => 'ignored', '1BAD' => 'ignored'];
    $component->importInto($application);
    expect($application->environment_variables()->pluck('value', 'key')->all())->toBe(['VALID_KEY' => 'value']);
});

test('environment import updates a default variable instead of adding a second one', function () {
    $application = Application::factory()->create(['build_pack' => 'nixpacks']);
    $component = new class extends PublicGitRepository
    {
        public function importInto(Application $application): void
        {
            $this->importDetectedEnvironmentVariables($application);
        }
    };
    $component->envImported = true;
    $component->envExampleVars = ['NIXPACKS_NODE_VERSION' => '20'];
    $component->importInto($application);

    expect($application->environment_variables()->where('key', 'NIXPACKS_NODE_VERSION')->pluck('value')->all())->toBe(['20']);
});

class RepositoryScanStateTestComponent extends PublicGitRepository
{
    public function mount() {}

    public function render()
    {
        return '<div></div>';
    }
}

/**
 * A member of the team with the given grants, and a project environment with an application on a remote server.
 *
 * @return array{0: Environment, 1: StandaloneDocker}
 */
function repositoryScanMemberSetup(Team $team, User $user, callable $grants, bool $localhost = false): array
{
    $server = Server::factory()->create(array_filter([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
        'id' => $localhost ? 0 : null,
    ], fn ($value) => $value !== null));
    $server->settings->forceFill(['is_reachable' => true, 'is_usable' => true])->save();
    $destination = $server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $team->members()->attach($user->id, ['role' => 'member', 'access' => json_encode($grants($project))]);

    return [$environment, $destination];
}

function startRepositoryScan(Environment $environment, $destination): Testable
{
    fakeRemoteProcesses(['*' => Process::result()]);

    return Livewire\Livewire::test(RepositoryScanStateTestComponent::class)
        ->set('git_repository', 'https://github.com/test/repo')
        ->set('git_branch', 'main')
        ->set('parameters', ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid])
        ->set('query', ['destination' => $destination->uuid])
        ->call('detectRepository');
}

test('member with team-wide full access can scan on a remote server', function () {
    [$environment, $destination] = repositoryScanMemberSetup($this->team, $this->user, fn () => [['scope' => 'team', 'levels' => ['root']]]);

    startRepositoryScan($environment, $destination)->assertSet('detectionRan', true);

    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), 'https://github.com/test/repo'));
});

test('member with write access on the project can scan in that project', function () {
    [$environment, $destination] = repositoryScanMemberSetup($this->team, $this->user, fn (Project $project) => [['scope' => 'project', 'uuid' => $project->uuid, 'levels' => ['write']]]);

    startRepositoryScan($environment, $destination)->assertSet('detectionRan', true);

    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), 'https://github.com/test/repo'));
});

test('member with team-wide full access cannot scan on the server that runs Coolify', function () {
    [$environment, $destination] = repositoryScanMemberSetup($this->team, $this->user, fn () => [['scope' => 'team', 'levels' => ['root']]], localhost: true);

    startRepositoryScan($environment, $destination)->assertForbidden();

    Process::assertNothingRan();
});

test('clients cannot change the detected Dockerfile allowlist', function () {
    expect(fn () => Livewire\Livewire::test(RepositoryScanStateTestComponent::class)
        ->set('detectedDockerfiles', ['../../outside/Dockerfile']))
        ->toThrow(CannotUpdateLockedPropertyException::class);
});

test('deploy key scans clone with the key, like a deployment', function () {
    $application = (new Application)->forceFill(['git_repository' => 'git@github.com:test/private.git', 'git_branch' => 'main', 'git_commit_sha' => 'HEAD', 'private_key_id' => 5]);
    $application->setRelation('settings', (new ApplicationSetting)->forceFill(['is_git_shallow_clone_enabled' => true, 'is_git_submodules_enabled' => false]));
    $application->setRelation('source', null);
    $application->setRelation('private_key', (new PrivateKey)->forceFill(['private_key' => 'test-key']));
    $detector = new RepositoryDetector($application, '/', new Server);

    $clone = (new ReflectionMethod($detector, 'scanCommands'))->invoke($detector, 'scan-test')->get(1);

    expect($clone)->toStartWith('sh -c ')
        ->toContain(base64_encode('test-key'))
        ->toContain('-i /root/.ssh/id_rsa_coolify_scan-test')
        ->toContain('git@github.com:test/private.git');
});

test('scan does not connect to a server that is not validated', function () {
    [$environment, $destination] = repositoryScanMemberSetup($this->team, $this->user, fn () => [['scope' => 'team', 'levels' => ['root']]]);
    $destination->server->settings->forceFill(['is_reachable' => false, 'is_usable' => false])->save();

    startRepositoryScan($environment, $destination)
        ->assertDispatched('error')
        ->assertSet('detectionRan', false);

    Process::assertNothingRan();
});

class DeployKeyScanTestComponent extends GithubPrivateRepositoryDeployKey
{
    public function mount() {}

    public function render()
    {
        return '<div></div>';
    }
}

function deployKeyForScan(Team $team, array $attributes = []): PrivateKey
{
    // The factory gives every key the same text, so the key is created without the duplicate check.
    return PrivateKey::withoutEvents(fn () => PrivateKey::factory()->create([
        'uuid' => (string) Str::uuid(),
        'team_id' => $team->id,
        'name' => 'deploy key',
        'private_key' => 'deploy-key-secret',
        'is_git_related' => true,
        ...$attributes,
    ]));
}

function startDeployKeyScan(Environment $environment, $destination, PrivateKey $privateKey): Testable
{
    fakeRemoteProcesses(['*' => Process::result()]);

    return Livewire\Livewire::test(DeployKeyScanTestComponent::class)
        ->set('repository_url', 'git@github.com:test/private.git')
        ->set('branch', 'main')
        ->set('parameters', ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid])
        ->set('query', ['destination' => $destination->uuid])
        ->set('private_key_id', $privateKey->id)
        ->call('detectRepository');
}

test('member with write access on the project cannot scan with a team deploy key', function () {
    [$environment, $destination] = repositoryScanMemberSetup($this->team, $this->user, fn (Project $project) => [['scope' => 'project', 'uuid' => $project->uuid, 'levels' => ['write']]]);

    startDeployKeyScan($environment, $destination, deployKeyForScan($this->team))->assertForbidden();

    Process::assertNothingRan();
});

test('member with team-wide write cannot scan with the key of the server that runs Coolify', function () {
    [$environment, $destination] = repositoryScanMemberSetup($this->team, $this->user, fn () => [['scope' => 'team', 'levels' => ['write']]]);
    $hostKey = deployKeyForScan($this->team, ['name' => 'host key', 'is_git_related' => false]);
    Server::factory()->create(['team_id' => $this->team->id, 'ip' => 'host.docker.internal', 'private_key_id' => $hostKey->id]);

    $component = new DeployKeyScanTestComponent;
    $component->parameters = ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid];
    $component->query = ['destination' => $destination->uuid];
    $component->repository_url = 'git@github.com:test/private.git';
    $component->branch = 'main';
    $component->private_key_id = $hostKey->id;
    fakeRemoteProcesses(['*' => Process::result()]);

    expect(fn () => $component->detectRepository())->toThrow(AuthorizationException::class);
    Process::assertNothingRan();
});

test('owner of another team cannot scan with a deploy key of a team where the user is a member', function () {
    [$environment, $destination] = repositoryScanMemberSetup($this->team, $this->user, fn () => [['scope' => 'team', 'levels' => ['write']]]);
    $deployKey = deployKeyForScan($this->team);
    $otherTeam = Team::factory()->create();
    $otherTeam->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => ['id' => $otherTeam->id]]);

    $component = new DeployKeyScanTestComponent;
    $component->parameters = ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid];
    $component->query = ['destination' => $destination->uuid];
    $component->repository_url = 'git@github.com:test/private.git';
    $component->branch = 'main';
    $component->private_key_id = $deployKey->id;
    fakeRemoteProcesses(['*' => Process::result()]);

    expect(fn () => $component->detectRepository())->toThrow(NotFoundHttpException::class);
    Process::assertNothingRan();
});

test('member with team-wide write can scan with a team deploy key', function () {
    [$environment, $destination] = repositoryScanMemberSetup($this->team, $this->user, fn () => [['scope' => 'team', 'levels' => ['write']]]);
    $deployKey = deployKeyForScan($this->team);
    fakeRemoteProcesses(['*' => Process::result()]);

    Livewire\Livewire::test(DeployKeyScanTestComponent::class)
        ->set('repository_url', 'git@github.com:test/private.git')
        ->set('branch', 'main')
        ->set('parameters', ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid])
        ->set('query', ['destination' => $destination->uuid])
        ->call('setPrivateKey', $deployKey->id)
        ->call('detectRepository')
        ->assertSet('detectionRan', true);

    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), base64_encode('deploy-key-secret')));
});
