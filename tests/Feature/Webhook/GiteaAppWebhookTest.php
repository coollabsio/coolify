<?php

use App\Actions\Application\CleanupPreviewDeployment;
use App\Livewire\Project\Application\Source;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Illuminate\Testing\TestResponse;
use Livewire\Livewire;
use Tests\TestCase;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $this->giteaApp = giteaAppWebhookSource($this->team, 'gitea-app-secret');
});

function giteaAppWebhookSource(Team $team, string $secret): GiteaApp
{
    return GiteaApp::create([
        'name' => 'gitea-app-'.str()->random(6),
        'api_url' => 'https://gitea.example.com/api/v1',
        'html_url' => 'https://gitea.example.com',
        'webhook_secret' => $secret,
        'team_id' => $team->id,
        'is_system_wide' => false,
        'is_public' => false,
    ]);
}

function giteaAppWebhookApplication(Team $team, int $sourceId, string $sourceType = GiteaApp::class): Application
{
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $server = Server::factory()->create(['team_id' => $team->id]);
    $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $destination = $server->standaloneDockers()->firstOrFail();

    $application = Application::create([
        'name' => 'gitea-app-webhook-app',
        'git_repository' => 'test-org/test-repo',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'ports_exposes' => '3000',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'source_id' => $sourceId,
        'source_type' => $sourceType,
        'repository_project_id' => 555,
    ]);
    $application->settings->update(['is_auto_deploy_enabled' => true, 'is_preview_deployments_enabled' => true]);

    return $application->refresh();
}

/**
 * @return array<string, mixed>
 */
function giteaAppWebhookPayload(string $event, string $action = 'opened'): array
{
    $sha = 'e83c5163316f89bfbde7d9ab23ca2e25604af290';

    if ($event === 'push') {
        return [
            'ref' => 'refs/heads/main',
            'before' => 'a83c5163316f89bfbde7d9ab23ca2e25604af290',
            'after' => $sha,
            'repository' => ['id' => 555, 'full_name' => 'test-org/test-repo'],
            'commits' => [['message' => 'Update', 'added' => [], 'modified' => ['README.md'], 'removed' => []]],
        ];
    }

    return [
        'action' => $action,
        'number' => 7,
        'repository' => ['id' => 555, 'full_name' => 'test-org/test-repo'],
        'pull_request' => [
            'html_url' => 'https://gitea.example.com/test-org/test-repo/pulls/7',
            'title' => 'Add feature',
            'head' => ['ref' => 'feature', 'sha' => $sha, 'repo' => ['id' => 555]],
            'base' => ['ref' => 'main', 'repo' => ['id' => 555]],
        ],
    ];
}

/**
 * @param  array<string, string>  $headers
 */
function sendGiteaAppWebhook(TestCase $test, string $event, array $payload, ?string $secret = 'gitea-app-secret', array $headers = []): TestResponse
{
    $body = json_encode($payload);
    $server = ['CONTENT_TYPE' => 'application/json', 'HTTP_X-Gitea-Event' => $event];
    if ($secret !== null) {
        $server['HTTP_X-Gitea-Signature'] = hash_hmac('sha256', $body, $secret);
    }

    return $test->call('POST', '/webhooks/source/gitea/events', [], [], [], array_merge($server, $headers), $body);
}

describe('Gitea App webhook authentication', function () {
    test('rejects a delivery without a signature', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);

        sendGiteaAppWebhook($this, 'push', giteaAppWebhookPayload('push'), secret: null)->assertStatus(401);

        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->exists())->toBeFalse();
    });

    test('rejects a delivery with an invalid signature', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);

        sendGiteaAppWebhook($this, 'push', giteaAppWebhookPayload('push'), secret: 'wrong-secret')->assertStatus(401);

        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->exists())->toBeFalse();
    });

    test('accepts a GitHub-style X-Hub-Signature-256 header', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
        $payload = giteaAppWebhookPayload('push');
        $body = json_encode($payload);

        $this->call('POST', '/webhooks/source/gitea/events', [], [], [], [
            'CONTENT_TYPE' => 'application/json',
            'HTTP_X-Gitea-Event' => 'push',
            'HTTP_X-Hub-Signature-256' => 'sha256='.hash_hmac('sha256', $body, 'gitea-app-secret'),
        ], $body)->assertOk();

        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->exists())->toBeTrue();
    });

    test('answers ping deliveries', function () {
        sendGiteaAppWebhook($this, 'ping', ['hook_id' => 1])->assertOk()->assertSee('pong');
    });

    test('takes no part of the payload from the unsigned query string', function (string $contentType) {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
        // A signed delivery that is not a push: it has no ref and no commit.
        $body = json_encode(['hook_id' => 1, 'repository' => ['id' => 555, 'full_name' => 'test-org/test-repo']]);
        $push = giteaAppWebhookPayload('push');
        $query = http_build_query($push + ['payload' => json_encode($push)]);

        $this->call('POST', "/webhooks/source/gitea/events?{$query}", [], [], [], [
            'CONTENT_TYPE' => $contentType,
            'HTTP_X-Gitea-Event' => 'push',
            'HTTP_X-Gitea-Signature' => hash_hmac('sha256', $body, 'gitea-app-secret'),
        ], $body)->assertOk();

        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->exists())->toBeFalse();
    })->with(['application/json', 'application/x-www-form-urlencoded', 'text/plain']);

    test('reads a form encoded delivery from the signed body', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
        $body = 'payload='.urlencode(json_encode(giteaAppWebhookPayload('push')));

        $this->call('POST', '/webhooks/source/gitea/events', [], [], [], [
            'CONTENT_TYPE' => 'application/x-www-form-urlencoded',
            'HTTP_X-Gitea-Event' => 'push',
            'HTTP_X-Gitea-Signature' => hash_hmac('sha256', $body, 'gitea-app-secret'),
        ], $body)->assertOk();

        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->where('commit', 'e83c5163316f89bfbde7d9ab23ca2e25604af290')->exists())->toBeTrue();
    });
});

describe('Gitea App webhook AGit pull request', function () {
    // Gitea reports the base repository as the head repository of a push to refs/for/<branch>.
    test('is handled like a fork and not like a branch of the repository', function (bool $publicPreviews) {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
        $application->settings->update(['is_pr_deployments_public_enabled' => $publicPreviews]);
        $payload = giteaAppWebhookPayload('pull_request');
        $payload['pull_request']['head']['ref'] = 'refs/pull/7/head';

        sendGiteaAppWebhook($this, 'pull_request', $payload)->assertOk();

        $preview = ApplicationPreview::query()->where('application_id', $application->id)->where('pull_request_id', 7)->first();
        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->exists())->toBe($publicPreviews);
        if ($publicPreviews) {
            expect($preview?->is_same_repository)->toBeFalse();
        } else {
            expect($preview)->toBeNull();
        }
    })->with(['public previews off' => [false], 'public previews on' => [true]]);
});

describe('Gitea repository changes', function () {
    beforeEach(function () {
        $owner = User::factory()->create();
        $this->team->members()->attach($owner->id, ['role' => 'owner']);
        $this->actingAs($owner);
        session(['currentTeam' => $this->team]);
        $this->giteaApp->update([
            'api_url' => 'https://1.1.1.1/api/v1',
            'html_url' => 'https://1.1.1.1',
            'access_token' => 'test-access',
            'refresh_token' => 'test-refresh',
            'expires_at' => time() + 3600,
            'organization' => 'test-org',
        ]);
        $this->application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
    });

    test('only pushes from the new repository deploy after saving Git Source', function () {
        Http::fake(['1.1.1.1/api/v1/repos/test-org/new' => Http::response(['id' => 777, 'owner' => ['login' => 'test-org']])]);

        Livewire::test(Source::class, ['application' => $this->application])
            ->set('gitRepository', 'test-org/new')
            ->call('submit');

        expect($this->application->refresh()->git_repository)->toBe('test-org/new')
            ->and($this->application->repository_project_id)->toBe(777);

        $push = giteaAppWebhookPayload('push');
        sendGiteaAppWebhook($this, 'push', $push)->assertOk();
        expect(ApplicationDeploymentQueue::where('application_id', $this->application->id)->exists())->toBeFalse();

        $push['repository'] = ['id' => 777, 'full_name' => 'test-org/new'];
        sendGiteaAppWebhook($this, 'push', $push)->assertOk();
        expect(ApplicationDeploymentQueue::where('application_id', $this->application->id)->value('commit'))->toBe($push['after']);
    });

    test('keeps the previous repository when Gitea cannot verify the new one', function (array $response) {
        Http::fake(['1.1.1.1/api/v1/repos/test-org/new' => Http::response($response)]);

        Livewire::test(Source::class, ['application' => $this->application])
            ->set('gitRepository', 'test-org/new')
            ->call('submit');

        expect($this->application->refresh()->git_repository)->toBe('test-org/test-repo')
            ->and($this->application->repository_project_id)->toBe(555);
    })->with([
        'missing id' => [['owner' => ['login' => 'test-org']]],
        'restricted owner' => [['id' => 777, 'owner' => ['login' => 'other']]],
    ]);
});

describe('Gitea App webhook push', function () {
    test('queues a deployment only for applications of the signing Gitea App', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);

        $otherGiteaApp = giteaAppWebhookSource(Team::factory()->create(), 'other-secret');
        $otherGiteaApplication = giteaAppWebhookApplication($otherGiteaApp->team, $otherGiteaApp->id);

        // A GitLab App with the same id must not have its applications deployed.
        $gitlabApp = GitlabApp::forceCreate([
            'id' => $this->giteaApp->id,
            'uuid' => (string) str()->uuid(),
            'name' => 'colliding-gitlab-app',
            'api_url' => 'https://gitlab.com/api/v4',
            'html_url' => 'https://gitlab.com',
            'team_id' => $this->team->id,
            'is_system_wide' => false,
            'is_public' => false,
        ]);
        $gitlabApplication = giteaAppWebhookApplication($this->team, $gitlabApp->id, GitlabApp::class);

        sendGiteaAppWebhook($this, 'push', giteaAppWebhookPayload('push'))
            ->assertOk()
            ->assertSee('gitea-app-webhook-app');

        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->where('commit', 'e83c5163316f89bfbde7d9ab23ca2e25604af290')->exists())->toBeTrue()
            ->and(ApplicationDeploymentQueue::query()->where('application_id', $otherGiteaApplication->id)->exists())->toBeFalse()
            ->and(ApplicationDeploymentQueue::query()->where('application_id', $gitlabApplication->id)->exists())->toBeFalse();
    });

    test('does not deploy a push to another branch', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
        $payload = giteaAppWebhookPayload('push');
        $payload['ref'] = 'refs/heads/develop';

        sendGiteaAppWebhook($this, 'push', $payload)->assertOk();

        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->exists())->toBeFalse();
    });

    test('skips commits marked with [skip ci]', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
        $payload = giteaAppWebhookPayload('push');
        $payload['commits'][0]['message'] = 'Docs [skip ci]';

        sendGiteaAppWebhook($this, 'push', $payload)->assertOk()->assertSee('skipped');

        expect(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->exists())->toBeFalse();
    });
});

describe('Gitea App webhook pull requests', function () {
    test('an opened pull request creates a preview and queues a preview deployment', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);

        sendGiteaAppWebhook($this, 'pull_request', giteaAppWebhookPayload('pull_request', 'opened'))->assertOk();

        $preview = ApplicationPreview::query()->where('application_id', $application->id)->where('pull_request_id', 7)->first();
        expect($preview)->not->toBeNull()
            ->and($preview->git_type)->toBe('gitea')
            ->and(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->where('pull_request_id', 7)->exists())->toBeTrue();
    });

    test('a pull request from a fork is not deployed without public previews', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
        $payload = giteaAppWebhookPayload('pull_request', 'opened');
        $payload['pull_request']['head']['repo']['id'] = 999;

        sendGiteaAppWebhook($this, 'pull_request', $payload)->assertOk();

        expect(ApplicationPreview::query()->where('application_id', $application->id)->exists())->toBeFalse()
            ->and(ApplicationDeploymentQueue::query()->where('application_id', $application->id)->exists())->toBeFalse();
    });

    test('a closed pull request cleans up the preview deployment', function () {
        $application = giteaAppWebhookApplication($this->team, $this->giteaApp->id);
        ApplicationPreview::create([
            'git_type' => 'gitea',
            'application_id' => $application->id,
            'pull_request_id' => 7,
            'pull_request_html_url' => 'https://gitea.example.com/test-org/test-repo/pulls/7',
        ]);
        CleanupPreviewDeployment::shouldRun()->once();

        sendGiteaAppWebhook($this, 'pull_request', giteaAppWebhookPayload('pull_request', 'closed'))
            ->assertOk()
            ->assertSee('Preview deployment closed');
    });
});
