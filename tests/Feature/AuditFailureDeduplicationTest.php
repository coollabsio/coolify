<?php

use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Auth\Events\Failed;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutDefer();
    InstanceSettings::forceCreate(['id' => 0]);
    Once::flush();
    Log::spy();
});

function pushToSentinelFromIp(string $ip, ?string $token = 'review-fix-e-invalid-token'): void
{
    $headers = $token === null ? [] : ['Authorization' => 'Bearer '.$token];

    test()->withServerVariables(['REMOTE_ADDR' => $ip])
        ->postJson('/api/v1/sentinel/push', ['containers' => []], $headers)
        ->assertUnauthorized();
}

function sentinelFailureReasons(): array
{
    return AuditEvent::query()
        ->where('event', 'webhook.sentinel.signature_failed')
        ->orderBy('id')
        ->get()
        ->map(fn (AuditEvent $event): string => $event->metadata['reason'].'@'.$event->ip_address)
        ->all();
}

function applicationOfNewTeamForRepository(string $repository): Application
{
    $team = Team::factory()->create();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $destination = Server::factory()->create(['team_id' => $team->id])->standaloneDockers()->firstOrFail();

    return Application::create([
        'name' => 'audit-dedup-app',
        'git_repository' => "https://github.com/{$repository}",
        'git_branch' => 'main',
        'build_pack' => 'dockerfile',
        'ports_exposes' => '3000',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
}

function pushToGithubManualWebhookWithWrongSignature(string $ip, string $repository): void
{
    $payload = json_encode(['ref' => 'refs/heads/main', 'repository' => ['full_name' => $repository]]);

    test()->call('POST', '/webhooks/source/github/events/manual', [], [], [], [
        'REMOTE_ADDR' => $ip,
        'CONTENT_TYPE' => 'application/json',
        'HTTP_X-GitHub-Event' => 'push',
        'HTTP_X-Hub-Signature-256' => 'sha256='.hash_hmac('sha256', $payload, 'wrong-secret'),
    ], $payload)->assertOk();
}

test('a burst of failed sentinel pushes records one audit event per reason and source ip', function () {
    foreach (range(1, 5) as $attempt) {
        pushToSentinelFromIp('203.0.113.10');
    }
    pushToSentinelFromIp('203.0.113.10', token: null);
    pushToSentinelFromIp('203.0.113.11');

    expect(sentinelFailureReasons())->toBe([
        'decrypt_failed@203.0.113.10',
        'token_missing@203.0.113.10',
        'decrypt_failed@203.0.113.11',
    ]);
});

test('a failure is recorded again after the deduplication window', function () {
    pushToSentinelFromIp('203.0.113.10');
    $this->travel(4)->minutes();
    pushToSentinelFromIp('203.0.113.10');
    $this->travel(2)->minutes();
    pushToSentinelFromIp('203.0.113.10');

    expect(sentinelFailureReasons())->toBe([
        'decrypt_failed@203.0.113.10',
        'decrypt_failed@203.0.113.10',
    ]);
});

test('repeated unauthenticated api requests record one audit event per source ip', function () {
    foreach (range(1, 3) as $attempt) {
        $this->withServerVariables(['REMOTE_ADDR' => '203.0.113.20'])->getJson('/api/v1/projects')->assertUnauthorized();
    }
    $this->withServerVariables(['REMOTE_ADDR' => '203.0.113.21'])->getJson('/api/v1/projects')->assertUnauthorized();

    expect(AuditEvent::query()->where('event', 'api.auth.unauthenticated')->orderBy('id')->pluck('ip_address')->all())
        ->toBe(['203.0.113.20', '203.0.113.21']);
});

test('failed logins record one audit event per email and source ip in each window', function () {
    $this->withServerVariables(['REMOTE_ADDR' => '203.0.113.30']);

    foreach (['victim@example.com', 'VICTIM@example.com', 'victim@example.com', 'other@example.com'] as $email) {
        event(new Failed('web', null, ['email' => $email, 'password' => 'wrong']));
    }
    $this->travel(61)->seconds();
    event(new Failed('web', null, ['email' => 'victim@example.com', 'password' => 'wrong']));

    expect(AuditEvent::query()->where('event', 'auth.user.login_failed')->orderBy('id')->pluck('metadata')->pluck('attempted_email')->all())
        ->toBe(['victim@example.com', 'other@example.com', 'victim@example.com']);
});

test('repeated failed oauth callbacks record one audit event and one log entry per source ip in each window', function () {
    $requests = [
        ['203.0.113.40', 'gitlab'],
        ['203.0.113.40', 'gitlab'],
        ['203.0.113.40', 'no-such-provider'],
        ['203.0.113.41', 'gitlab'],
    ];
    foreach ($requests as [$ip, $provider]) {
        $this->withServerVariables(['REMOTE_ADDR' => $ip])->get("/auth/{$provider}/callback")->assertRedirect(route('login'));
    }
    $this->travel(61)->seconds();
    $this->withServerVariables(['REMOTE_ADDR' => '203.0.113.40'])->get('/auth/gitlab/callback')->assertRedirect(route('login'));

    expect(AuditEvent::query()->where('event', 'auth.oauth.callback_failed')->orderBy('id')->pluck('ip_address')->all())
        ->toBe(['203.0.113.40', '203.0.113.41', '203.0.113.40']);
    Log::shouldHaveReceived('error')->with('OAuth callback failed.', Mockery::any())->times(3);
});

test('events outside the failure set are never deduplicated', function () {
    auditLog('webhook.github.deployment_queued', ['reason' => 'push']);
    auditLog('webhook.github.deployment_queued', ['reason' => 'push']);
    auditLog('api.private_key.created', ['reason' => 'created']);
    auditLog('api.private_key.created', ['reason' => 'created']);

    expect(AuditEvent::query()->count())->toBe(4);
});

test('failed webhook deliveries to applications of different teams do not share a deduplication window', function () {
    $first = applicationOfNewTeamForRepository('first-org/first-repo');
    $second = applicationOfNewTeamForRepository('second-org/second-repo');

    foreach (['first-org/first-repo', 'second-org/second-repo', 'first-org/first-repo', 'second-org/second-repo'] as $repository) {
        pushToGithubManualWebhookWithWrongSignature('203.0.113.40', $repository);
    }

    expect(AuditEvent::query()->where('event', 'webhook.github.signature_failed')->orderBy('id')->get()
        ->map(fn (AuditEvent $event): string => $event->team_id.':'.$event->metadata['application_uuid'])->all())
        ->toBe([
            $first->team()->id.':'.$first->uuid,
            $second->team()->id.':'.$second->uuid,
        ]);
});

test('failed webhook deliveries to different GitHub Apps do not share a deduplication window', function () {
    foreach ([1, 2, 1] as $id) {
        auditLogWebhookFailure('github', 'invalid_signature', ['mode' => 'app', 'github_app_id' => $id]);
    }

    expect(AuditEvent::query()->where('event', 'webhook.github.signature_failed')->orderBy('id')->pluck('metadata')->pluck('github_app_id')->all())
        ->toBe([1, 2]);
});
