<?php

use App\Enums\ApplicationDeploymentStatus;
use App\Jobs\DeleteResourceJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneSqlite;
use App\Models\Team;
use App\Notifications\Internal\GeneralNotification;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;

uses(RefreshDatabase::class);

// The rows of a deleted resource are soft-deleted at once, so its project counts as empty and can be deleted
// while the queued job still has to clean up the server.
beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0]));
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    Queue::fake();
    Notification::fake();
    Log::spy();

    $this->team = Team::factory()->create();
    // A team without a notification channel is sent nothing, which would hide a warning.
    $this->team->webhookNotificationSettings()->update([
        'webhook_enabled' => true,
        'webhook_url' => 'https://example.com/webhook',
    ]);
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $attributes = [
        'environment_id' => $this->project->environments()->first()->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ];

    $this->createResource = fn (string $type) => match ($type) {
        'application' => tap(
            Application::factory()->create($attributes),
            fn (Application $application) => $application->persistentStorages()->create([
                'name' => "{$application->uuid}-data",
                'mount_path' => '/data',
                'host_path' => null,
            ]),
        ),
        // Creating the database also creates its data volume.
        'database' => StandalonePostgresql::create([
            'name' => 'postgres',
            'image' => 'postgres:17-alpine',
            'postgres_user' => 'postgres',
            'postgres_password' => 'password',
            'postgres_db' => 'postgres',
            ...$attributes,
        ]),
        'sqlite' => StandaloneSqlite::create(['name' => 'sqlite', 'image' => 'peakimages/sqlite:3.54.1-v0.2.0', ...$attributes]),
        'service' => Service::factory()->create(['server_id' => $this->server->id, ...$attributes]),
    };

    $this->commands = collect();
    $this->helperContainers = '';
    Process::fake(function ($process) {
        $script = remoteProcessScript($process);
        $this->commands->push($script);

        return Process::result(output: str_contains($script, 'docker ps -a --filter name=deployment-of-deleted-project') ? $this->helperContainers : '');
    });

    $this->deleteProject = function (): void {
        expect($this->project->fresh()->isEmpty())->toBeTrue();
        $this->project->fresh()->delete();
        expect(Environment::where('project_id', $this->project->id)->exists())->toBeFalse();
    };
});

it('removes the volume and the folder of a resource whose project was deleted before the job ran', function (string $type) {
    $resource = ($this->createResource)($type);
    $volume = $resource->persistentStorages()->firstOrFail()->name;
    $workdir = $resource->workdir();

    $resource->delete();
    $job = new DeleteResourceJob($resource);
    ($this->deleteProject)();
    unserialize(serialize($job))->handle();

    expect($this->commands->implode("\n"))
        ->toContain("docker volume rm -f '{$volume}'")
        ->toMatch('#rm -rf \'?'.preg_quote($workdir, '#').'#')
        ->and($resource::withTrashed()->find($resource->id))->toBeNull();
    Log::shouldNotHaveReceived('warning');
    Notification::assertNothingSent();
})->with(['application', 'database']);

it('keeps the volume of a deleted SQLite database that a Compose application of another project uses', function (bool $isUsed) {
    $database = ($this->createResource)('sqlite');
    $volume = $database->persistentStorages()->firstOrFail()->name;
    $otherProject = Project::factory()->create(['team_id' => $this->team->id]);
    Application::factory()->create([
        'environment_id' => $otherProject->environments()->first()->id,
        'destination_id' => $database->destination_id,
        'destination_type' => $database->destination_type,
        'build_pack' => 'dockercompose',
        'docker_compose_raw' => "services:\n  app:\n    image: nginx\n    volumes:\n      - data:/data\nvolumes:\n  data:\n    external: true\n    name: ".($isUsed ? $volume : 'other-volume')."\n",
    ]);

    $database->delete();
    $job = new DeleteResourceJob($database);
    ($this->deleteProject)();
    unserialize(serialize($job))->handle();

    $removesVolume = str_contains($this->commands->implode("\n"), "docker volume rm -f '{$volume}'");
    expect($removesVolume)->toBe(! $isUsed)
        ->and(StandaloneSqlite::withTrashed()->find($database->id))->toBeNull();
    Log::shouldNotHaveReceived('warning');
})->with(['used volume' => true, 'unused volume' => false]);

it('tells the team what may remain of a service on the server when the project is gone and the cleanup fails', function () {
    $service = ($this->createResource)('service');
    $this->server->settings()->update(['is_reachable' => false]);
    Server::flushIdentityMap();

    $service->delete();
    $job = new DeleteResourceJob($service);
    ($this->deleteProject)();
    unserialize(serialize($job))->handle();

    expect(Service::withTrashed()->find($service->id))->toBeNull();
    Notification::assertSentTo(
        $this->team,
        GeneralNotification::class,
        fn (GeneralNotification $notification): bool => ! $notification->success && str_contains($notification->message, 'may still exist there'),
    );
});

it('cancels the running build of an application whose project was deleted', function () {
    $this->helperContainers = 'deployment-of-deleted-project';
    $application = ($this->createResource)('application');
    ApplicationDeploymentQueue::create([
        'application_id' => $application->id,
        'deployment_uuid' => 'deployment-of-deleted-project',
        'server_id' => $this->server->id,
        'status' => ApplicationDeploymentStatus::IN_PROGRESS->value,
    ]);

    $application->delete();
    $job = new DeleteResourceJob($application);
    ($this->deleteProject)();
    unserialize(serialize($job))->handle();

    $buildCommands = $this->commands
        ->flatMap(fn (string $script) => explode("\n", $script))
        ->filter(fn (string $line) => str_contains($line, 'deployment-of-deleted-project'))
        ->values()
        ->all();
    expect($buildCommands)->toBe([
        "docker ps -a --filter name=deployment-of-deleted-project --format '{{.Names}}'",
        'docker rm -f deployment-of-deleted-project',
    ]);
});
