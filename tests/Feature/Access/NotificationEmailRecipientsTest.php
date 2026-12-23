<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandaloneMysql;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Application\DeploymentFailed;
use App\Notifications\Channels\EmailChannel;
use App\Notifications\Database\BackupFailed;
use App\Notifications\Database\BackupSuccessWithS3Warning;
use App\Notifications\ImageScan\VulnerabilityDigest;
use App\Notifications\ScheduledTask\TaskFailed;
use App\Notifications\ScheduledTask\TaskSuccess;
use App\Notifications\Server\ServerPatchCheck;
use App\Notifications\Server\Unreachable;
use App\Notifications\Test;
use App\Notifications\VolumeBackup\BackupFailed as VolumeBackupFailed;
use App\Notifications\VolumeBackup\BackupSuccess as VolumeBackupSuccess;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Process\Process;

uses(RefreshDatabase::class);

/**
 * Point the real Resend client at a local HTTP stub that accepts every email and writes each request body
 * to a file, so a test can read the recipients that Coolify sent the email to. The request with the number
 * $failRequest (counted from 1) gets a server error and is not written.
 *
 * @return array{0: Process, 1: string}
 */
function captureResendEmails(int $failRequest = 0): array
{
    $socket = stream_socket_server('tcp://127.0.0.1:0');
    $port = (int) parse_url('tcp://'.stream_socket_get_name($socket, false), PHP_URL_PORT);
    fclose($socket);

    $log = sys_get_temp_dir()."/coolify-resend-capture-{$port}.jsonl";
    @unlink($log);
    $router = sys_get_temp_dir()."/coolify-resend-capture-{$port}.php";
    file_put_contents($router, <<<'PHP'
        <?php
        $counter = getenv('RESEND_CAPTURE_LOG').'.count';
        $request = (int) @file_get_contents($counter) + 1;
        file_put_contents($counter, $request);
        header('Content-Type: application/json');
        if ($request === (int) getenv('RESEND_FAIL_REQUEST')) {
            http_response_code(500);
            echo json_encode(['statusCode' => 500, 'name' => 'internal_server_error', 'message' => 'Unavailable']);

            return;
        }
        file_put_contents(getenv('RESEND_CAPTURE_LOG'), file_get_contents('php://input')."\n", FILE_APPEND);
        echo json_encode(['id' => 'captured']);
        PHP);
    @unlink("{$log}.count");

    $server = new Process([PHP_BINARY, '-S', "127.0.0.1:{$port}", $router], env: ['RESEND_CAPTURE_LOG' => $log, 'RESEND_FAIL_REQUEST' => (string) $failRequest]);
    $server->start();

    $deadline = microtime(true) + 5;
    while (! @fsockopen('127.0.0.1', $port) && microtime(true) < $deadline) {
        usleep(20_000);
    }

    putenv("RESEND_BASE_URL=http://127.0.0.1:{$port}");

    return [$server, $log];
}

/**
 * @return list<array{to: list<string>, subject: string, html: string}> each email sent so far
 */
function capturedEmails(string $log): array
{
    if (! is_file($log)) {
        return [];
    }

    return array_map(
        fn (string $line): array => json_decode($line, true),
        array_values(array_filter(explode("\n", file_get_contents($log)))),
    );
}

/**
 * @return list<list<string>> the recipients of each email sent so far
 */
function capturedRecipients(string $log): array
{
    return array_column(capturedEmails($log), 'to');
}

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    [$this->resendStub, $this->mailLog] = captureResendEmails();

    $this->team = Team::factory()->create();
    $this->team->emailNotificationSettings->update([
        'use_instance_email_settings' => false,
        'resend_enabled' => true,
        'smtp_enabled' => false,
        'smtp_from_name' => 'Coolify',
        'smtp_from_address' => 'sender@example.com',
        'resend_api_key' => 're_test_key',
    ]);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->projectA = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'project-a']);
    $this->projectB = Project::factory()->create(['team_id' => $this->team->id, 'name' => 'project-b']);
    $this->environmentB = Environment::factory()->create(['project_id' => $this->projectB->id]);
    $this->applicationB = Application::factory()->create([
        'name' => 'app-b',
        'environment_id' => $this->environmentB->id,
        'destination_id' => $this->destination->id,
        'destination_type' => StandaloneDocker::class,
    ]);

    $member = function (string $email, string $role, ?array $access = null): void {
        $this->team->members()->attach(User::factory()->create(['email' => $email])->id, [
            'role' => $role,
            'access' => $access === null ? null : json_encode($access),
        ]);
    };
    $member('owner@example.com', 'owner');
    // A member without stored grants reads the whole team.
    $member('team-reader@example.com', 'member');
    $member('project-a@example.com', 'member', [['scope' => 'project', 'uuid' => $this->projectA->uuid, 'levels' => ['read', 'write']]]);
    $member('project-b-reader@example.com', 'member', [['scope' => 'project', 'uuid' => $this->projectB->uuid, 'levels' => ['read']]]);
    $member('project-b-writer@example.com', 'member', [['scope' => 'project', 'uuid' => $this->projectB->uuid, 'levels' => ['read', 'read:sensitive', 'write']]]);
    $this->team->refresh();
});

afterEach(function () {
    $this->resendStub->stop();
    putenv('RESEND_BASE_URL');
});

it('mails a deployment failure only to the members who can see the application', function () {
    // Editing a member can change the order in which PostgreSQL reads the team.
    $reader = User::where('email', 'team-reader@example.com')->firstOrFail();
    $reader->update(['name' => 'Renamed reader']);
    $this->team->members()->updateExistingPivot($reader->id, ['role' => 'member']);
    if (DB::getDriverName() === 'pgsql') {
        DB::unprepared('SET LOCAL enable_indexscan = off; SET LOCAL enable_bitmapscan = off; SET LOCAL enable_indexonlyscan = off');
    }

    (new EmailChannel)->send($this->team, new DeploymentFailed($this->applicationB, 'deployment-uuid'));

    expect(capturedRecipients($this->mailLog))->toBe([
        ['owner@example.com', 'team-reader@example.com', 'project-b-reader@example.com', 'project-b-writer@example.com'],
    ]);
});

dataset('notifications with output', [
    'failed scheduled task' => [fn () => new TaskFailed(outputTestTask(), 'secret-output-marker')],
    'successful scheduled task' => [fn () => new TaskSuccess(outputTestTask(), 'secret-output-marker')],
    'failed database backup' => [fn () => new BackupFailed(...outputTestDatabaseBackup(), output: 'secret-output-marker', database_name: 'app')],
    'database backup with a storage warning' => [fn () => new BackupSuccessWithS3Warning(...outputTestDatabaseBackup(), database_name: 'app', s3_error: 'secret-output-marker')],
    'failed storage backup' => [fn () => new VolumeBackupFailed(outputTestVolumeBackup(), 'secret-output-marker')],
    'storage backup with a warning' => [fn () => new VolumeBackupSuccess(outputTestVolumeBackup(), warning: 'secret-output-marker')],
    'storage backup with a failed upload' => [fn () => new VolumeBackupSuccess(outputTestVolumeBackup(), warning: 'secret-output-marker', uploadFailed: true)],
]);

function outputTestTask(): ScheduledTask
{
    return ScheduledTask::create([
        'name' => 'nightly-export',
        'command' => 'php artisan export',
        'frequency' => '0 2 * * *',
        'team_id' => test()->team->id,
        'application_id' => test()->applicationB->id,
    ]);
}

/**
 * @return array{backup: ScheduledDatabaseBackup, database: StandaloneMysql}
 */
function outputTestDatabaseBackup(): array
{
    $database = create_standalone_mysql(test()->environmentB->id, test()->destination, ['name' => 'db-b']);
    $backup = ScheduledDatabaseBackup::create([
        'frequency' => '0 0 * * *',
        'save_s3' => false,
        'database_type' => StandaloneMysql::class,
        'database_id' => $database->id,
        'team_id' => test()->team->id,
    ]);

    return ['backup' => $backup, 'database' => $database];
}

function outputTestVolumeBackup(): ScheduledVolumeBackup
{
    $volume = LocalPersistentVolume::create([
        'name' => 'data-b',
        'mount_path' => '/data',
        'resource_type' => Application::class,
        'resource_id' => test()->applicationB->id,
    ]);

    return ScheduledVolumeBackup::create([
        'backupable_type' => $volume->getMorphClass(),
        'backupable_id' => $volume->id,
        'team_id' => test()->team->id,
        'frequency' => '0 0 * * *',
    ]);
}

it('mails the output only to the members who may see it and the notification without output to the other members who can see the resource', function (Closure $notification) {
    (new EmailChannel)->send($this->team, $notification());

    $emails = capturedEmails($this->mailLog);
    expect(array_column($emails, 'to'))->toBe([
        // The owner, and the member who can edit the project and read its secrets.
        ['owner@example.com', 'project-b-writer@example.com'],
        // The members who can only read the resource. The member of project A gets nothing.
        ['team-reader@example.com', 'project-b-reader@example.com'],
    ])
        ->and($emails[0]['html'])->toContain('secret-output-marker')
        ->and($emails[1]['html'])->not->toContain('secret-output-marker')
        ->and($emails[1]['subject'])->toBe($emails[0]['subject']);
})->with('notifications with output');

it('does not mail the output again when a retry sends the email that failed without output', function () {
    $this->resendStub->stop();
    [$this->resendStub, $this->mailLog] = captureResendEmails(failRequest: 2);
    $notification = new TaskFailed(outputTestTask(), 'secret-output-marker');
    // Laravel gives a queued notification an id, and each retry of its job keeps it.
    $notification->id = 'notification-id-1';

    expect(fn () => (new EmailChannel)->send($this->team, $notification))->toThrow(Exception::class);
    (new EmailChannel)->send($this->team, $notification);

    expect(capturedRecipients($this->mailLog))->toBe([
        ['owner@example.com', 'project-b-writer@example.com'],
        ['team-reader@example.com', 'project-b-reader@example.com'],
    ]);
});

it('mails server and team-wide notifications only to the members with access to the whole team', function () {
    (new EmailChannel)->send($this->team, new Unreachable($this->server));
    (new EmailChannel)->send($this->team, new VulnerabilityDigest(['resources' => [], 'ignores' => [], 'servers' => []]));

    expect(capturedRecipients($this->mailLog))->toBe([
        ['owner@example.com', 'team-reader@example.com'],
        ['owner@example.com', 'team-reader@example.com'],
    ]);
});

it('mails the server patch report and its error only to the admins of the team', function () {
    $updates = ['total_updates' => 1, 'updates' => [['package' => 'patch-report-package', 'current_version' => '1', 'new_version' => '2']], 'osId' => 'ubuntu', 'package_manager' => 'apt'];
    (new EmailChannel)->send($this->team, new ServerPatchCheck($this->server, $updates));
    (new EmailChannel)->send($this->team, new ServerPatchCheck($this->server, ['error' => 'patch-report-error', 'osId' => 'ubuntu', 'package_manager' => 'apt']));

    expect(capturedRecipients($this->mailLog))->toBe([
        ['owner@example.com'],
        ['owner@example.com'],
    ]);
});

it('mails a notification about the team itself to every member', function () {
    (new EmailChannel)->send($this->team, new Test(channel: 'email'));

    expect(capturedRecipients($this->mailLog))->toBe([
        ['owner@example.com', 'team-reader@example.com', 'project-a@example.com', 'project-b-reader@example.com', 'project-b-writer@example.com'],
    ]);
});

it('sends no email when no member can see the resource', function () {
    $this->team->members()->detach();
    $this->team->members()->attach(User::factory()->create(['email' => 'only-a@example.com'])->id, [
        'role' => 'member',
        'access' => json_encode([['scope' => 'project', 'uuid' => $this->projectA->uuid, 'levels' => ['read']]]),
    ]);

    (new EmailChannel)->send($this->team->refresh(), new DeploymentFailed($this->applicationB, 'deployment-uuid'));

    expect(capturedRecipients($this->mailLog))->toBe([]);
});
