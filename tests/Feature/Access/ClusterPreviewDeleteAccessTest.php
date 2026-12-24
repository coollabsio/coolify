<?php

use App\Enums\NodeWorkloadSourceType;
use App\Jobs\DeleteNodeWorkloadJob;
use App\Livewire\Project\ClusterApplication\Previews;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Once;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    config()->set('app.maintenance.store', 'array');
    config()->set('cache.default', 'array');
    InstanceSettings::query()->delete();
    $settings = new InstanceSettings;
    $settings->id = 0;
    $settings->save();
    Once::flush();

    $this->team = Team::factory()->create();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->application = NodeWorkload::factory()->create([
        'team_id' => $this->team->id,
        'project_id' => $this->project->id,
        'environment_id' => $environment->id,
        'source_type' => NodeWorkloadSourceType::RAILPACK,
        'git_repository' => 'https://github.com/coollabsio/coolify',
    ]);
    $this->preview = NodeWorkload::factory()->previewOf($this->application, 7)->create();
});

function clusterPreviewMember(Team $team, Project $project, array $levels): User
{
    $member = User::factory()->create();
    $team->members()->attach($member->id, ['role' => 'member', 'access' => json_encode([['scope' => 'project', 'uuid' => $project->uuid, 'levels' => $levels]])]);

    return $member;
}

test('deleting a cluster preview needs the delete level, like a v4 preview', function (array $levels, bool $deletes) {
    $member = clusterPreviewMember($this->team, $this->project, $levels);

    Livewire::actingAs($member)
        ->test(Previews::class, ['workload' => $this->application])
        ->call('delete', $this->preview->uuid);

    $deletes
        ? Queue::assertPushed(DeleteNodeWorkloadJob::class, fn (DeleteNodeWorkloadJob $job): bool => $job->workloadId === $this->preview->id)
        : Queue::assertNotPushed(DeleteNodeWorkloadJob::class);
})->with([
    'delete only' => [['delete'], true],
    'write and deploy' => [['write', 'deploy'], false],
]);
