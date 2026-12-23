<?php

use App\Jobs\PlanEnvironmentConfigJob;
use App\Models\Application;
use App\Models\EnvironmentConfigLink;
use App\Models\User;
use App\Services\ProjectConfig\RepositoryFile;
use App\Services\ProjectConfig\RepositoryFileReader;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

/**
 * coolify.json that Smart Scan found, in the Svelte "New resource" page (ResourceCreateController configPlan and
 * configCreate): the plan, the resources created from the file one time, and the link of the environment.
 */
beforeEach(function () {
    Queue::fake();
    $this->fx = projectConfigFixture();
    app()->instance(RepositoryFileReader::class, new class extends RepositoryFileReader
    {
        public ?string $readCommit = null;

        public function read(EnvironmentConfigLink $link, ?string $commit = null): RepositoryFile
        {
            $this->readCommit = $commit;

            return new RepositoryFile(json_encode(['version' => 1, 'resources' => ['web' => [
                'type' => 'application', 'build' => ['pack' => 'dockerfile'], 'ports' => ['exposes' => '3000'],
                'env' => ['MODE' => ['value' => 'production']],
            ]]]), str_repeat('b', 40), false);
        }
    });
});

function svelteConfigRequest(object $test, User $user, string $endpoint, array $body = [])
{
    $parameters = ['project_uuid' => $test->fx['project']->uuid, 'environment_uuid' => $test->fx['environment']->uuid];

    return $test->actingAs($user)
        ->withSession(['currentTeam' => $test->fx['team']])
        ->postJson(route("project.resource.create.{$endpoint}", $parameters), [
            'flow' => 'public',
            'repository_url' => 'https://gitlab.com/someone/fork',
            'git_branch' => 'main',
            'base_directory' => '/',
            'config_file' => 'coolify.json',
            'config_source' => 'template',
            'destination' => $test->fx['destination']->uuid,
            ...$body,
        ]);
}

it('shows the plan of coolify.json with the repository of the form and saves nothing', function () {
    svelteConfigRequest($this, $this->fx['user'], 'config-plan')
        ->assertOk()
        ->assertJsonPath('error', null)
        ->assertJsonPath('plan.commit', str_repeat('b', 40))
        ->assertJsonPath('plan.link.repository', 'https://gitlab.com/someone/fork')
        ->assertJsonPath('plan.link.file_path', 'coolify.json')
        ->assertJsonPath('plan.groups.0.key', 'web')
        ->assertJsonPath('plan.groups.0.tag', 'New')
        ->assertJsonPath('canCreate', true)
        ->assertJsonPath('canLink', true);

    expect(Application::count())->toBe(0)
        ->and(EnvironmentConfigLink::count())->toBe(0);
});

it('reads coolify.json in the base directory', function () {
    svelteConfigRequest($this, $this->fx['user'], 'config-plan', ['base_directory' => '/apps/web'])
        ->assertOk()
        ->assertJsonPath('plan.link.file_path', 'apps/web/coolify.json');
});

it('creates the resources from coolify.json at the commit of the plan', function () {
    $response = svelteConfigRequest($this, $this->fx['user'], 'config-create', ['commit' => str_repeat('c', 40)]);

    $application = Application::sole();
    $response->assertOk()->assertJsonPath('redirect', route('project.application.configuration', [
        'project_uuid' => $this->fx['project']->uuid,
        'environment_uuid' => $this->fx['environment']->uuid,
        'application_uuid' => $application->uuid,
    ]));
    expect($application->git_repository)->toBe('https://gitlab.com/someone/fork')
        ->and($application->destination_id)->toBe($this->fx['destination']->id)
        ->and(app(RepositoryFileReader::class)->readCommit)->toBe(str_repeat('c', 40))
        ->and(EnvironmentConfigLink::count())->toBe(0);
});

it('links the environment to coolify.json when an admin confirms', function () {
    svelteConfigRequest($this, $this->fx['user'], 'config-create', ['config_source' => 'file'])
        ->assertOk()
        ->assertJsonPath('redirect', route('project.environment.configuration', [
            'project_uuid' => $this->fx['project']->uuid,
            'environment_uuid' => $this->fx['environment']->uuid,
        ]));

    $link = EnvironmentConfigLink::sole();
    expect($link->environment_id)->toBe($this->fx['environment']->id)
        ->and($link->repository)->toBe('https://gitlab.com/someone/fork')
        ->and($link->read_server_id)->toBe($this->fx['server']->id);
    Queue::assertPushed(PlanEnvironmentConfigJob::class);
});

it('does not let a member who is not a team admin link the environment', function () {
    $member = User::factory()->create();
    // Root on the environment: the member can create resources there, but only a team admin can link the file.
    $this->fx['team']->members()->attach($member->id, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'environment', 'uuid' => $this->fx['environment']->uuid, 'levels' => ['root']],
    ])]);

    svelteConfigRequest($this, $member, 'config-plan', ['config_source' => 'file'])
        ->assertOk()
        ->assertJsonPath('canLink', false)
        ->assertJsonPath('canCreate', false);

    svelteConfigRequest($this, $member, 'config-create', ['config_source' => 'file'])
        ->assertStatus(422)
        ->assertJsonPath('toast.description', 'Only a team admin can link coolify.json.');

    expect(EnvironmentConfigLink::count())->toBe(0);
});
