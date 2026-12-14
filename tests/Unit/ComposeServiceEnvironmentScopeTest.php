<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Symfony\Component\Yaml\Yaml;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

const SCOPED_COMPOSE_FILE = <<<'YAML'
services:
  api:
    build: ./api
  worker:
    build:
      context: ./worker
      args:
        - EXISTING=1
  db:
    image: postgres
YAML;

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Notification::fake();
    Queue::fake();
});

/**
 * Deploys a Docker Compose application whose variable API_TOKEN is scoped to the service `api`, and returns
 * the build sections of the Compose file that the deployment writes to the server.
 *
 * @return array<string, mixed> service name => build section (null without one)
 */
function deployedComposeBuilds(int $pullRequestId = 0, array $settings = []): array
{
    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id]);
    $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id]);
    $application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockercompose',
        'git_repository' => 'https://github.com/acme/app',
        'git_branch' => 'main',
        'docker_compose_location' => '/docker-compose.yaml',
    ]);
    $application->settings()->update($settings + ['use_build_secrets' => false, 'is_preview_deployments_enabled' => true]);
    EnvironmentVariable::query()->where('resourceable_type', Application::class)->where('resourceable_id', $application->id)->delete();
    foreach ([false, true] as $isPreview) {
        EnvironmentVariable::query()->updateOrCreate(
            ['key' => 'API_TOKEN', 'is_preview' => $isPreview, 'resourceable_type' => Application::class, 'resourceable_id' => $application->id],
            ['value' => 'secret', 'is_buildtime' => true, 'is_runtime' => true, 'compose_services' => ['api']],
        );
    }
    if ($pullRequestId !== 0) {
        ApplicationPreview::create(['application_id' => $application->id, 'pull_request_id' => $pullRequestId, 'pull_request_html_url' => "https://github.com/acme/app/pull/{$pullRequestId}"])
            ->forceFill(['is_fork_pull_request' => false])->save();
    }
    $queue = ApplicationDeploymentQueue::create([
        'application_id' => (string) $application->id,
        'deployment_uuid' => 'scope-deploy',
        'pull_request_id' => $pullRequestId,
        'commit' => 'HEAD',
        'status' => ApplicationDeploymentStatus::QUEUED->value,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
    ]);

    $written = null;
    fakeRemoteProcesses(['*' => function (PendingProcess $process) use (&$written) {
        $script = remoteProcessScript($process);
        if (str_contains($script, 'tee /artifacts/scope-deploy/docker-compose.yaml')) {
            $written = $process->input;
        }

        return match (true) {
            str_contains($script, 'ls-remote') => Process::result(str_repeat('a', 40)."\trefs/heads/main\n"),
            str_contains($script, 'cat-file blob'), str_contains($script, '__COOLIFY_COMPOSE_SYMLINK__') => Process::result(SCOPED_COMPOSE_FILE),
            str_contains($script, 'rev-parse HEAD') => Process::result(str_repeat('a', 40)."\n"),
            default => Process::result(''),
        };
    }]);

    try {
        (new ApplicationDeploymentJob($queue->id))->handle();
    } catch (Throwable) {
        // The fake server cannot finish the deployment; the Compose file is written before the build.
    }

    expect($written)->toBeString('the deployment wrote no Compose file');

    return collect(Yaml::parse((string) str($written)->after('services:')->prepend('services:'))['services'])
        ->map(fn (array $service) => isset($service['build']) ? collect($service['build'])->except('labels')->all() : null)
        ->all();
}

it('gives each Compose service build only the scoped build arguments of that service', function () {
    expect(deployedComposeBuilds())->toBe([
        'api' => ['context' => './api', 'args' => ['API_TOKEN']],
        'worker' => ['context' => './worker', 'args' => ['EXISTING=1']],
        'db' => null,
    ]);
});

it('matches the scopes of a preview deployment that renames its services to the service names of the Compose file', function () {
    // On the predefined network, a preview renames its services to "<name>-pr-<id>".
    expect(deployedComposeBuilds(pullRequestId: 7, settings: ['connect_to_docker_network' => true]))->toMatchArray([
        'api-pr-7' => ['context' => './api', 'args' => ['API_TOKEN']],
        'worker-pr-7' => ['context' => './worker', 'args' => ['EXISTING=1']],
    ]);
});
