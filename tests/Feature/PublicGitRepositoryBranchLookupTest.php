<?php

use App\Livewire\Project\New\PublicGitRepository;
use App\Models\Application;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Rules\SafeWebhookUrl;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));
    Team::unguarded(fn () => Team::query()->firstOrCreate(['id' => 0], ['name' => 'Root Team', 'personal_team' => false]));
    GithubApp::unguarded(fn () => GithubApp::create([
        'id' => 0,
        'name' => 'Public GitHub',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'is_public' => true,
        'team_id' => 0,
    ]));

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);

    $this->actingAs($user);
    session(['currentTeam' => $team]);

    Http::preventStrayRequests();
    SafeWebhookUrl::resolveHostsUsing(fn (): array => ['140.82.121.6']);
});

afterEach(function () {
    SafeWebhookUrl::resolveHostsUsing(null);
});

/**
 * Answers the GitHub branch lookups with the status that the callback returns for the branch name.
 *
 * @return ArrayObject<int, string> The branch names that were looked up
 */
function fakeGithubBranchLookups(Closure $status): ArrayObject
{
    $lookedUpBranches = new ArrayObject;

    Http::fake(['api.github.com/*' => function (Request $request) use ($status, $lookedUpBranches) {
        $branch = urldecode(str($request->url())->after('/branches/')->value());
        $lookedUpBranches[] = $branch;
        $code = $status($branch);

        return Http::response($code === 200 ? ['name' => $branch] : ['message' => 'failed'], $code, [
            'X-RateLimit-Remaining' => $code === 403 ? '0' : '50',
            'X-RateLimit-Reset' => (string) now()->addHour()->timestamp,
        ]);
    }]);

    return $lookedUpBranches;
}

test('splits the tree path of a GitHub URL into the branch and the base directory', function () {
    $lookedUpBranches = fakeGithubBranchLookups(fn (string $branch) => $branch === 'feature/x' ? 200 : 404);

    Livewire::test(PublicGitRepository::class, ['type' => 'public'])
        ->set('repository_url', 'https://github.com/owner/repo/tree/feature/x/apps/web')
        ->call('loadBranch')
        ->assertSet('branchFound', true)
        ->assertSet('git_branch', 'feature/x')
        ->assertSet('base_directory', '/apps/web');

    expect($lookedUpBranches->getArrayCopy())->toBe(['feature/x/apps/web', 'feature/x/apps', 'feature/x']);
});

test('finds the branch when the base directory is nine levels deep', function () {
    $lookedUpBranches = fakeGithubBranchLookups(fn (string $branch) => $branch === 'main' ? 200 : 404);

    Livewire::test(PublicGitRepository::class, ['type' => 'public'])
        ->set('repository_url', 'https://github.com/owner/repo/tree/main/1/2/3/4/5/6/7/8/9')
        ->call('loadBranch')
        ->assertSet('git_branch', 'main')
        ->assertSet('base_directory', '/1/2/3/4/5/6/7/8/9');

    expect($lookedUpBranches)->toHaveCount(10);
});

test('limits the GitHub branch lookups for one repository URL', function () {
    $lookedUpBranches = fakeGithubBranchLookups(fn () => 404);

    Livewire::test(PublicGitRepository::class, ['type' => 'public'])
        ->set('repository_url', 'https://github.com/owner/repo/tree/'.str_repeat('a/', 2000).'a')
        ->call('loadBranch');

    expect($lookedUpBranches)->toHaveCount(10);
});

test('stops the GitHub branch lookups when the failure is not a missing branch', function (int $status) {
    $lookedUpBranches = fakeGithubBranchLookups(fn () => $status);

    Livewire::test(PublicGitRepository::class, ['type' => 'public'])
        ->set('repository_url', 'https://github.com/owner/repo/tree/feature/x/apps/web')
        ->call('loadBranch');

    expect($lookedUpBranches->getArrayCopy())->toBe(['feature/x/apps/web']);
})->with([
    'rate limit' => 403,
    'secondary rate limit' => 429,
]);

test('creates an application from a git protocol URL of another Git host', function () {
    Queue::fake();
    $team = currentTeam();
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::factory()->create(['server_id' => $server->id, 'name' => 'dest-git', 'network' => 'coolify-git']);
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    $component = Livewire::test(PublicGitRepository::class, ['type' => 'public'])
        ->set('parameters', ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid])
        ->set('query', ['destination' => $destination->uuid])
        ->set('repository_url', 'git://git.example.com/acme/shop.git')
        ->call('loadBranch')
        ->assertSet('branchFound', true)
        ->assertSet('git_repository', 'git://git.example.com/acme/shop.git')
        ->assertSet('git_source', 'other')
        ->call('submit');

    $application = Application::query()->sole();

    expect($application->git_repository)->toBe('git://git.example.com/acme/shop.git')
        ->and($application->git_branch)->toBe('main')
        ->and($application->environment_id)->toBe($environment->id);

    $component->assertRedirect(route('project.application.configuration', [
        'project_uuid' => $project->uuid,
        'environment_uuid' => $environment->uuid,
        'application_uuid' => $application->uuid,
    ]));
});
