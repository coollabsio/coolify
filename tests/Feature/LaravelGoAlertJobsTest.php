<?php

use App\Jobs\ApiTokenExpirationWarningJob;
use App\Jobs\NotifyResourceStoppedJob;
use App\Jobs\SendWebhookJob;
use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Notifications\ApiTokenExpiringNotification;
use App\Notifications\Application\StatusChanged;
use App\Notifications\Channels\WebhookChannel;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

it('captures identical expiry and stopped resource webhooks in both workers', function () {
    $db = DB::connection()->getConfig();
    expect($db['driver'])->toBe('pgsql')
        ->and($db['host'])->toBe('127.0.0.1')
        ->and($db['database'])->toBe('coolify_testing');

    $this->travelTo(now('UTC')->setDate(2026, 3, 1)->setTime(12, 0));
    Notification::fake();
    Queue::fake();
    InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.test']);
    $team = Team::factory()->create();
    $team->webhookNotificationSettings->update([
        'webhook_enabled' => true, 'webhook_url' => 'https://capture.invalid/',
        'status_change_webhook_notifications' => true,
    ]);
    $user = User::factory()->create();
    $user->teams()->attach($team, ['role' => 'owner']);
    $token = $user->createToken("Deploy 'A'", ['read'], now()->addDay(), $team->id)->accessToken;
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->first()
        ?? StandaloneDocker::factory()->create(['server_id' => $server->id]);
    $project = Project::factory()->create(['team_id' => $team->id, 'name' => 'Shop', 'uuid' => 'p']);
    $environment = $project->environments()->sole();
    $environment->forceFill(['uuid' => 'e', 'name' => 'prod'])->saveQuietly();
    $app = Application::factory()->create([
        'uuid' => 'app', 'name' => 'Api', 'status' => 'exited', 'fqdn' => 'https://one.test,https://two.test',
        'environment_id' => $environment->id, 'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    foreach (range(1, 2) as $attempt) {
        (new ApiTokenExpirationWarningJob)->handle();
        (new NotifyResourceStoppedJob($app))->handle();
    }
    expect($token->fresh()->api_token_expiration_warning_sent_at)->not->toBeNull();
    foreach ([ApiTokenExpiringNotification::class, StatusChanged::class] as $class) {
        $notification = Notification::sent($team, $class)->sole();
        (new WebhookChannel)->send($team, $notification);
    }
    $jobs = Queue::pushed(SendWebhookJob::class);
    expect($jobs)->toHaveCount(2);
    foreach ($jobs as $job) {
        expect($job->settings->team_id)->toBe($team->id);
    }

    $result = Process::path(base_path('backend'))->timeout(120)->env([
        'TEST_DATABASE_URL' => sprintf('postgres://%s:%s@127.0.0.1:%s/coolify_testing?sslmode=disable',
            rawurlencode($db['username']), rawurlencode($db['password']), $db['port']),
        'LARAVEL_GO_JOB_WEBHOOKS' => json_encode($jobs->pluck('payload')->all(), JSON_THROW_ON_ERROR),
    ])->run(['go', 'test', '-count=1', '-run', '^TestPHPAlertJobs$', './internal/jobalerts']);
    $this->assertTrue($result->successful(), $result->output().$result->errorOutput());
})->skip(! getenv('LARAVEL_GO_BINARY'), 'Requires scripts/test-laravel-go.');
