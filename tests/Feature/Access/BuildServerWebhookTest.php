<?php

use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Application\DeploymentFailed;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

const BUILD_SERVER_WEBHOOK_REFUSAL = 'This application builds on a build server of the team, and no deployment there has used its current build settings yet. A user with write access on the whole team must deploy it once.';

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    Notification::fake();
    InstanceSettings::forceCreate(['id' => 0]);

    $this->travelTo('2026-01-02 12:00:00');
    $this->team = Team::factory()->create();
    $this->team->discordNotificationSettings->update(['discord_enabled' => true, 'discord_webhook_url' => 'https://discord.com/api/webhooks/1/x', 'deployment_failure_discord_notifications' => true]);
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $newServer = function (string $role): Server {
        $server = Server::factory()->create(['team_id' => $this->team->id]);
        $server->settings()->update(['is_reachable' => true, 'is_usable' => true, 'server_role' => $role]);

        return $server->fresh();
    };
    $this->server = $newServer('both');
    $this->builder = $newServer('build');
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $this->server->standaloneDockers()->sole()->id,
        'destination_type' => $this->server->standaloneDockers()->sole()->getMorphClass(),
        'git_repository' => 'https://git.example.com/acme/shop',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'docker_registry_image_name' => 'registry.example.com/acme/shop',
    ]);
    $this->application->settings->update(['is_build_server_enabled' => true, 'is_auto_deploy_enabled' => true, 'is_preview_deployments_enabled' => true]);
    $this->shared = SharedEnvironmentVariable::create(['key' => 'FLAG', 'value' => 'a', 'type' => 'project', 'project_id' => $this->project->id, 'team_id' => $this->team->id]);
    $this->application->environment_variables()->create(['key' => 'FLAGS', 'value' => '{{project.FLAG}}', 'is_preview' => true, 'is_buildtime' => true]);

    $this->member = User::factory()->create();
    $this->team->members()->attach($this->member->id, ['role' => 'member', 'access' => json_encode([['scope' => 'project', 'uuid' => $this->project->uuid, 'levels' => ['write']]])]);

    $this->travelTo('2026-01-03 12:00:00');
});

afterEach(function () {
    Server::flushIdentityMap();
});

/** A successful deployment with the settings of now. */
function buildServerWebhookDeployed(Application $application, ?int $buildServerId, array $values = []): void
{
    test()->travel(1)->minutes();
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => $application->id, 'deployment_uuid' => 'deployed-'.ApplicationDeploymentQueue::count(), 'status' => 'finished', 'commit' => 'HEAD', 'pull_request_id' => 0,
        'server_id' => $application->destination->server_id, 'destination_id' => $application->destination_id, 'build_server_id' => $buildServerId, ...$values,
    ]);
    $application->fresh()->markDeploymentConfigurationApplied($deployment);
    test()->travel(1)->minutes();
}

function buildServerWebhookSend(Application $application, string $event): string
{
    $repository = ['id' => 1, 'full_name' => 'acme/shop'];
    $body = json_encode($event === 'push'
        ? ['ref' => 'refs/heads/main', 'after' => str_repeat('c', 40), 'repository' => $repository, 'commits' => []]
        : ['action' => 'opened', 'number' => 7, 'repository' => $repository, 'pull_request' => [
            'html_url' => 'https://git.example.com/acme/shop/pulls/7', 'title' => 'Change',
            'head' => ['ref' => 'change', 'sha' => str_repeat('c', 40), 'repo' => $repository],
            'base' => ['ref' => 'main', 'repo' => $repository],
        ]]);

    return test()->call('POST', '/webhooks/source/gitea/events/manual', [], [], [], [
        'HTTP_X-Gitea-Event' => $event,
        'HTTP_X-Hub-Signature-256' => 'sha256='.hash_hmac('sha256', $body, $application->manual_webhook_secret_gitea),
        'CONTENT_TYPE' => 'application/json',
    ], $body)->assertOk()->getContent();
}

test('a webhook deploys on a build server only with build settings that were deployed there', function (?Closure $change, bool $deploys, string $event = 'push') {
    buildServerWebhookDeployed($this->application, $this->builder->id);
    $change?->call($this, $this->application->fresh());

    $answer = buildServerWebhookSend($this->application, $event);

    $deployment = ApplicationDeploymentQueue::where('commit', str_repeat('c', 40))->sole();
    expect(str_contains($answer, BUILD_SERVER_WEBHOOK_REFUSAL))->toBe(! $deploys, $answer)
        ->and($deployment->status)->toBe($deploys ? 'in_progress' : 'failed')
        ->and(str_contains((string) $deployment->logs, BUILD_SERVER_WEBHOOK_REFUSAL))->toBe(! $deploys);
    Queue::assertPushed(ApplicationDeploymentJob::class, $deploys ? 1 : 0);
    Notification::assertSentTimes(DeploymentFailed::class, $deploys ? 0 : 1);
})->with([
    'no change' => [null, true],
    'another start of the container' => [fn (Application $application) => $application->update(['health_check_path' => '/up']), true],
    'another install command' => [fn (Application $application) => $application->update(['install_command' => 'npm ci']), false],
    'another start command' => [fn (Application $application) => $application->update(['start_command' => 'npm start']), false],
    'another registry image name' => [fn (Application $application) => $application->update(['docker_registry_image_name' => 'registry.example.com/other/shop']), false],
    'another registry image tag' => [fn (Application $application) => $application->update(['docker_registry_image_tag' => 'stable']), false],
    'a pull request after another registry image name' => [fn (Application $application) => $application->update(['docker_registry_image_name' => 'registry.example.com/other/shop']), false, 'pull_request'],
    'another variable of Nixpacks' => [fn (Application $application) => $application->environment_variables()->create(['key' => 'NIXPACKS_INSTALL_CMD', 'value' => 'npm ci', 'is_buildtime' => false, 'is_preview' => false]), false],
    'a variable that a deployment adds' => [fn (Application $application) => $application->environment_variables()->create(['key' => 'NIXPACKS_PHP_ROOT_DIR', 'value' => '/app/public', 'is_preview' => false]), true],
    'another build-time variable of previews' => [fn (Application $application) => $application->environment_variables()->create(['key' => 'OTHER', 'value' => 'x', 'is_buildtime' => true, 'is_preview' => true]), false],
    'a build-time variable that is now for the runtime only' => [function (Application $application) {
        $variable = $application->environment_variables()->create(['key' => 'FLAGS', 'value' => 'x', 'is_buildtime' => true, 'is_preview' => false]);
        buildServerWebhookDeployed($application, $this->builder->id);
        $variable->update(['is_buildtime' => false]);
    }, false],
    'another value of a variable for the runtime only' => [function (Application $application) {
        $variable = $application->environment_variables()->create(['key' => 'FLAGS', 'value' => 'x', 'is_buildtime' => false, 'is_preview' => false]);
        buildServerWebhookDeployed($application, $this->builder->id);
        $variable->update(['value' => 'y']);
    }, true],
    'another shared variable of previews' => [fn () => $this->shared->update(['value' => 'b']), false],
    'a removed build-time variable of previews' => [fn (Application $application) => $application->environment_variables_preview()->where('key', 'FLAGS')->sole()->delete(), false],
    'a pull request after a removed build-time variable of previews' => [fn (Application $application) => $application->environment_variables_preview()->where('key', 'FLAGS')->sole()->delete(), false, 'pull_request'],
    'a build-time variable of previews that is now for the runtime only' => [fn (Application $application) => $application->environment_variables_preview()->where('key', 'FLAGS')->sole()->update(['is_buildtime' => false]), false],
    'a removed shared variable of previews' => [fn () => $this->shared->delete(), false],
    'a removed variable of previews for the runtime only' => [function (Application $application) {
        $variable = $application->environment_variables()->create(['key' => 'OTHER', 'value' => 'x', 'is_buildtime' => false, 'is_preview' => true]);
        buildServerWebhookDeployed($application, $this->builder->id);
        $variable->delete();
    }, true],
    'a removed build-time variable of previews before a deployment on its own server' => [function (Application $application) {
        $application->environment_variables_preview()->where('key', 'FLAGS')->sole()->delete();
        buildServerWebhookDeployed($application, null);
    }, false],
    'a removed build-time variable of previews before a deployment on the build server' => [function (Application $application) {
        $application->environment_variables_preview()->where('key', 'FLAGS')->sole()->delete();
        buildServerWebhookDeployed($application, $this->builder->id);
    }, true],
    'a deployment that did not record the variables of previews' => [function () {
        $deployment = ApplicationDeploymentQueue::sole();
        $deployment->update(['configuration_snapshot' => Arr::except($deployment->configuration_snapshot, 'preview_build_hash')]);
    }, false],
    'a deployment with the change on its own server' => [function (Application $application) {
        $application->update(['install_command' => 'npm ci']);
        buildServerWebhookDeployed($application, null);
    }, false],
    'a rollback after the change' => [function (Application $application) {
        $application->update(['install_command' => 'npm ci']);
        buildServerWebhookDeployed($application, $this->builder->id, ['rollback' => true]);
    }, false],
    'a deployment with the change on the build server' => [function (Application $application) {
        $application->update(['install_command' => 'npm ci']);
        buildServerWebhookDeployed($application, $this->builder->id);
    }, true],
    'no deployment on a build server' => [fn () => ApplicationDeploymentQueue::query()->update(['build_server_id' => null]), false],
    'a change in a team where no member has limited access' => [function (Application $application) {
        $application->update(['install_command' => 'npm ci']);
        $this->team->members()->updateExistingPivot($this->member->id, ['access' => null]);
    }, true],
    'a change in a team where the member can only read the project' => [function (Application $application) {
        $application->update(['install_command' => 'npm ci']);
        $this->team->members()->updateExistingPivot($this->member->id, ['access' => json_encode([['scope' => 'project', 'uuid' => $this->project->uuid, 'levels' => ['read']]])]);
    }, true],
    'a change of an application that builds on its own server' => [function (Application $application) {
        $application->update(['install_command' => 'npm ci']);
        $application->settings->update(['is_build_server_enabled' => false]);
    }, true],
    'a pull request without a change' => [null, true, 'pull_request'],
    'a pull request after a change' => [fn (Application $application) => $application->update(['build_command' => 'npm run build']), false, 'pull_request'],
]);

test('build settings that change during a deployment do not count as deployed', function (Closure $change) {
    $atStart = $this->application->fresh()->deploymentConfigurationSnapshot();
    $change->call($this, $this->application);
    $deployment = ApplicationDeploymentQueue::create(['application_id' => $this->application->id, 'deployment_uuid' => 'running', 'status' => 'finished', 'commit' => 'HEAD', 'pull_request_id' => 0,
        'server_id' => $this->server->id, 'destination_id' => $this->application->destination_id, 'build_server_id' => $this->builder->id]);
    $this->application->fresh()->markDeploymentConfigurationApplied($deployment, $atStart);
    $this->travel(1)->minutes();

    expect(buildServerWebhookSend($this->application, 'push'))->toContain(BUILD_SERVER_WEBHOOK_REFUSAL);
})->with([
    'another install command' => [fn (Application $application) => $application->update(['install_command' => 'npm ci'])],
    'a removed build-time variable of previews' => [fn (Application $application) => $application->environment_variables_preview()->where('key', 'FLAGS')->sole()->delete()],
]);
