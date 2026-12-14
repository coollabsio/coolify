<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

/**
 * A preview records that the branch of its pull request is in the repository of the application, and then deploys
 * the Compose file of the pull request. The record is true only for that repository.
 */
beforeEach(function () {
    config(['app.maintenance.driver' => 'file']);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => $team]);
    $this->token = $user->createToken('preview-same-repository', ['*'])->plainTextToken;
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->first();
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'git_repository' => 'https://github.com/acme/old-app',
        'git_branch' => 'main',
    ]);
    $this->preview = ApplicationPreview::create([
        'application_id' => $this->application->id,
        'pull_request_id' => 12,
        'pull_request_html_url' => 'https://github.com/acme/old-app/pull/12',
    ]);
    $this->preview->recordSameRepository(true);
});

it('stops trusting the pull request branches of previews when the repository changes', function () {
    $this->withToken($this->token)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['git_repository' => 'https://github.com/acme/new-app'])
        ->assertOk();

    expect($this->preview->fresh()->is_same_repository)->toBeFalse();
});

it('keeps trusting the pull request branches of previews when other fields change', function () {
    $this->withToken($this->token)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['name' => 'renamed'])
        ->assertOk();

    expect($this->preview->fresh()->is_same_repository)->toBeTrue();
});
