<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();

    $this->user = User::factory()->create();
    $this->team = Team::factory()->create();
    $this->user->teams()->attach($this->team, ['role' => 'owner']);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $this->destination = $this->server->standaloneDockers()->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->production = Environment::factory()->create(['project_id' => $this->project->id]);
    $this->staging = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->application = Application::factory()->create([
        'git_repository' => 'https://github.com/acme/app',
        'git_branch' => 'main',
        'environment_id' => $this->production->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ])->refresh();

    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);
});

test('a cloned application gets its own manual webhook secrets', function (string $provider) {
    $column = "manual_webhook_secret_{$provider}";

    $clone = clone_application($this->application, $this->destination, [
        'environment_id' => $this->staging->id,
    ])->refresh();

    expect($clone->{$column})->toBeString()
        ->and(strlen($clone->{$column}))->toBe(40)
        ->and($clone->{$column})->not->toBe($this->application->{$column})
        ->and($this->application->fresh()->{$column})->toBe($this->application->{$column});
})->with(['github', 'gitlab', 'bitbucket', 'gitea']);

test('a push signed with the secret of a clone does not deploy the source application', function () {
    $clone = clone_application($this->application, $this->destination, [
        'environment_id' => $this->staging->id,
    ])->refresh();

    $payload = json_encode([
        'ref' => 'refs/heads/main',
        'repository' => ['full_name' => 'acme/app'],
        'after' => 'abc1234',
        'commits' => [],
    ]);

    $this->call('POST', '/webhooks/source/github/events/manual', [], [], [], [
        'CONTENT_TYPE' => 'application/json',
        'HTTP_X-GitHub-Event' => 'push',
        'HTTP_X-Hub-Signature-256' => 'sha256='.hash_hmac('sha256', $payload, $clone->manual_webhook_secret_github),
    ], $payload)->assertOk();

    expect(ApplicationDeploymentQueue::query()->where('application_id', $clone->id)->exists())->toBeTrue()
        ->and(ApplicationDeploymentQueue::query()->where('application_id', $this->application->id)->exists())->toBeFalse();
});
