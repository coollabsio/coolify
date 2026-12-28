<?php

use App\Enums\ConfigRevisionStatus;
use App\Jobs\ApplyEnvironmentConfigJob;
use App\Jobs\PlanEnvironmentConfigJob;
use App\Models\Application;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\StandalonePostgresql;
use App\Models\User;
use App\Services\ProjectConfig\ManagedResources;
use App\Services\ProjectConfig\RepositoryFile;
use App\Services\ProjectConfig\RepositoryFileReader;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia;

/*
 * The Svelte "Config as code" page of an environment (Web\Project\EnvironmentConfigurationController) and the
 * coolify.json badges of the Svelte project and environment pages.
 */

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->fx = projectConfigFixture();
    Queue::fake();
    config()->set('ui.stack', 'svelte');
    config()->set('app.maintenance.store', 'array');
    $this->base = "/project/{$this->fx['project']->uuid}/environment/{$this->fx['environment']->uuid}";
    $this->page = "{$this->base}/configuration";
    app()->instance(RepositoryFileReader::class, new class extends RepositoryFileReader
    {
        public function read(EnvironmentConfigLink $link, ?string $commit = null): RepositoryFile
        {
            return new RepositoryFile(json_encode(['version' => 1, 'resources' => ['cache' => ['type' => 'redis', 'server' => 'prod-1']],
                'environments' => ['production' => ['branch' => 'main']]]), str_repeat('f', 40), false);
        }
    });
    $this->actingAs($this->fx['user']);
});

function svelteConfigMember(object $test): User
{
    $member = User::factory()->create();
    $test->fx['team']->members()->attach($member->id, ['role' => 'member']);

    return $member;
}

function svelteConfigLink(object $test, array $attributes = []): EnvironmentConfigLink
{
    return EnvironmentConfigLink::factory()->create(['environment_id' => $test->fx['environment']->id, 'mode' => 'git', 'repository' => 'https://github.com/acme/infra', 'branch' => 'main', 'read_server_id' => $test->fx['server']->id, ...$attributes]);
}

function svelteConfigWaiting(EnvironmentConfigLink $link): EnvironmentConfigRevision
{
    return EnvironmentConfigRevision::factory()->create([
        'link_id' => $link->id,
        'status' => ConfigRevisionStatus::WaitingApproval,
        'commit_sha' => str_repeat('c', 40),
        'file_contents' => '{"version":1,"resources":{}}',
        'plan' => ['changes' => [
            ['key' => 'old-db', 'kind' => 'remove'],
            ['key' => 'web', 'kind' => 'update', 'path' => 'build.command', 'from' => 'npm run build', 'to' => 'pnpm build'],
        ]],
    ]);
}

it('shows the connect form of an environment without a link to a team admin', function () {
    $this->get($this->page)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Project/EnvironmentConfiguration')
        ->where('link', null)
        ->where('status', null)
        ->where('isTeamAdmin', true)
        ->where('connectServers.0.uuid', $this->fx['destination']->uuid)
        ->where('connectServers.0.name', 'prod-1')
        ->has('connectSources.deploy_key'));
});

it('shows a plan that waits for approval with its values to a team admin and without them to a member', function () {
    $link = svelteConfigLink($this);
    $waiting = svelteConfigWaiting($link);

    $this->get($this->page)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('status.state', 'waiting')
        ->where('link.repository', 'https://github.com/acme/infra')
        ->where('link.server.name', 'prod-1')
        ->where('waiting.uuid', $waiting->uuid)
        ->where('waiting.commit', 'ccccccc')
        ->where('waiting.changeCount', 2)
        ->where('waiting.groups.0.key', 'old-db')
        ->where('waiting.groups.0.removes', true)
        ->where('waiting.groups.1.fields.0.value', 'npm run build → pnpm build')
        ->where('revisions.0.statusLabel', 'Waiting approval')
        ->where('canApprove', true)
        ->has('webhook.webhook_urls.github'));

    $this->actingAs(svelteConfigMember($this));
    $this->get($this->page)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('isTeamAdmin', false)
        ->where('canApprove', false)
        ->where('webhook', null)
        ->where('connectServers', [])
        ->where('waiting.groups.1.fields.0.value', 'changed'));
});

it('does not show the page of an environment of another team', function () {
    $other = projectConfigFixture();
    session(['currentTeam' => $this->fx['team']]);

    $this->get("/project/{$other['project']->uuid}/environment/{$other['environment']->uuid}/configuration")->assertNotFound();
    $this->postJson("/project/{$other['project']->uuid}/environment/{$other['environment']->uuid}/configuration/suspend")->assertNotFound();
});

it('previews and connects a repository for a team admin', function () {
    $form = ['source_type' => 'public', 'repository' => 'https://github.com/acme/infra', 'branch' => 'main', 'file_path' => 'coolify.json', 'destination_uuid' => $this->fx['destination']->uuid];

    $this->postJson("{$this->page}/connect/preview", $form)->assertOk()
        ->assertJsonPath('error', null)
        ->assertJsonPath('plan.commit', 'fffffff')
        ->assertJsonPath('plan.groups.0.key', 'cache')
        ->assertJsonPath('plan.groups.0.tag', 'New');
    expect(EnvironmentConfigLink::count())->toBe(0);

    $this->postJson("{$this->page}/connect/preview", [...$form, 'branch' => ''])->assertOk()
        ->assertJsonPath('plan', null)
        ->assertJsonPath('error', 'The branch field is required.');

    $this->postJson("{$this->page}/connect", $form)->assertOk()->assertJsonPath('toast.type', 'success');
    $link = EnvironmentConfigLink::firstOrFail();
    expect($link->environment_id)->toBe($this->fx['environment']->id)
        ->and($link->read_server_id)->toBe($this->fx['server']->id);
    Queue::assertPushed(PlanEnvironmentConfigJob::class);
});

it('refuses the link actions to a member', function () {
    $member = svelteConfigMember($this);
    $link = svelteConfigLink($this);
    $this->actingAs($member);

    $this->postJson("{$this->page}/connect", ['source_type' => 'public', 'repository' => 'acme/infra', 'branch' => 'main', 'destination_uuid' => $this->fx['destination']->uuid])->assertForbidden();
    $this->postJson("{$this->page}/auto-apply", ['auto_apply' => false])->assertForbidden();
    $this->postJson("{$this->page}/suspend")->assertForbidden();
    $this->deleteJson($this->page)->assertForbidden();
    $this->get("{$this->page}/export")->assertForbidden();

    expect($link->fresh())->not->toBeNull()
        ->and($link->fresh()->auto_apply)->toBeTrue()
        ->and($link->fresh()->suspended_at)->toBeNull();
});

it('changes automatic apply, pauses, resumes, and disconnects for a team admin', function () {
    $link = svelteConfigLink($this);

    $this->postJson("{$this->page}/auto-apply", ['auto_apply' => false])->assertOk();
    expect($link->fresh()->auto_apply)->toBeFalse();

    $this->postJson("{$this->page}/suspend")->assertOk()->assertJsonPath('toast.description', 'Link suspended. Settings can be edited in Coolify again.');
    expect($link->fresh()->isSuspended())->toBeTrue();

    $this->postJson("{$this->page}/resume/preview")->assertOk()->assertJsonPath('groups', []);
    expect($link->fresh()->isSuspended())->toBeTrue();
    $this->postJson("{$this->page}/resume")->assertOk();
    expect($link->fresh()->isSuspended())->toBeFalse();

    $this->deleteJson($this->page, ['password' => ''])->assertOk()->assertJsonPath('toast.type', 'success');
    expect(EnvironmentConfigLink::count())->toBe(0);
});

it('approves a plan after the password and deletes only the data of removed resources', function () {
    $waiting = svelteConfigWaiting(svelteConfigLink($this));
    $url = "{$this->page}/revisions/{$waiting->uuid}/approve";

    $this->postJson($url, ['password' => 'wrong', 'delete_data' => ['old-db']])->assertUnprocessable()->assertJsonValidationErrors('password');
    expect($waiting->fresh()->approved_at)->toBeNull();

    $this->postJson($url, ['password' => 'password', 'delete_data' => ['old-db', 'web']])->assertOk()->assertJsonPath('toast.type', 'success');
    expect($waiting->fresh()->approved_by)->toBe($this->fx['user']->id)
        ->and($waiting->fresh()->delete_data)->toBe(['old-db']);
    Queue::assertPushed(ApplyEnvironmentConfigJob::class);

    $waiting->update(['status' => ConfigRevisionStatus::Applied]);
    $this->postJson($url, ['password' => 'password'])->assertOk()->assertJsonPath('toast.description', 'This plan does not wait for approval.');
});

it('does not let a member approve a plan', function () {
    $waiting = svelteConfigWaiting(svelteConfigLink($this));
    $this->actingAs(svelteConfigMember($this));

    $this->postJson("{$this->page}/revisions/{$waiting->uuid}/approve", ['password' => 'password'])->assertForbidden();
    expect($waiting->fresh()->approved_at)->toBeNull();
});

it('retries a failed revision and releases a stuck one', function () {
    $link = svelteConfigLink($this);
    $failed = EnvironmentConfigRevision::factory()->create(['link_id' => $link->id, 'status' => ConfigRevisionStatus::Failed, 'file_contents' => '{"version":1,"resources":{}}', 'error' => 'boom']);

    $this->postJson("{$this->page}/revisions/{$failed->uuid}/retry")->assertOk()->assertJsonPath('toast.description', 'Coolify plans the file again.');
    expect($link->revisions()->count())->toBe(2);

    $applying = EnvironmentConfigRevision::factory()->create(['link_id' => $link->id, 'status' => ConfigRevisionStatus::Applying]);
    $this->postJson("{$this->page}/revisions/{$applying->uuid}/release")->assertOk();
    expect($applying->fresh()->status)->toBe(ConfigRevisionStatus::Failed);

    $this->postJson("{$this->page}/revisions/unknown/retry")->assertNotFound();
});

it('downloads the export for a team admin', function () {
    $response = $this->get("{$this->page}/export")->assertOk()->assertDownload('coolify.json');

    expect(json_decode($response->streamedContent(), true))->toHaveKey('version');
});

it('shows the sync badge and the managed marker on the environment and project pages', function () {
    $link = svelteConfigLink($this);
    svelteConfigWaiting($link);
    $redis = StandalonePostgresql::forceCreate([
        'name' => 'cache',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'cache',
        'image' => 'postgres:17',
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id,
        'destination_type' => $this->fx['destination']->getMorphClass(),
        'config_key' => 'cache',
    ]);

    $this->get($this->base)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Project/Resources')
        ->where('environment.configStatus.state', 'waiting')
        ->where('environment.configStatus.needs_attention', true)
        ->where('environment.configUrl', $this->page)
        ->where('resources.0.uuid', $redis->uuid)
        ->where('resources.0.managed', true));

    $this->get("/project/{$this->fx['project']->uuid}")->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Project/Show')
        ->where('environments.0.config.label', 'Needs approval')
        ->where('environments.0.config.href', $this->page));

    $link->update(['suspended_at' => now()]);
    $this->get($this->base)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('environment.configStatus.state', 'paused')
        ->where('resources.0.managed', false));
});

it('shows the changes of an environment only to a member who can read the whole environment', function (string $scope, bool $allowed) {
    svelteConfigWaiting(svelteConfigLink($this));
    $application = Application::factory()->create([
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id,
        'destination_type' => $this->fx['destination']->getMorphClass(),
    ]);
    $member = User::factory()->create();
    $this->fx['team']->members()->attach($member->id, ['role' => 'member', 'access' => json_encode([
        ['scope' => $scope, 'uuid' => $scope === 'resource' ? $application->uuid : $this->fx['environment']->uuid, 'levels' => ['write']],
    ])]);
    $this->actingAs($member);
    session(['currentTeam' => $this->fx['team']]);

    $this->get($this->page)->assertStatus($allowed ? 200 : 403);
    $this->get("{$this->page}?ui=livewire")->assertStatus($allowed ? 200 : 403);
    $this->get("{$this->base}?ui=svelte")->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('environment.configStatus.state', 'waiting')
        ->where('environment.configStatus.message', $allowed ? 'Commit ccccccc removes old-db and changes 1 setting. Deploys from this push wait.' : null)
        ->where('environment.configUrl', $allowed ? $this->page : null));
})->with([
    'a grant on one resource' => ['resource', false],
    'a grant on the environment' => ['environment', true],
]);

it('shows the repository details of a managed resource only to a member who can read the whole environment', function (string $scope, bool $allowed) {
    $link = svelteConfigLink($this, ['repository' => 'https://github.com/acme/secret-infra', 'branch' => 'release-branch', 'file_path' => 'ops/coolify.json']);
    $revision = EnvironmentConfigRevision::factory()->create(['link_id' => $link->id, 'status' => ConfigRevisionStatus::Applied, 'commit_sha' => str_repeat('d', 40)]);
    $link->forceFill(['last_applied_revision_id' => $revision->id])->save();
    $placement = [
        'environment_id' => $this->fx['environment']->id,
        'destination_id' => $this->fx['destination']->id,
        'destination_type' => $this->fx['destination']->getMorphClass(),
    ];
    $application = ManagedResources::whileApplying(fn () => Application::factory()->create(['config_key' => 'web', ...$placement]));
    $member = User::factory()->create();
    $this->fx['team']->members()->attach($member->id, ['role' => 'member', 'access' => json_encode([
        ['scope' => $scope, 'uuid' => $scope === 'resource' ? $application->uuid : $this->fx['environment']->uuid, 'levels' => ['write']],
    ])]);
    $this->actingAs($member);
    session(['currentTeam' => $this->fx['team']]);
    $path = "{$this->base}/application/{$application->uuid}";

    $this->get("{$path}?ui=svelte")->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('layout.configLink', [
            'isGit' => true,
            'filePath' => $allowed ? 'ops/coolify.json' : null,
            'repository' => $allowed ? 'https://github.com/acme/secret-infra' : null,
            'branch' => $allowed ? 'release-branch' : null,
            'commit' => $allowed ? 'ddddddd' : null,
            'url' => $allowed ? $this->page : null,
        ])
        ->where('sectionProps.configFile.readonly', true)
        ->where('sectionProps.configFile.readonlyBranch', $allowed ? 'release-branch' : null));

    $livewire = $this->get("{$path}?ui=livewire")->assertOk()->assertSee('Managed by coolify.json');
    foreach (['ops/coolify.json', 'acme/secret-infra', 'release-branch', 'ddddddd'] as $detail) {
        $allowed ? $livewire->assertSee($detail) : $livewire->assertDontSee($detail);
    }

    expect($member->can('update', $application))->toBeFalse()
        ->and(Gate::inspect('update', $application)->message())->toBe($allowed
            ? 'Managed by coolify.json (ops/coolify.json on release-branch). Change the file, or ask a team admin to suspend the link.'
            : 'Managed by coolify.json. Change the file, or ask a team admin to suspend the link.');
})->with([
    'a grant on one resource' => ['resource', false],
    'a grant on the environment' => ['environment', true],
]);
