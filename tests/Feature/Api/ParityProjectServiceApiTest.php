<?php

use App\Actions\Application\StopApplicationOneServer;
use App\Models\Application;
use App\Models\Environment;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Rules\SafeWebhookUrl;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    config([
        'app.maintenance.driver' => 'file',
        'cache.default' => 'array',
        'queue.default' => 'sync',
        'session.driver' => 'array',
    ]);

    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(
        ['id' => 0],
        ['is_api_enabled' => true],
    ));

    Queue::fake();

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->bearerToken = $this->user->createToken('par-g-token', ['read', 'write', 'delete', 'deploy'])->plainTextToken;

    $this->project = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'par-g-project']);
    $this->environment = $this->project->environments()->first()
        ?? Environment::factory()->create(['project_id' => $this->project->id, 'name' => 'production']);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();

    SafeWebhookUrl::resolveHostsUsing(fn (): array => ['93.184.216.34']);
});

afterEach(function () {
    SafeWebhookUrl::resolveHostsUsing(null);
});

function parGHeaders(string $token): array
{
    return [
        'Authorization' => 'Bearer '.$token,
        'Content-Type' => 'application/json',
        'Accept' => 'application/json',
    ];
}

describe('PATCH /api/v1/projects and environments', function () {
    test('rejects a null or empty project name and keeps the saved name', function (?string $name) {
        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}", ['name' => $name]);

        $response->assertUnprocessable()->assertJsonValidationErrors('name');
        expect($this->project->fresh()->name)->toBe('par-g-project');
    })->with([
        'null' => [null],
        'empty string' => [''],
    ]);

    test('updates a project description when name is omitted', function () {
        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}", ['description' => 'par-g project description']);

        $response->assertSuccessful()->assertJsonPath('name', 'par-g-project');
        expect($this->project->fresh()->description)->toBe('par-g project description')
            ->and($this->project->fresh()->name)->toBe('par-g-project');
    });

    test('rejects a null or empty environment name and keeps the saved name', function (?string $name) {
        $originalName = $this->environment->name;

        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->uuid}", ['name' => $name]);

        $response->assertUnprocessable()->assertJsonValidationErrors('name');
        expect($this->environment->fresh()->name)->toBe($originalName);
    })->with([
        'null' => [null],
        'empty string' => [''],
    ]);

    test('updates an environment description when name is omitted', function () {
        $originalName = $this->environment->name;

        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson("/api/v1/projects/{$this->project->uuid}/environments/{$this->environment->uuid}", ['description' => 'par-g env description']);

        $response->assertSuccessful()->assertJsonPath('name', $originalName);
        expect($this->environment->fresh()->description)->toBe('par-g env description')
            ->and($this->environment->fresh()->name)->toBe($originalName);
    });
});

describe('DELETE /api/v1/applications/{uuid}/destinations/{destination_uuid}', function () {
    test('stops the application on the removed server before detaching the destination', function () {
        $otherServer = Server::factory()->create(['team_id' => $this->team->id]);
        $otherServer->settings()->update(['is_reachable' => true, 'is_usable' => true]);
        $otherDestination = StandaloneDocker::where('server_id', $otherServer->id)->firstOrFail();

        $application = Application::factory()->create([
            'name' => 'par-g-multi-server-app',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => StandaloneDocker::class,
        ]);
        $application->additional_networks()->attach($otherDestination->id, ['server_id' => $otherServer->id]);

        StopApplicationOneServer::shouldRun()->once()
            ->withArgs(fn (Application $app, Server $server) => $app->is($application) && $server->is($otherServer));

        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->deleteJson("/api/v1/applications/{$application->uuid}/destinations/{$otherDestination->uuid}");

        $response->assertOk()->assertJson(['message' => 'Destination detached.']);
        expect($application->additional_networks()
            ->wherePivot('server_id', $otherServer->id)
            ->exists())->toBeFalse();
    });
});

describe('GitLab app source URLs', function () {
    test('accepts a private GitLab URL on a self-hosted instance', function () {
        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->postJson('/api/v1/gitlab-apps', [
                'name' => 'par-g-private-gitlab',
                'html_url' => 'https://10.20.30.40',
                'api_url' => 'https://10.20.30.40/api/v4',
            ]);

        $response->assertCreated();
        $app = GitlabApp::where('name', 'par-g-private-gitlab')->firstOrFail();
        expect($app->html_url)->toBe('https://10.20.30.40')
            ->and($app->api_url)->toBe('https://10.20.30.40/api/v4');
    });

    test('accepts a private GitLab URL update on a self-hosted instance', function () {
        $app = GitlabApp::create([
            'name' => 'par-g-gitlab-update',
            'html_url' => 'https://gitlab.com',
            'api_url' => 'https://gitlab.com/api/v4',
            'custom_user' => 'git',
            'custom_port' => 22,
            'team_id' => $this->team->id,
            'is_system_wide' => false,
            'is_public' => false,
        ]);

        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson("/api/v1/gitlab-apps/{$app->id}", [
                'html_url' => 'https://10.20.30.40',
                'api_url' => 'https://10.20.30.40/api/v4',
            ]);

        $response->assertSuccessful();
        expect($app->fresh()->html_url)->toBe('https://10.20.30.40')
            ->and($app->fresh()->api_url)->toBe('https://10.20.30.40/api/v4');
    });

    test('still refuses a private GitLab URL on Coolify Cloud', function () {
        config(['constants.coolify.self_hosted' => false]);

        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->postJson('/api/v1/gitlab-apps', [
                'name' => 'par-g-cloud-gitlab',
                'html_url' => 'https://10.20.30.40',
                'api_url' => 'https://10.20.30.40/api/v4',
            ]);

        $response->assertUnprocessable()->assertJsonValidationErrors(['html_url', 'api_url']);
        expect(GitlabApp::where('name', 'par-g-cloud-gitlab')->exists())->toBeFalse();
    });
});

describe('POST /api/v1/services one-click prerequisites', function () {
    test('a one-click service with a custom name applies its template prerequisites', function () {
        Cache::forever(service_templates_cache_key(), [
            'fetched_at' => now()->toIso8601String(),
            'json' => json_encode([
                'beszel' => ['compose' => base64_encode("services:\n  beszel:\n    image: henrygd/beszel:latest\n")],
            ]),
        ]);

        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->postJson('/api/v1/services', [
                'type' => 'beszel',
                'name' => 'par-g-beszel',
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $this->environment->uuid,
                'server_uuid' => $this->server->uuid,
            ]);

        $response->assertCreated();
        $service = Service::whereUuid($response->json('uuid'))->firstOrFail();
        $application = $service->applications()->where('name', 'beszel')->firstOrFail();
        expect($service->name)->toBe('par-g-beszel')
            ->and((bool) $application->is_gzip_enabled)->toBeFalse();
    });
});

describe('PATCH /api/v1/notifications/*', function () {
    test('rejects enabling a channel without its settings', function (string $channel, string $enabledField, array $requiredFields) {
        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson("/api/v1/notifications/{$channel}", [$enabledField => true]);

        $response->assertUnprocessable()->assertJsonValidationErrors($requiredFields);
        expect((bool) $this->team->{$channel.'NotificationSettings'}()->firstOrCreate(['team_id' => $this->team->id])->{$enabledField})->toBeFalse();
    })->with([
        'discord' => ['discord', 'discord_enabled', ['discord_webhook_url']],
        'slack' => ['slack', 'slack_enabled', ['slack_webhook_url']],
        'telegram' => ['telegram', 'telegram_enabled', ['telegram_token', 'telegram_chat_id']],
        'pushover' => ['pushover', 'pushover_enabled', ['pushover_user_key', 'pushover_api_token']],
        'ntfy' => ['ntfy', 'ntfy_enabled', ['ntfy_url', 'ntfy_topic']],
        'gotify' => ['gotify', 'gotify_enabled', ['gotify_url', 'gotify_token']],
        'webhook' => ['webhook', 'webhook_enabled', ['webhook_url']],
    ]);

    test('enables a channel when its stored settings exist', function () {
        $this->team->discordNotificationSettings->update([
            'discord_webhook_url' => 'https://discord.com/api/webhooks/123/abc',
        ]);

        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson('/api/v1/notifications/discord', ['discord_enabled' => true]);

        $response->assertSuccessful()->assertJsonPath('discord_enabled', true);
        expect((bool) $this->team->discordNotificationSettings->fresh()->discord_enabled)->toBeTrue();
    });

    test('rejects enabling SMTP and Resend at the same time', function () {
        $response = $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson('/api/v1/notifications/email', [
                'smtp_enabled' => true,
                'resend_enabled' => true,
            ]);

        $response->assertUnprocessable()->assertJsonValidationErrors(['smtp_enabled', 'resend_enabled']);
        $settings = $this->team->emailNotificationSettings()->firstOrCreate(['team_id' => $this->team->id]);
        expect((bool) $settings->smtp_enabled)->toBeFalse()
            ->and((bool) $settings->resend_enabled)->toBeFalse();
    });

    test('turns SMTP off when Resend is enabled', function () {
        $this->team->emailNotificationSettings->update(['smtp_enabled' => true]);

        $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson('/api/v1/notifications/email', [
                'resend_enabled' => true,
                'resend_api_key' => 're_123',
                'resend_from_address' => 'par-g@example.com',
                'resend_from_name' => 'Par G',
            ])
            ->assertSuccessful();

        $settings = $this->team->emailNotificationSettings->fresh();
        expect((bool) $settings->smtp_enabled)->toBeFalse()
            ->and((bool) $settings->resend_enabled)->toBeTrue();
    });

    test('rejects enabling an email provider without its settings', function (string $field, array $requiredFields) {
        $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson('/api/v1/notifications/email', [$field => true])
            ->assertUnprocessable()
            ->assertJsonValidationErrors($requiredFields);

        expect((bool) $this->team->emailNotificationSettings->fresh()->{$field})->toBeFalse();
    })->with([
        'smtp' => ['smtp_enabled', ['smtp_from_address', 'smtp_from_name', 'smtp_host', 'smtp_port', 'smtp_encryption']],
        'resend' => ['resend_enabled', ['resend_api_key', 'resend_from_address', 'resend_from_name']],
    ]);

    test('still changes an event of a channel that an older version stored incomplete', function (string $channel, array $stored, string $event) {
        $this->team->{$channel.'NotificationSettings'}->update($stored);

        $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson("/api/v1/notifications/{$channel}", [$event => true])
            ->assertSuccessful()
            ->assertJsonPath($event, true);
    })->with([
        'both email providers' => ['email', ['smtp_enabled' => true, 'resend_enabled' => true], 'deployment_success_email_notifications'],
        'discord without a URL' => ['discord', ['discord_enabled' => true], 'deployment_success_discord_notifications'],
    ]);

    test('rejects a new Gotify URL without a token, because the token belongs to the old URL', function () {
        $this->team->gotifyNotificationSettings()->firstOrCreate(['team_id' => $this->team->id])
            ->update(['gotify_enabled' => true, 'gotify_url' => 'https://gotify-old.example.com', 'gotify_token' => 'old-token']);

        $this->withHeaders(parGHeaders($this->bearerToken))
            ->patchJson('/api/v1/notifications/gotify', ['gotify_url' => 'https://gotify-new.example.com'])
            ->assertUnprocessable()
            ->assertJsonValidationErrors('gotify_token');

        $settings = $this->team->gotifyNotificationSettings()->sole();
        expect($settings->gotify_url)->toBe('https://gotify-old.example.com')
            ->and($settings->gotify_token)->toBe('old-token');
    });
});

test('removing a destination of a server that does not respond returns a warning', function () {
    $otherServer = Server::factory()->create(['team_id' => $this->team->id, 'name' => 'par-g-offline']);
    $otherServer->settings()->update(['is_reachable' => false]);
    $otherDestination = StandaloneDocker::where('server_id', $otherServer->id)->firstOrFail();
    $application = Application::factory()->create([
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => StandaloneDocker::class,
    ]);
    $application->additional_networks()->attach($otherDestination->id, ['server_id' => $otherServer->id]);

    $this->withHeaders(parGHeaders($this->bearerToken))
        ->deleteJson("/api/v1/applications/{$application->uuid}/destinations/{$otherDestination->uuid}")
        ->assertOk()
        ->assertJsonPath('warnings', ['Server par-g-offline does not respond, so the containers of this application may still run there.']);

    expect($application->additional_networks()->count())->toBe(0);
});

test('removing a destination handles a server that Coolify still has as reachable', function (array $handlers, int $status, array $body, int $attached) {
    $otherServer = Server::factory()->create([
        'team_id' => $this->team->id,
        'name' => 'par-g-down',
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $otherServer->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $otherDestination = StandaloneDocker::where('server_id', $otherServer->id)->firstOrFail();
    $application = Application::factory()->create([
        'uuid' => 'par-g-down-app',
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => StandaloneDocker::class,
    ]);
    $application->additional_networks()->attach($otherDestination->id, ['server_id' => $otherServer->id]);
    fakeRemoteProcesses(array_map(fn (array $result) => Process::result(...$result), $handlers));

    $this->withHeaders(parGHeaders($this->bearerToken))
        ->deleteJson("/api/v1/applications/{$application->uuid}/destinations/{$otherDestination->uuid}")
        ->assertStatus($status)
        ->assertExactJson($body);

    expect($application->additional_networks()->count())->toBe($attached);
})->with([
    'the connection fails: detached with a warning' => [
        ['*docker ps*' => ['errorOutput' => 'ssh: Could not resolve hostname par-g-down: Name does not resolve', 'exitCode' => 255]],
        200,
        ['message' => 'Destination detached.', 'warnings' => ['Server par-g-down does not respond, so the containers of this application may still run there.']],
        0,
    ],
    'the container does not stop: still attached with the reason' => [
        [
            '*docker ps*' => ['output' => '{"Names":"par-g-down-app-abc","State":"running","Labels":"coolify.applicationUuid=par-g-down-app"}'],
            '*docker stop*' => ['errorOutput' => 'permission denied', 'exitCode' => 1],
        ],
        422,
        ['message' => 'permission denied'],
        1,
    ],
]);
