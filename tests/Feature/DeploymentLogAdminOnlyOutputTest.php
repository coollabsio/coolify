<?php

use App\Livewire\Project\Application\Deployment\Show;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;
use Tests\Golden\Support\GoldenHarness;

uses(RefreshDatabase::class);

/**
 * Container logs and the commands of an application are only for users who can change the application. A read-only
 * member can open the deployment page, so the deployment log must not show them to that member.
 */
beforeEach(function () {
    Server::flushIdentityMap();
});

/**
 * Runs a rolling update of a Docker image application, whose new container is unhealthy, through the real deployment job.
 *
 * @param  array<string, mixed>  $application
 * @param  list<array<string, mixed>>  $replies
 */
function deployWithAdminOnlyOutput(array $application, array $replies): void
{
    $fixture = GoldenHarness::load(GoldenHarness::fixtureDirectory('applications').'/rolling-update.yaml');
    $fixture['application'] = [...$fixture['application'], ...$application];
    $fixture['server_replies'] = [...$replies, ...$fixture['server_replies']];

    GoldenHarness::run($fixture);
}

/**
 * The deployment log as the deployment page shows it to the user, and as it exports it.
 */
function deploymentPageLog(User $user): string
{
    $application = Application::query()->where('uuid', 'goldenrolling00000000001')->firstOrFail();
    $team = $application->team();
    test()->actingAs($user);
    session(['currentTeam' => $team]);

    $component = Livewire::test(Show::class, [
        'project_uuid' => $application->environment->project->uuid,
        'environment_uuid' => $application->environment->uuid,
        'application_uuid' => $application->uuid,
        'deployment_uuid' => ApplicationDeploymentQueue::query()->where('application_id', $application->id)->value('deployment_uuid'),
    ]);

    return $component->instance()->logLines->pluck('line')->implode("\n")."\n".$component->instance()->exportLogs();
}

function teamUser(string $role): User
{
    $user = User::factory()->create();
    Application::query()->where('uuid', 'goldenrolling00000000001')->firstOrFail()->team()->members()->attach($user->id, ['role' => $role]);

    return $user;
}

it('shows the container logs and the health check command of a failed health check only to users who can change the application', function () {
    deployWithAdminOnlyOutput([
        'health_check_enabled' => true,
        'health_check_type' => 'cmd',
        'health_check_command' => 'mysqladmin ping -uroot -pHealthPassword-4711',
        'health_check_retries' => 1,
        'health_check_start_period' => 0,
    ], [
        ['match' => '{{json .State.Health.Status}}', 'stdout' => '"unhealthy"'],
        ['match' => '{{json .State.Health.Log}}', 'stdout' => '[{"Output":"probe-output-canary","ExitCode":1}]'],
        ['match' => 'docker logs -n 100', 'stdout' => 'container-log-canary'],
    ]);

    $memberLog = deploymentPageLog(teamUser('member'));
    expect($memberLog)->toContain('New container is unhealthy.')
        ->not->toContain('container-log-canary')
        ->not->toContain('probe-output-canary')
        ->not->toContain('HealthPassword-4711');

    expect(deploymentPageLog(teamUser('admin')))->toContain('container-log-canary')
        ->toContain('probe-output-canary')
        ->toContain('mysqladmin ping -uroot -pHealthPassword-4711');
});

it('hides the pre-deployment command and its output of a failed deployment from read-only members', function () {
    deployWithAdminOnlyOutput([
        'pre_deployment_command' => "mysql -uroot -pMigrationPassword-4711 shop -e 'source /migrate.sql'",
    ], [
        ['match' => 'MigrationPassword-4711', 'stdout' => '', 'stderr' => 'ERROR 1045 migration-output-canary', 'exit_code' => 1],
    ]);

    $memberLog = deploymentPageLog(teamUser('member'));
    expect($memberLog)->toContain('Deployment failed: Command execution failed (exit code 1)')
        ->not->toContain('MigrationPassword-4711')
        ->not->toContain('migration-output-canary');

    expect(deploymentPageLog(teamUser('admin')))->toContain('MigrationPassword-4711')
        ->toContain('Error: ERROR 1045 migration-output-canary');
});

it('shows the output of a failed post-deployment command only to users who can change the application', function () {
    deployWithAdminOnlyOutput([
        'post_deployment_command' => 'php artisan cache:warm',
    ], [
        ['match' => 'cache:warm', 'stdout' => 'post-deploy-output-canary', 'exit_code' => 1],
    ]);

    $memberLog = deploymentPageLog(teamUser('member'));
    expect($memberLog)->toContain('Post-deployment command failed.')
        ->not->toContain('post-deploy-output-canary');

    expect(deploymentPageLog(teamUser('admin')))->toContain('post-deploy-output-canary');
});

it('shows the repository address in the deployment log without its credentials', function (string $case, array $deployment, string $line) {
    $fixture = GoldenHarness::load(GoldenHarness::fixtureDirectory('applications')."/{$case}.yaml");
    $fixture['application'] = [...$fixture['application'], 'uuid' => 'goldenrolling00000000001', 'git_repository' => 'https://canary-token@10.0.0.5/acme/shop.git'];
    $fixture['deployment'] = [...$fixture['deployment'], ...$deployment];
    GoldenHarness::run($fixture);

    expect(deploymentPageLog(teamUser('member')))->toContain($line)->not->toContain('canary-token');
})->with([
    'deployment' => ['dockerfile', [], 'Importing https://10.0.0.5/acme/shop.git:main'],
    'restart' => ['nixpacks', ['restart_only' => true], 'Restarting https://10.0.0.5/acme/shop.git:main on'],
    'pull request' => ['preview-public', [], 'Starting pull request (#7) deployment of https://10.0.0.5/acme/shop.git:main.'],
    'Compose pull request' => ['compose-fork-preview', [], 'deployment of https://10.0.0.5/acme/shop.git:main to'],
]);
