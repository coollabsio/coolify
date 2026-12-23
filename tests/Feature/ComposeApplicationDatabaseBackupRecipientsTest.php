<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\Server;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Database\BackupFailed;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

it('mails a backup failure of a Docker Compose application database only to members who can see the application', function () {
    Server::flushIdentityMap();
    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $otherProject = Project::factory()->create(['team_id' => $team->id]);
    $application = Application::factory()->create([
        'environment_id' => Environment::factory()->create(['project_id' => $project->id])->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $database = ServiceDatabase::create(['name' => 'db', 'image' => 'postgres:16', 'application_id' => $application->id]);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $team->id,
        'frequency' => '0 0 * * *',
        'database_type' => $database->getMorphClass(),
        'database_id' => $database->id,
    ]);
    $owner = User::factory()->create(['email' => 'owner@example.com']);
    $outsider = User::factory()->create(['email' => 'outsider@example.com']);
    $team->members()->attach($owner->id, ['role' => 'owner']);
    $team->members()->attach($outsider->id, ['role' => 'member', 'access' => json_encode([
        ['scope' => 'project', 'uuid' => $otherProject->uuid, 'levels' => ['read', 'write']],
    ])]);

    $recipients = $team->getRecipients(new BackupFailed($backup, $database, 'error', 'app'));

    expect($recipients)->toBe(['owner@example.com']);
});
