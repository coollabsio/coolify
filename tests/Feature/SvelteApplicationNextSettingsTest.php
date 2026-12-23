<?php

use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia;

/*
 * The application settings of the Svelte UI that came with next: the Scaling page (replicas, load balancer, servers),
 * the Recommendations and the new fields of General, and the fork approval and preview variable settings of Preview
 * deployments. The endpoints are the Sections\*Section routes; Livewire uses the same actions.
 */

uses(RefreshDatabase::class);

const SVELTE_NEXT_PENDING_COMMIT = 'abcdef1234567890abcdef1234567890abcdef12';

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['id' => 0, 'is_dns_validation_enabled' => false]));
    config()->set('app.maintenance.store', 'array');
    config()->set('ui.stack', 'svelte');
    Server::flushIdentityMap();
    Queue::fake([ApplicationDeploymentJob::class]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->owner->teams()->attach($this->team, ['role' => 'owner']);
    $this->member = User::factory()->create();
    $this->member->teams()->attach($this->team, ['role' => 'member']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $destination = $server->standaloneDockers()->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = $project->environments()->firstOrFail();
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'build_pack' => 'dockerfile',
    ])->fresh();
    $this->path = "/project/{$project->uuid}/environment/{$environment->uuid}/application/{$this->application->uuid}";

    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);
});

function svelteNextScalingPayload(array $overrides = []): array
{
    return [
        'replicas' => 3,
        'loadBalancerStrategy' => 'round_robin',
        'isStickySessionEnabled' => false,
        'stickySessionCookieName' => 'coolify_replica',
        'stickySessionMaxAge' => '',
        ...$overrides,
    ];
}

it('renders the Scaling page with the replicas form and the servers', function () {
    $this->get("{$this->path}/scaling")->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->component('Resource/Configuration')
        ->where('section.component', 'Scaling')
        ->where('sectionProps.scaling.form.replicas', 1)
        ->where('sectionProps.scaling.unavailableReason', null)
        ->where('sectionProps.servers.isApplication', true)
        ->where('sectionProps.servers.additionalServersUnavailableReason', null));
});

it('saves the replicas and the load balancer for an owner', function () {
    $this->postJson("{$this->path}/scaling", svelteNextScalingPayload([
        'loadBalancerStrategy' => 'least_connections',
        'isStickySessionEnabled' => true,
        'stickySessionCookieName' => 'my_cookie',
        'stickySessionMaxAge' => '3600',
    ]))->assertOk()->assertJsonPath('toasts.0.title', 'Scaling updated.');

    $application = $this->application->fresh();
    expect($application->replicas)->toBe(3)
        ->and($application->load_balancer_strategy->value)->toBe('least_connections')
        ->and($application->is_sticky_session_enabled)->toBeTrue()
        ->and($application->sticky_session_cookie_name)->toBe('my_cookie')
        ->and($application->sticky_session_max_age)->toBe(3600);
});

it('keeps the stored cookie name when sticky sessions are not used', function () {
    $this->application->update(['sticky_session_cookie_name' => 'app_replica']);

    $this->postJson("{$this->path}/scaling", svelteNextScalingPayload(['stickySessionCookieName' => 'Bad Name']))->assertOk();

    expect($this->application->fresh()->replicas)->toBe(3)
        ->and($this->application->fresh()->sticky_session_cookie_name)->toBe('app_replica');
});

it('rejects an invalid cookie name when sticky sessions are used', function () {
    $this->postJson("{$this->path}/scaling", svelteNextScalingPayload(['isStickySessionEnabled' => true, 'stickySessionCookieName' => 'Bad Name']))
        ->assertStatus(422)
        ->assertJsonPath('errors.stickySessionCookieName.0', 'Use lowercase letters, digits, - and _, and start with a letter.');

    expect($this->application->fresh()->replicas)->toBe(1);
});

it('does not save replicas when the application needs one container', function () {
    $this->application->update(['ports_mappings' => '8080:80']);

    $this->postJson("{$this->path}/scaling", svelteNextScalingPayload())
        ->assertOk()
        ->assertJsonPath('toasts.0.type', 'error')
        ->assertJsonPath('toasts.0.title', 'Failed to save replicas.');

    expect($this->application->fresh()->replicas)->toBe(1);
});

it('forbids a member to change the scaling', function () {
    $this->actingAs($this->member);

    $this->postJson("{$this->path}/scaling", svelteNextScalingPayload())->assertForbidden();

    expect($this->application->fresh()->replicas)->toBe(1);
});

it('redirects the old servers page of an application to the Scaling page', function () {
    $this->get("{$this->path}/servers")->assertRedirect("{$this->path}/scaling");
});

it('saves the custom Docker build options and the IP allowlist from General', function () {
    $form = $this->get($this->path)->assertOk()->viewData('page')['props']['sectionProps']['form'];

    $this->postJson("{$this->path}/general", ['form' => [
        ...$form,
        'customDockerBuildOptions' => '--add-host example.test:127.0.0.1',
        'ipAllowlist' => '203.0.113.5, 10.0.0.0/8',
    ]])->assertOk();

    $application = $this->application->fresh();
    expect($application->custom_docker_build_options)->toBe('--add-host example.test:127.0.0.1')
        ->and($application->ip_allowlist)->toBe('203.0.113.5,10.0.0.0/8');
});

it('rejects an invalid IP allowlist from General', function () {
    $form = $this->get($this->path)->assertOk()->viewData('page')['props']['sectionProps']['form'];

    $this->postJson("{$this->path}/general", ['form' => [...$form, 'ipAllowlist' => 'not-an-ip']])
        ->assertOk()
        ->assertJsonPath('toasts.0.type', 'error')
        ->assertJsonPath('toasts.0.description', 'The following entries are not valid IP addresses or CIDR ranges: not-an-ip');

    expect($this->application->fresh()->ip_allowlist)->toBeNull();
});

it('lists, applies, dismisses, and restores the recommendations of an application', function () {
    $this->application->settings->update(['use_build_secrets' => false]);
    EnvironmentVariable::create([
        'key' => 'API_TOKEN', 'value' => 'secret', 'is_buildtime' => true, 'is_runtime' => true,
        'resourceable_type' => Application::class, 'resourceable_id' => $this->application->id,
    ]);

    $this->get($this->path)->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('sectionProps.recommendations.open.0.value', 'use-build-secrets')
        ->where('sectionProps.recommendations.dismissed', []));

    $this->postJson("{$this->path}/general/recommendations/dismiss", ['recommendation' => 'use-build-secrets'])->assertOk();
    expect($this->application->fresh()->settings->dismissed_recommendations)->toBe(['use-build-secrets']);

    $this->postJson("{$this->path}/general/recommendations/restore", ['recommendation' => 'use-build-secrets'])->assertOk();
    expect($this->application->fresh()->settings->dismissed_recommendations)->toBe([]);

    $this->postJson("{$this->path}/general/recommendations/apply", ['recommendation' => 'use-build-secrets'])
        ->assertOk()
        ->assertJsonPath('toasts.0.description', 'Settings saved. Redeploy the application to apply them.');
    expect((bool) $this->application->fresh()->settings->use_build_secrets)->toBeTrue();
});

it('forbids a member to apply a recommendation and rejects an unknown one', function () {
    $this->application->settings->update(['use_build_secrets' => false]);

    $this->postJson("{$this->path}/general/recommendations/apply", ['recommendation' => 'unknown'])->assertStatus(422);

    $this->actingAs($this->member);
    $this->postJson("{$this->path}/general/recommendations/apply", ['recommendation' => 'use-build-secrets'])->assertForbidden();

    expect((bool) $this->application->fresh()->settings->use_build_secrets)->toBeFalse();
});

it('saves the preview variable setting and the fork approval setting separately', function () {
    $this->application->settings->update(['is_pr_deployments_public_approval_required' => true]);

    $this->postJson("{$this->path}/preview-deployments/settings", [
        'isPreviewDeploymentsEnabled' => true,
        'isPrDeploymentsPublicEnabled' => true,
        'useProductionValuesInPreviews' => false,
    ])->assertOk();
    $settings = $this->application->fresh()->settings;
    expect((bool) $settings->use_production_values_in_previews)->toBeFalse()
        ->and((bool) $settings->is_pr_deployments_public_approval_required)->toBeTrue();

    $this->postJson("{$this->path}/preview-deployments/fork-approval", ['isPrDeploymentsPublicApprovalRequired' => false])->assertOk();
    expect((bool) $this->application->fresh()->settings->is_pr_deployments_public_approval_required)->toBeFalse();
});

it('lets an admin approve the waiting commit of a fork pull request and deploys it', function () {
    $this->application->settings->update(['is_preview_deployments_enabled' => true, 'is_pr_deployments_public_enabled' => true]);
    $preview = ApplicationPreview::create(['application_id' => $this->application->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://github.com/acme/app/pull/7']);
    $preview->forceFill(['is_fork_pull_request' => true, 'pending_approval_commit' => SVELTE_NEXT_PENDING_COMMIT])->save();

    $this->get("{$this->path}/preview-deployments")->assertOk()->assertInertia(fn (AssertableInertia $page) => $page
        ->where('sectionProps.previews.0.approval.state', 'waiting')
        ->where('sectionProps.previews.0.approval.canApprove', true));

    $this->actingAs($this->member);
    $this->postJson("{$this->path}/preview-deployments/approve", ['previewId' => $preview->id, 'commit' => SVELTE_NEXT_PENDING_COMMIT])->assertForbidden();
    expect($preview->fresh()->approved_commit)->toBeNull();

    $this->actingAs($this->owner);
    $this->postJson("{$this->path}/preview-deployments/approve", ['previewId' => $preview->id, 'commit' => '1111111111111111111111111111111111111111'])
        ->assertOk()
        ->assertJsonPath('toast.description', 'The pull request changed. Review the new commit and approve it again.');
    expect($preview->fresh()->approved_commit)->toBeNull();

    $response = $this->postJson("{$this->path}/preview-deployments/approve", ['previewId' => $preview->id, 'commit' => SVELTE_NEXT_PENDING_COMMIT])->assertOk();

    expect($response->json('redirect'))->toContain("{$this->path}/deployment/")
        ->and($preview->fresh()->approved_commit)->toBe(SVELTE_NEXT_PENDING_COMMIT)
        ->and(ApplicationDeploymentQueue::query()->where('pull_request_id', 7)->where('commit', SVELTE_NEXT_PENDING_COMMIT)->exists())->toBeTrue();
});
