<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

$old = '2025-10-01 00:00:00';

return [
    'seed' => function () use ($old) {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        $other = Team::factory()->create(['id' => 3, 'name' => '  spaced   team ']);
        User::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0, 'name' => 'key']);
        foreach ([0 => 'root', 1 => 'deploy'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'team_id' => $id === 0 ? 0 : $other->id, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id, 'name' => "server-$id"]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        $project = Project::factory()->create(['team_id' => 0, 'name' => 'project']);
        $environment = Environment::factory()->create(['project_id' => $project->id, 'name' => 'staging']);
        $docker = StandaloneDocker::where('server_id', 0)->first();
        $place = ['environment_id' => $environment->id, 'destination_id' => $docker->id, 'destination_type' => StandaloneDocker::class];
        $application = Application::factory()->create($place + ['name' => 'shop', 'status' => 'running']);
        DB::table('projects')->update(['name' => "my\n project"]);
        foreach ([['queued', 0], ['in_progress', 1], ['finished', 0]] as [$status, $server]) {
            ApplicationDeploymentQueue::create(['application_id' => $application->id, 'deployment_uuid' => "deployment-$status", 'status' => $status, 'server_id' => $server, 'destination_id' => $docker->id]);
        }
        $database = new StandalonePostgresql;
        $database->forceFill($place + ['name' => 'store', 'postgres_password' => 'secret', 'status' => 'running'])->save();
        foreach (['0 0 * * *', '0 * * * *'] as $frequency) {
            ScheduledDatabaseBackup::create(['enabled' => true, 'save_s3' => false, 'frequency' => $frequency, 'database_id' => $database->id, 'database_type' => $database->getMorphClass(), 'team_id' => 0]);
        }
        ScheduledTask::factory()->create(['application_id' => $application->id, 'team_id' => 0, 'service_id' => null, 'frequency' => '0 0 * * *', 'name' => 'nightly', 'enabled' => true]);
        DB::table('failed_jobs')->insert(['uuid' => 'failed', 'connection' => 'redis', 'queue' => 'default', 'payload' => '{}', 'exception' => 'x', 'failed_at' => $old]);
        DB::table('personal_access_tokens')->insert(array_map(fn (int $id, string $expires): array => ['id' => $id, 'tokenable_type' => User::class, 'tokenable_id' => 0, 'team_id' => 0, 'name' => "token-$id", 'token' => "hash-$id", 'expires_at' => $expires], [1, 2], ['2026-03-01 00:00:00', '2026-03-04 00:00:00']));
    },
    'cases' => [
        'counts the old rows' => ['command' => 'cleanup:database', 'idle' => true],
        'deletes the old rows' => ['command' => 'cleanup:database --yes --keep-days=30'],
        'cleans the names' => ['command' => 'cleanup:names --force'],
        'shows the names without a change' => ['command' => 'cleanup:names --dry-run', 'idle' => true, 'output' => false],
        'cleans the names of one model' => ['command' => 'cleanup:names --model=Project --force'],
        'knows no such model' => ['command' => 'cleanup:names --model=Nothing --force', 'exit' => 1, 'idle' => true],
        'cancels no deployment without a team' => ['command' => 'cleanup:deployment-queue', 'idle' => true, 'output' => false],
        'cancels the deployments of one team' => ['command' => 'cleanup:deployment-queue --team-id=3', 'output' => false],
        'finds no old deployment' => ['command' => 'check:deployment-queue --seconds=864000', 'idle' => true],
        // PHP cannot save the status, so it stops with an error.
        'fails the old deployments' => ['command' => 'check:deployment-queue --force', 'runtimes' => ['go'], 'check' => function (array $result) {
            expect(array_map(fn (array $row) => $row['status'][1], $result['rows']['application_deployment_queues']['changed']))->toBe([1 => 'failed', 2 => 'failed'])
                ->and($result['rows']['activity_log']['added'])->toHaveCount(2);
        }],
        'fails only the deployment that the person selects' => ['command' => 'check:deployment-queue', 'input' => "no\nyes\n", 'runtimes' => ['go'],
            'check' => fn (array $result) => expect(array_keys($result['rows']['application_deployment_queues']['changed']))->toBe([2])],
        'deletes the expired tokens' => ['command' => 'sanctum:prune-expired --hours=24', 'output' => false],
        'clears the search of all teams' => ['command' => 'search:clear --all', 'idle' => true, 'output' => false, 'before' => fn () => array_map(fn (int $team) => Cache::put("global_search_team_$team", 'x'), [0, 3])],
        'clears the search of one team' => ['command' => 'search:clear --team=3', 'idle' => true, 'output' => false, 'before' => fn () => array_map(fn (int $team) => Cache::put("global_search_team_$team", 'x'), [0, 3])],
        'clears the cache' => ['command' => 'cache:clear', 'idle' => true, 'output' => false, 'before' => fn () => Cache::put('a', 'b')],
        'counts the keys of Horizon' => ['command' => 'cleanup:redis --dry-run', 'idle' => true, 'output' => false],

        'dispatches the due backups' => ['command' => 'scheduled:dispatch --type=backups', 'output' => false],
        'knows no such schedule' => ['command' => 'scheduled:dispatch --type=nothing', 'exit' => 2, 'idle' => true],
        'runs all schedules by hand' => ['command' => 'schedule:run-manual --delay=0', 'output' => false, 'check' => fn (array $result) => expect($result['queued'])->toHaveCount(3)],
        'runs the hourly backups by hand' => ['command' => 'schedule:run-manual --type=backups --frequency="0 * * * *" --delay=0', 'output' => false, 'check' => fn (array $result) => expect($result['queued'])->toHaveCount(1)],
        'runs at most one schedule by hand' => ['command' => 'schedule:run-manual --max=1 --delay=0', 'output' => false],
        'shows the schedules without a job' => ['command' => 'schedule:run-manual --dry-run', 'idle' => true, 'output' => false],

        'follows the nightly channel' => ['command' => 'app:update-channel nightly'],
        'knows no such channel' => ['command' => 'app:update-channel daily', 'exit' => 1, 'idle' => true],

        'forgets one failed job' => ['command' => 'queue:forget failed', 'output' => false],
        'forgets all failed jobs' => ['command' => 'queue:flush', 'output' => false],
    ],
];
