<?php

use App\Livewire\Project\Application\General;
use App\Livewire\Project\Application\Source;
use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

const GIT_URL_WITH_TOKEN = 'https://deploy:glpat-repository-token@git.example.com/acme/app.git';

beforeEach(function () {
    Server::flushIdentityMap();
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->owner = User::factory()->create();
    $this->member = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);
    $this->team->members()->attach($this->member, ['role' => 'member']);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->application = Application::factory()->create([
        'environment_id' => $project->environments()->firstOrFail()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'git_repository' => GIT_URL_WITH_TOKEN,
        'static_image' => 'nginx:alpine',
    ]);
});

function gitUrlCredentialToken(User $user, Team $team, array $abilities): string
{
    return $user->createToken('git-url', $abilities, null, $team->id)->plainTextToken;
}

it('hides the credentials of the repository URL from read tokens', function (string $path) {
    $path = str_replace('{uuid}', $this->application->uuid, $path);

    $body = $this->withToken(gitUrlCredentialToken($this->member, $this->team, ['read']))->getJson($path)->assertOk()->getContent();

    expect($body)->not->toContain('glpat-repository-token')
        ->toContain('git.example.com\/acme\/app.git');
})->with(['/api/v1/applications/{uuid}', '/api/v1/applications', '/api/v1/resources']);

it('returns the full repository URL to tokens that read sensitive data', function () {
    $this->withToken(gitUrlCredentialToken($this->owner, $this->team, ['read', 'read:sensitive']))
        ->getJson("/api/v1/applications/{$this->application->uuid}")
        ->assertOk()
        ->assertJsonPath('git_repository', GIT_URL_WITH_TOKEN);
});

it('hides the credentials of the repository URL from a read-only member in the UI', function (string $component) {
    $this->actingAs($this->member);
    session(['currentTeam' => $this->team]);

    $livewire = Livewire::test($component, ['application' => $this->application->fresh()]);

    expect(json_encode($livewire->snapshot).$livewire->html())->not->toContain('glpat-repository-token');
})->with(['general' => [General::class], 'source' => [Source::class]]);

it('shows the full repository URL to an owner in the UI', function () {
    $this->actingAs($this->owner);
    session(['currentTeam' => $this->team]);

    expect(Livewire::test(General::class, ['application' => $this->application->fresh()])->get('gitRepository'))->toBe(GIT_URL_WITH_TOKEN);
});

it('keeps the credentials when a token sends back the repository URL that it read', function () {
    $token = gitUrlCredentialToken($this->owner, $this->team, ['read', 'write']);
    $repository = $this->withToken($token)->getJson("/api/v1/applications/{$this->application->uuid}")->json('git_repository');

    $this->withToken($token)->patchJson("/api/v1/applications/{$this->application->uuid}", ['git_repository' => $repository])->assertOk();

    expect($this->application->fresh()->git_repository)->toBe(GIT_URL_WITH_TOKEN);
});

it('removes the credentials when a token that reads them sends the repository URL without them', function () {
    $token = gitUrlCredentialToken($this->owner, $this->team, ['read', 'read:sensitive', 'write']);

    $this->withToken($token)->patchJson("/api/v1/applications/{$this->application->uuid}", ['git_repository' => 'https://git.example.com/acme/app.git'])->assertOk();

    expect($this->application->fresh()->git_repository)->toBe('https://git.example.com/acme/app.git');
});
