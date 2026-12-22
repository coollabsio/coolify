<?php

use App\Enums\ConfigRevisionStatus;
use App\Jobs\ApplyEnvironmentConfigJob;
use App\Jobs\PlanEnvironmentConfigJob;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Testing\TestResponse;

uses(RefreshDatabase::class);

/**
 * The actions of the Svelte "Config as code" page (EnvironmentConfigurationController) that follow a new plan.
 */
beforeEach(function () {
    Queue::fake([ApplyEnvironmentConfigJob::class, PlanEnvironmentConfigJob::class]);
    $this->fx = projectConfigFixture();
    $this->link = EnvironmentConfigLink::factory()->create([
        'environment_id' => $this->fx['environment']->id, 'mode' => 'git', 'repository' => 'acme/api', 'branch' => 'main',
    ]);
});

function svelteConfigurationAction(object $test, string $action, array $body = [], array $parameters = []): TestResponse
{
    return $test->actingAs($test->fx['user'])
        ->withSession(['currentTeam' => $test->fx['team']])
        ->postJson(route("project.environment.configuration.{$action}", [
            'project_uuid' => $test->fx['project']->uuid,
            'environment_uuid' => $test->fx['environment']->uuid,
            ...$parameters,
        ]), $body);
}

it('approves a waiting plan one time', function () {
    $revision = EnvironmentConfigRevision::factory()->create([
        'link_id' => $this->link->id, 'status' => ConfigRevisionStatus::WaitingApproval,
        'plan' => ['changes' => [['kind' => 'remove', 'key' => 'worker', 'path' => '', 'destructive' => true, 'secret' => false, 'from' => 'application', 'to' => null]], 'errors' => [], 'warnings' => []],
    ]);
    $approve = fn (array $deleteData): TestResponse => svelteConfigurationAction($this, 'approve', ['password' => 'password', 'delete_data' => $deleteData], ['revision_uuid' => $revision->uuid]);

    $approve([])->assertOk()->assertJsonPath('toast.type', 'success');
    $approve(['worker'])->assertOk()->assertJsonPath('toast.type', 'error')->assertJsonPath('toast.description', 'This plan does not wait for approval.');

    expect($revision->fresh()->status)->toBe(ConfigRevisionStatus::Planned)
        ->and($revision->fresh()->delete_data)->toBe([]);
    Queue::assertPushed(ApplyEnvironmentConfigJob::class, 1);
});

it('answers a server change with the newest revision before the change', function () {
    $body = ['destination_uuid' => $this->fx['server']->standaloneDockers()->first()->uuid];

    svelteConfigurationAction($this, 'server', $body)->assertOk()->assertJsonPath('toast.type', 'success')->assertJsonPath('latestRevision', null);

    EnvironmentConfigRevision::factory()->create(['link_id' => $this->link->id, 'status' => ConfigRevisionStatus::Applied]);
    $newest = EnvironmentConfigRevision::factory()->create(['link_id' => $this->link->id, 'status' => ConfigRevisionStatus::Applied]);

    svelteConfigurationAction($this, 'server', $body)->assertOk()->assertJsonPath('latestRevision', $newest->uuid);
    Queue::assertPushed(PlanEnvironmentConfigJob::class);
});
