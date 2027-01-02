<?php

use App\Jobs\VolumeBackupJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Once;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

/** A failure that the user can solve gives its reason and not a 500. */
beforeEach(function () {
    Queue::fake();
    Sleep::fake();
    config()->set('app.maintenance.driver', 'file');
    config()->set('cache.default', 'array');
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    Once::flush();
    Server::flushIdentityMap();

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->token = $this->owner->createToken('failures', ['root'])->plainTextToken;
    $this->key = PrivateKey::factory()->create(['team_id' => $this->team->id]);

    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $this->key->id]);
    $this->server->settings()->update(['ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl', 'is_reachable' => true, 'is_usable' => true, 'is_terminal_enabled' => true]);
    $docker = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = $this->project->environments()->first() ?? Environment::factory()->create(['project_id' => $this->project->id]);
    $place = ['environment_id' => $this->environment->id, 'destination_id' => $docker->id, 'destination_type' => $docker->getMorphClass()];
    $this->application = Application::factory()->create($place);
    $this->service = Service::factory()->create([...$place, 'server_id' => $this->server->id,
        'docker_compose_raw' => "services:\n  app:\n    image: nginx\n", 'docker_compose' => "services:\n  app:\n    image: nginx\n"]);
});

afterEach(function () {
    Server::flushIdentityMap();
});

function failingServer(): void
{
    Process::fake(fn () => Process::result(errorOutput: 'ssh: connect to host 10.0.0.9 port 22: No route to host', exitCode: 255));
}

function failingGithubApp(?string $privateKey): GithubApp
{
    $key = $privateKey === null ? null : test()->key;
    if ($key) {
        PrivateKey::query()->whereKey($key->id)->toBase()->update(['private_key' => encrypt($privateKey, false)]);
    }

    return GithubApp::create(['name' => 'my-app', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 1, 'installation_id' => 2,
        'client_id' => 'id', 'client_secret' => 'secret', 'webhook_secret' => 'secret', 'private_key_id' => $key?->id, 'team_id' => test()->team->id, 'is_public' => false]);
}

function rsaKeyForGithub(): string
{
    openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]), $pem);

    return $pem;
}

test('a GitHub App that Coolify cannot use gives its reason', function (?string $key, int $status, string $message, bool $answers = true) {
    Http::fake(['https://api.github.com/app/installations/2/access_tokens' => $answers ? Http::response(['message' => 'Not Found'], 404) : Http::failedConnection()]);
    $app = failingGithubApp($key === 'valid' ? rsaKeyForGithub() : $key);

    foreach (['', '/acme/shop/branches'] as $path) {
        $this->withToken($this->token)->getJson("/api/v1/github-apps/{$app->id}/repositories{$path}")->assertStatus($status)->assertExactJson(['message' => $message]);
    }
    $this->withToken($this->token)->postJson('/api/v1/applications/private-github-app', [
        'project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid, 'server_uuid' => $this->server->uuid, 'github_app_uuid' => $app->uuid,
        'git_repository' => 'acme/shop', 'git_branch' => 'main', 'build_pack' => 'dockerfile', 'ports_exposes' => '80',
    ])->assertStatus($status)->assertExactJson(['message' => $message]);
})->with([
    'without a private key' => [null, 422, 'Private key not found for this GitHub App.'],
    'with a wrong private key' => ['no key', 422, 'The private key of this GitHub App is not valid.'],
    'without an installation' => ['valid', 502,
        'Failed to get installation token for my-app with error: GitHub App installation 2 was not found. Install the GitHub App again or update its installation ID.'],
    'without an answer of GitHub' => ['valid', 502,
        'Could not connect to the GitHub API. Check the API URL of the GitHub App and the network connection of Coolify.', false],
]);

test('a service on a server that does not answer gives the reason', function (string $path) {
    failingServer();

    $this->withToken($this->token)->postJson('/api/v1/'.sprintf($path, $this->service->uuid))
        ->assertStatus(502)->assertExactJson(['message' => 'ssh: connect to host 10.0.0.9 port 22: No route to host']);
})->with([
    'deploy' => 'deploy?uuid=%s',
    'start' => 'services/%s/start',
    'restart' => 'services/%s/restart',
]);

test('a deployment of a pull request of a service finds no pull request', function () {
    $this->withToken($this->token)->postJson("/api/v1/deploy?uuid={$this->service->uuid}&pull_request_id=5")
        ->assertOk()->assertJsonPath('deployments.0.message', 'Pull request 5 not found for this resource.');
});

test('the terminal shows why it cannot list the containers', function () {
    failingServer();

    $this->actingAs($this->owner)->postJson("/terminal/application/{$this->application->uuid}/containers")
        ->assertStatus(502)->assertExactJson(['message' => 'ssh: connect to host 10.0.0.9 port 22: No route to host']);
});

test('a storage backup schedule stays while its backup runs', function () {
    $volume = LocalPersistentVolume::create(['name' => 'data', 'mount_path' => '/data', 'resource_id' => $this->application->id, 'resource_type' => $this->application->getMorphClass()]);
    $backup = $volume->scheduledBackups()->create(['team_id' => $this->team->id, 'frequency' => 'daily', 'enabled' => true]);
    expect(Cache::lock(VolumeBackupJob::lockKey($backup->id), 60)->get())->toBeTrue();

    $this->actingAs($this->owner)
        ->postJson("/project/{$this->project->uuid}/environment/{$this->environment->uuid}/application/{$this->application->uuid}/backups/{$backup->uuid}/delete", ['password' => 'password'])
        ->assertStatus(409)->assertExactJson(['message' => 'Could not delete the backup schedule: Wait for the queued or running storage backup to finish before deleting this schedule.']);
    expect($backup->fresh())->not->toBeNull();
});
