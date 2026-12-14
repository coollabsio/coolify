<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Testing\TestResponse;
use Tests\TestCase;

uses(RefreshDatabase::class);

const PUSH_REF_BRANCH_COMMIT = 'aaaaaaa1';
const PUSH_REF_TAG_COMMIT = 'bbbbbbb2';

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();

    $team = Team::factory()->create();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $server = Server::factory()->create(['team_id' => $team->id]);
    $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $destination = $server->standaloneDockers()->firstOrFail();

    $this->application = Application::create([
        'name' => 'production',
        'git_repository' => 'https://git.example.com/acme/app',
        'git_branch' => 'main',
        'build_pack' => 'dockerfile',
        'ports_exposes' => '3000',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ])->refresh();
});

function sendPushOfRef(TestCase $test, Application $application, string $provider, string $ref, string $commit): TestResponse
{
    $payload = json_encode([
        'object_kind' => 'push',
        'ref' => $ref,
        'after' => $commit,
        'commits' => [],
        'repository' => ['full_name' => 'acme/app'],
        'project' => ['path_with_namespace' => 'acme/app'],
    ]);
    $secret = $application->{"manual_webhook_secret_{$provider}"};

    return $test->call('POST', "/webhooks/source/{$provider}/events/manual", [], [], [], ['CONTENT_TYPE' => 'application/json'] + match ($provider) {
        'github' => ['HTTP_X-GitHub-Event' => 'push', 'HTTP_X-Hub-Signature-256' => 'sha256='.hash_hmac('sha256', $payload, $secret)],
        'gitea' => ['HTTP_X-Gitea-Event' => 'push', 'HTTP_X-Hub-Signature-256' => 'sha256='.hash_hmac('sha256', $payload, $secret)],
        'gitlab' => ['HTTP_X-Gitlab-Token' => $secret],
    }, $payload);
}

/**
 * @param  array<int, array<string, mixed>>  $changes
 */
function sendBitbucketPushOfChanges(TestCase $test, Application $application, array $changes): TestResponse
{
    $payload = json_encode(['push' => ['changes' => $changes], 'repository' => ['full_name' => 'acme/app']]);

    return $test->call('POST', '/webhooks/source/bitbucket/events/manual', [], [], [], [
        'CONTENT_TYPE' => 'application/json',
        'HTTP_X-Event-Key' => 'repo:push',
        'HTTP_X-Hub-Signature' => 'sha256='.hash_hmac('sha256', $payload, $application->manual_webhook_secret_bitbucket),
    ], $payload);
}

function pushRefQueuedCommit(Application $application): ?string
{
    return ApplicationDeploymentQueue::query()->where('application_id', $application->id)->value('commit');
}

test('a push to the branch deploys the application', function (string $provider) {
    sendPushOfRef($this, $this->application, $provider, 'refs/heads/main', PUSH_REF_BRANCH_COMMIT)->assertOk();

    expect(pushRefQueuedCommit($this->application))->toBe(PUSH_REF_BRANCH_COMMIT);
})->with(['github', 'gitea', 'gitlab']);

test('a push of a ref that is not a branch does not deploy the application', function (string $provider, string $ref) {
    $response = sendPushOfRef($this, $this->application, $provider, $ref, PUSH_REF_TAG_COMMIT)->assertOk();

    expect($response->getContent())->toContain('No branch found')
        ->and(pushRefQueuedCommit($this->application))->toBeNull();
})->with(['github', 'gitea', 'gitlab'])->with([
    'tag' => 'refs/tags/v1',
    'tag named like the branch' => 'refs/tags/main',
    'tag that contains a branch ref' => 'refs/tags/x/refs/heads/main',
    'pull request head' => 'refs/pull/1/refs/heads/main',
]);

test('a push to a branch whose name contains a branch ref deploys only that branch', function (string $provider) {
    sendPushOfRef($this, $this->application, $provider, 'refs/heads/x/refs/heads/main', PUSH_REF_TAG_COMMIT)->assertOk();

    expect(pushRefQueuedCommit($this->application))->toBeNull();
})->with(['github', 'gitea', 'gitlab']);

test('a Bitbucket push of a tag named like the branch does not deploy the application', function () {
    sendBitbucketPushOfChanges($this, $this->application, [
        ['new' => ['type' => 'tag', 'name' => 'main', 'target' => ['hash' => PUSH_REF_TAG_COMMIT]]],
    ])->assertOk()->assertJson(['message' => 'Nothing to do. No branch found in the request.']);

    expect(pushRefQueuedCommit($this->application))->toBeNull();
});

test('a Bitbucket push of a tag and a branch of the same name deploys the commit of the branch', function () {
    sendBitbucketPushOfChanges($this, $this->application, [
        ['new' => ['type' => 'tag', 'name' => 'main', 'target' => ['hash' => PUSH_REF_TAG_COMMIT]]],
        ['new' => ['type' => 'branch', 'name' => 'main', 'target' => ['hash' => PUSH_REF_BRANCH_COMMIT]]],
    ])->assertOk();

    expect(pushRefQueuedCommit($this->application))->toBe(PUSH_REF_BRANCH_COMMIT);
});
