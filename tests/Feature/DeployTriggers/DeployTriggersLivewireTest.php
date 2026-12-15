<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Jobs\EvaluatePush;
use App\Livewire\Project\Application\Deployment\Show;
use App\Livewire\Project\Application\DeployTriggers;
use App\Livewire\Settings\Advanced;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\ApplicationSetting;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use App\Services\DeployTriggers\ClosedPullRequests;
use App\Services\DeployTriggers\TriggerFingerprint;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\RateLimiter;
use Livewire\Features\SupportTesting\Testable;
use Livewire\Livewire;
use Tests\TestCase;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    $this->fixture = deployTriggerFixture();
    $this->application = deployTriggerApplication($this->fixture, ['base_directory' => '/apps/web', 'name' => 'web']);
    $this->actingAs($this->fixture['user']);
    session(['currentTeam' => $this->fixture['team']]);
});

function actAsMemberOf(array $fixture, string $role): User
{
    $user = User::factory()->create();
    $fixture['team']->members()->attach($user->id, ['role' => $role]);
    test()->actingAs($user);
    session(['currentTeam' => $fixture['team']]);

    return $user;
}

it('chooses which pushes deploy', function (string $mode, bool $smart) {
    $this->application->update(['watch_paths' => 'apps/web/**']);

    Livewire::test(DeployTriggers::class, ['application' => $this->application])
        ->set('triggerMode', $mode)
        ->call('setTriggerMode')
        ->assertHasNoErrors()
        ->assertSet('triggerMode', $mode);

    expect($this->application->settings->refresh()->is_smart_triggers_enabled)->toBe($smart)
        ->and($this->application->refresh()->watch_paths)->toBeNull();
})->with([
    'every push' => ['all', false],
    'smart' => ['smart', true],
]);

it('keeps the watch paths when the trigger mode cannot be saved', function () {
    $this->application->update(['watch_paths' => 'apps/web/**']);
    ApplicationSetting::saving(fn () => throw new RuntimeException('Database unavailable'));

    Livewire::test(DeployTriggers::class, ['application' => $this->application])
        ->set('triggerMode', 'all')
        ->call('setTriggerMode')
        ->assertSet('triggerMode', 'watch_paths');

    expect($this->application->refresh()->watch_paths)->toBe('apps/web/**')
        ->and($this->application->settings->refresh()->is_smart_triggers_enabled)->toBeTrue();
});

it('keeps the current mode until watch paths are saved', function () {
    Livewire::test(DeployTriggers::class, ['application' => $this->application])
        ->set('triggerMode', 'watch_paths')
        ->call('setTriggerMode')
        ->assertHasNoErrors();

    expect($this->application->refresh()->watch_paths)->toBeNull()
        ->and($this->application->settings->refresh()->is_smart_triggers_enabled)->toBeTrue();
});

it('saves watch paths', function () {
    Livewire::test(DeployTriggers::class, ['application' => $this->application])
        ->set('triggerMode', 'watch_paths')
        ->call('setTriggerMode')
        ->set('watchPaths', "/apps/web/**\n!apps/web/test/**")
        ->call('saveWatchPaths')
        ->assertHasNoErrors();

    expect($this->application->refresh()->watch_paths)->toBe("apps/web/**\n!apps/web/test/**");
});

it('goes back to the previous mode when the watch paths are emptied', function () {
    $this->application->update(['watch_paths' => 'apps/web/**']);
    $this->application->settings->update(['is_smart_triggers_enabled' => false]);

    Livewire::test(DeployTriggers::class, ['application' => $this->application->refresh()])
        ->set('watchPaths', '')
        ->call('saveWatchPaths')
        ->assertSet('triggerMode', 'all');

    expect($this->application->refresh()->watch_paths)->toBeNull();
});

it('restores the cleared watch paths when switching back', function () {
    $this->application->update(['watch_paths' => 'apps/web/**']);

    Livewire::test(DeployTriggers::class, ['application' => $this->application->refresh()])
        ->set('triggerMode', 'smart')
        ->call('setTriggerMode')
        ->set('triggerMode', 'watch_paths')
        ->call('setTriggerMode')
        ->assertSet('triggerMode', 'watch_paths');

    expect($this->application->refresh()->watch_paths)->toBe('apps/web/**');
});

it('rejects an unknown mode', function () {
    Livewire::test(DeployTriggers::class, ['application' => $this->application])
        ->set('triggerMode', 'sometimes')
        ->call('setTriggerMode')
        ->assertSet('triggerMode', 'smart');

    expect($this->application->settings->refresh()->is_smart_triggers_enabled)->toBeTrue();
});

it('does not let a read-only member change which pushes deploy', function () {
    $this->application->update(['watch_paths' => 'apps/web/**']);
    actAsMemberOf($this->fixture, 'member');

    Livewire::test(DeployTriggers::class, ['application' => $this->application->refresh()])
        ->set('triggerMode', 'all')
        ->call('setTriggerMode')
        ->assertSet('triggerMode', 'watch_paths')
        ->set('watchPaths', 'src/**')
        ->call('saveWatchPaths');

    expect($this->application->refresh()->watch_paths)->toBe('apps/web/**')
        ->and($this->application->settings->refresh()->is_smart_triggers_enabled)->toBeTrue();
});

it('acts on the application team after the session switches teams', function () {
    $component = Livewire::test(DeployTriggers::class, ['application' => $this->application]);
    $otherTeam = Team::factory()->create();
    $otherTeam->members()->attach($this->fixture['user']->id, ['role' => 'owner']);
    session(['currentTeam' => $otherTeam]);

    $component->set('triggerMode', 'all')->call('setTriggerMode');
    $component->set('triggerMode', 'watch_paths')->call('setTriggerMode')->set('watchPaths', 'src/**')->call('saveWatchPaths');

    expect($this->application->settings->refresh()->is_smart_triggers_enabled)->toBeFalse()
        ->and($this->application->refresh()->watch_paths)->toBe('src/**');
});

it('offers smart deploy triggers only when the instance allows them', function () {
    InstanceSettings::get()->update(['is_smart_triggers_enabled' => false]);
    $this->application->settings->update(['is_smart_triggers_enabled' => false]);

    Livewire::test(DeployTriggers::class, ['application' => $this->application->refresh()])
        ->set('triggerMode', 'smart')
        ->call('setTriggerMode')
        ->assertSet('triggerMode', 'all');

    expect($this->application->settings->refresh()->is_smart_triggers_enabled)->toBeFalse();
});

it('dispatches one dry run and rate limits evaluate now', function () {
    RateLimiter::clear('evaluate-now:'.$this->application->uuid);
    $this->application->forceFill(['trigger_base_commit' => str_repeat('d', 40)])->save();
    $component = Livewire::test(DeployTriggers::class, ['application' => $this->application]);

    foreach (range(1, 4) as $attempt) {
        $component->call('evaluateNow');
    }

    $component->assertDispatched('error');
    Queue::assertPushed(EvaluatePush::class, 1);
    Queue::assertPushed(EvaluatePush::class, fn (EvaluatePush $job) => $job->dryRun
        && $job->context->after === str_repeat('d', 40)
        && $job->context->ref === 'refs/heads/main'
        && $job->context->teamId === $this->fixture['team']->id
        && $job->applicationIds === [$this->application->id]);
});

it('asks for a first deployment before evaluating', function () {
    Livewire::test(DeployTriggers::class, ['application' => $this->application])
        ->call('evaluateNow')
        ->assertDispatched('error');

    Queue::assertNotPushed(EvaluatePush::class);
});

function skippedRow(Application $application): ApplicationDeploymentQueue
{
    return ApplicationDeploymentQueue::create([
        'application_id' => $application->id, 'deployment_uuid' => 'skipped-'.$application->id, 'pull_request_id' => 0,
        'status' => ApplicationDeploymentStatus::SKIPPED->value, 'commit' => str_repeat('b', 40), 'skipped_count' => 3,
        'first_skipped_commit' => str_repeat('a', 40), 'server_id' => $application->destination->server->id,
        'trigger_reason' => ['reason_code' => 'no_match', 'reason' => 'None of the 2 changed files affect this application.', 'matches' => []],
    ]);
}

function showTriggerDeployment(TestCase $test, ApplicationDeploymentQueue $row): Testable
{
    return Livewire::test(Show::class, [
        'project_uuid' => $test->fixture['environment']->project->uuid,
        'environment_uuid' => $test->fixture['environment']->uuid,
        'application_uuid' => $test->application->uuid,
        'deployment_uuid' => $row->deployment_uuid,
    ]);
}

it('deploys a skipped push anyway', function () {
    $row = skippedRow($this->application);

    showTriggerDeployment($this, $row)->call('deploySkippedPush');

    expect(ApplicationDeploymentQueue::query()->where('application_id', $this->application->id)->where('status', '!=', 'skipped')->sole()->commit)->toBe(str_repeat('b', 40));
});

it('does not deploy anyway a row that is not skipped', function () {
    $row = skippedRow($this->application);
    $row->update(['status' => ApplicationDeploymentStatus::FINISHED->value]);

    showTriggerDeployment($this, $row)->call('deploySkippedPush');

    expect(ApplicationDeploymentQueue::query()->count())->toBe(1);
});

it('does not deploy anyway a preview that was skipped for another reason', function () {
    $row = skippedRow($this->application);
    $row->update(['pull_request_id' => 7, 'trigger_reason' => null, 'commit_message' => 'Skipped the preview deployment: the pull request comes from a fork and public PR deployments are disabled.']);

    showTriggerDeployment($this, $row)->call('deploySkippedPush')->assertDispatched('error');

    expect(ApplicationDeploymentQueue::query()->count())->toBe(1)
        ->and(ApplicationPreview::query()->count())->toBe(0);
});

it('lets instance admins turn smart triggers off for the instance', function () {
    InstanceSettings::get()->update(['is_api_enabled' => false]);
    $rootTeam = Team::find(0) ?? Team::forceCreate(['id' => 0, 'name' => 'Root', 'personal_team' => false]);
    $rootTeam->members()->syncWithoutDetaching([$this->fixture['user']->id => ['role' => 'owner']]);
    session(['currentTeam' => $rootTeam]);

    Livewire::test(Advanced::class)->set('is_smart_triggers_enabled', false)->call('instantSave');

    expect(InstanceSettings::get()->is_smart_triggers_enabled)->toBeFalse();
});

it('creates the preview when a skipped pull request push is deployed anyway', function () {
    $row = skippedRow($this->application);
    $row->update(['pull_request_id' => 7, 'git_type' => 'github', 'trigger_reason' => [
        'reason_code' => 'no_match', 'reason' => 'No match.', 'matches' => [], 'pull_request_html_url' => 'https://github.com/acme/mono/pull/7',
    ]]);

    showTriggerDeployment($this, $row)->call('deploySkippedPush');

    $deployment = ApplicationDeploymentQueue::query()->where('application_id', $this->application->id)->where('status', '!=', 'skipped')->sole();
    expect($deployment->pull_request_id)->toBe(7)
        ->and($deployment->git_type)->toBe('github')
        ->and(ApplicationPreview::query()->where('application_id', $this->application->id)->where('pull_request_id', 7)->sole()->pull_request_html_url)->toBe('https://github.com/acme/mono/pull/7');
});

it('does not let a read-only member deploy a skipped push or evaluate', function () {
    $row = skippedRow($this->application);
    $this->application->forceFill(['trigger_base_commit' => str_repeat('d', 40)])->save();
    actAsMemberOf($this->fixture, 'member');

    showTriggerDeployment($this, $row)->call('deploySkippedPush');
    Livewire::test(DeployTriggers::class, ['application' => $this->application])->call('evaluateNow');

    expect(ApplicationDeploymentQueue::query()->count())->toBe(1);
    Queue::assertNotPushed(EvaluatePush::class);
});

it('does not deploy anyway a skipped push that a newer deployment follows', function () {
    $row = skippedRow($this->application);
    ApplicationDeploymentQueue::create(['application_id' => $this->application->id, 'deployment_uuid' => 'newer', 'pull_request_id' => 0,
        'status' => ApplicationDeploymentStatus::FINISHED->value, 'commit' => str_repeat('e', 40)]);

    showTriggerDeployment($this, $row)->call('deploySkippedPush')->assertDispatched('error');

    expect(ApplicationDeploymentQueue::query()->count())->toBe(2);
});

it('rejects deploy anyway when a push changes the skipped row after it was read', function (string $change) {
    $row = skippedRow($this->application);
    $read = ApplicationDeploymentQueue::query()->findOrFail($row->id);
    if ($change === 'folded') {
        $row->update(['commit' => str_repeat('c', 40), 'skipped_count' => 4]);
    } else {
        ApplicationDeploymentQueue::create(['application_id' => $this->application->id, 'deployment_uuid' => 'newer', 'pull_request_id' => 0,
            'status' => ApplicationDeploymentStatus::QUEUED->value, 'commit' => str_repeat('c', 40)]);
    }

    $result = queue_application_deployment(application: $this->application, deployment_uuid: 'anyway', commit: $read->commit, replaces_skipped: $read);

    expect($result['status'])->toBe('stale')
        ->and(ApplicationDeploymentQueue::query()->where('deployment_uuid', 'anyway')->exists())->toBeFalse();
})->with(['folded', 'newer row']);

it('reports a skipped push as finished', function () {
    showTriggerDeployment($this, skippedRow($this->application))->call('polling')->assertDispatched('deploymentFinished');
});

it('evaluates now only when smart deploy triggers decide the pushes', function (string $case, bool $evaluated) {
    RateLimiter::clear('evaluate-now:'.$this->application->uuid);
    $this->application->forceFill(['trigger_base_commit' => str_repeat('d', 40)])->save();
    match ($case) {
        'not narrowable' => $this->application->update(['base_directory' => '/']),
        'watch paths' => $this->application->update(['watch_paths' => 'apps/web/**']),
        'instance off' => InstanceSettings::get()->update(['is_smart_triggers_enabled' => false]),
        'application off' => $this->application->settings->update(['is_smart_triggers_enabled' => false]),
        default => null,
    };

    $component = Livewire::test(DeployTriggers::class, ['application' => $this->application->refresh()])->call('evaluateNow');

    if ($evaluated) {
        Queue::assertPushed(EvaluatePush::class, 1);
    } else {
        $component->assertDispatched('error');
        Queue::assertNotPushed(EvaluatePush::class);
    }
})->with([
    ['narrowable', true],
    ['not narrowable', false],
    ['watch paths', false],
    ['instance off', false],
    ['application off', false],
]);

it('does not deploy anyway a skipped push of a pull request that closed', function () {
    $row = skippedRow($this->application);
    $row->update(['pull_request_id' => 7, 'git_type' => 'github', 'trigger_reason' => [
        'reason_code' => 'no_match', 'reason' => 'No match.', 'matches' => [], 'pull_request_html_url' => 'https://github.com/acme/mono/pull/7',
    ]]);
    ClosedPullRequests::markClosed($this->application, 7);
    // The closed marker expires, the closure must outlive it.
    Cache::flush();

    showTriggerDeployment($this, $row)->call('deploySkippedPush')->assertDispatched('error');

    expect(ApplicationPreview::query()->where('application_id', $this->application->id)->exists())->toBeFalse()
        ->and(ApplicationDeploymentQueue::query()->where('application_id', $this->application->id)->count())->toBe(1);
});

it('stops showing the evaluated trigger paths when the configuration changes', function () {
    $this->application->forceFill(['trigger_set' => [
        'display' => ['apps/web/**'], 'evaluated_commit' => str_repeat('a', 40), 'last_error' => null,
        'config_fingerprint' => TriggerFingerprint::for($this->application->refresh()),
    ]])->save();
    $component = Livewire::test(DeployTriggers::class, ['application' => $this->application->refresh()]);
    expect($component->instance()->triggerSummary['state'])->toBe('evaluated');

    $this->application->update(['base_directory' => '/apps/api']);
    $component->dispatch('configurationChanged');

    expect($component->instance()->triggerSummary['state'])->toBe('stale');
});
