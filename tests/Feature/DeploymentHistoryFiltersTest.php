<?php

use App\Actions\Application\LoadDeploymentHistoryFilters;
use App\Enums\ApplicationDeploymentStatus;
use App\Livewire\Project\Application\Deployment\Index;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

it('moves deployment history pagination by one page per action', function () {
    $component = new Index;
    $component->deployments_count = 35;
    $component->defaultTake = 10;

    $component->nextPage();
    $component->nextPage();
    expect($component->currentPage)->toBe(3)->and($component->skip)->toBe(20)->and($component->showPrev)->toBeTrue();

    $component->previousPage();
    expect($component->currentPage)->toBe(2)->and($component->skip)->toBe(10);

    $component->nextPage();
    $component->nextPage();
    $component->nextPage();
    expect($component->currentPage)->toBe(4)->and($component->skip)->toBe(30);
});

it('filters deployment history by server', function () {
    $team = Team::factory()->create();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $firstServer = Server::factory()->create(['team_id' => $team->id, 'name' => 'Primary']);
    $secondServer = Server::factory()->create(['team_id' => $team->id, 'name' => 'Secondary']);
    $destination = StandaloneDocker::query()->where('server_id', $firstServer->id)->firstOrFail();
    $application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    foreach ([$firstServer, $secondServer] as $server) {
        ApplicationDeploymentQueue::query()->create([
            'application_id' => $application->id,
            'deployment_uuid' => "deployment-{$server->id}",
            'server_id' => $server->id,
            'server_name' => $server->name,
            'status' => ApplicationDeploymentStatus::FINISHED->value,
        ]);
    }

    ApplicationDeploymentQueue::query()->create([
        'application_id' => $application->id,
        'deployment_uuid' => 'webhook-deployment',
        'server_id' => $secondServer->id,
        'server_name' => $secondServer->name,
        'status' => ApplicationDeploymentStatus::FINISHED->value,
        'is_webhook' => true,
    ]);

    $result = $application->deployments(filters: [
        'status:finished',
        'source:manual',
        'source:webhook',
        "server:{$secondServer->id}",
    ]);

    expect($result['count'])->toBe(2)
        ->and($result['deployments']->pluck('server_id')->unique()->sole())->toBe($secondServer->id);
});

it('keeps a pull request filter from the URL when it has no deployment records yet', function () {
    $application = Application::factory()->create();

    $options = LoadDeploymentHistoryFilters::run($application, '41')['pullRequestOptions'];

    expect($options)->toContain([
        'value' => '41',
        'label' => 'Pull request #41',
    ]);
});

it('includes every configured preview in the pull request filter options', function () {
    $application = Application::factory()->create();
    foreach ([41, 72] as $pullRequestId) {
        ApplicationPreview::query()->create([
            'application_id' => $application->id,
            'pull_request_id' => $pullRequestId,
            'pull_request_html_url' => "https://github.com/example/repository/pull/{$pullRequestId}",
        ]);
    }

    expect(LoadDeploymentHistoryFilters::run($application)['pullRequestOptions'])->toBe([
        ['value' => '', 'label' => 'All deployments'],
        ['value' => '72', 'label' => 'Pull request #72'],
        ['value' => '41', 'label' => 'Pull request #41'],
    ]);
});
