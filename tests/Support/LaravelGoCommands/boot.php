<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use App\Support\ResourceStartActivity;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

$boot = ['command' => 'app:init', 'curl' => ['203.0.113.9', '']];
/** PHP prints the texts of the commands that it calls after its own. It also prints that its scan of the queue finds no key. */
$texts = function (array $result): array {
    $result['output'] = array_values(array_filter($result['output'], fn (string $line): bool => ! preg_match('/^(Cleaned up the stuck resources|Could not pull templates|Redis scan failed)/', $line)));
    sort($result['output']);

    return $result;
};

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com', 'do_not_track' => true]);
        $team = Team::factory()->create(['id' => 0]);
        $user = User::factory()->create(['id' => 0, 'email' => 'root@example.com']);
        DB::table('users')->where('id', 0)->update(['email' => 'Root@Example.com']);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root', 3 => 'root'] as $id => $name) {
            Server::factory()->create(['id' => $id, 'name' => "server-$id", 'team_id' => 0, 'user' => $name, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id,
                'proxy' => ['type' => $id === 3 ? 'TRAEFIK_V2' : ($id === 2 ? 'NONE' : 'TRAEFIK'), 'status' => 'running']]);
        }
        DB::table('servers')->where('id', 3)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]);
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        $project = Project::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => $project->id]);
        DB::table('environments')->where('id', $environment->id)->update(['name' => 'feature/one/two']);
        $docker = StandaloneDocker::where('server_id', 0)->first();
        $place = ['environment_id' => $environment->id, 'destination_id' => $docker->id, 'destination_type' => StandaloneDocker::class];
        $application = Application::factory()->create($place + ['name' => "  shop \t one ", 'build_pack' => 'dockercompose', 'status' => 'exited']);
        DB::table('applications')->where('id', $application->id)->update(['name' => "  shop \t one "]);
        foreach (['queued', 'in_progress', 'finished'] as $status) {
            ApplicationDeploymentQueue::create(['application_id' => $application->id, 'deployment_uuid' => "deployment-$status", 'status' => $status, 'server_id' => 0, 'destination_id' => $docker->id]);
        }
        $service = Service::factory()->create($place + ['server_id' => 0]);
        $database = new StandalonePostgresql;
        $database->forceFill($place + ['id' => 0, 'name' => 'coolify-db', 'postgres_password' => 'secret'])->save();
        DB::table('standalone_postgresqls')->update(['deleted_at' => now()]);
        $activity = fn (array $properties) => activity()->withProperties($properties)->event('inline')->log('[]');
        $activity(['type_uuid' => $service->uuid, 'status' => 'in_progress']);
        $activity(['type_uuid' => 'other', 'status' => 'in_progress']);
        $activity(['type_uuid' => 'db', 'status' => 'queued', 'operation' => ResourceStartActivity::DATABASE_START_OPERATION]);
        $activity(['type_uuid' => 'db', 'status' => 'in_progress', 'operation' => ResourceStartActivity::DATABASE_IMPORT_OPERATION]);
        $task = ScheduledTask::factory()->create(['application_id' => $application->id, 'team_id' => 0, 'service_id' => null]);
        foreach (['running', 'success'] as $status) {
            DB::table('scheduled_task_executions')->insert(['uuid' => "task-$status", 'status' => $status, 'scheduled_task_id' => $task->id]);
        }
    },
    'cases' => [
        'prepares an installation after an interrupted run' => $boot + [
            'different' => $texts,
            'ssh' => [['match' => 'docker network inspect', 'stdout' => '{"a1":{"Name":"coolify-proxy"}}']],
            'before' => function (string $storage) {
                Cache::put('something', 'old');
                file_put_contents("$storage/logs/laravel.log", "a line\n");
            },
            'check' => function (array $result) {
                expect($result['cache'])->not->toHaveKeys(['something', 'root-setup-window-closes-at'])
                    ->and($result['files'])->toHaveKey('logs/laravel-legacy-20260304-050607.log.gz')
                    ->and($result['rows']['application_deployment_queues']['changed'])->toHaveCount(2)
                    ->and($result['rows']['activity_log']['changed'])->toHaveCount(3)
                    ->and($result['rows']['users']['changed'][0]['email'][1])->toBe('root@example.com')
                    ->and($result['rows']['environments']['changed'])->not->toBeEmpty()
                    ->and($result['rows']['servers']['changed'][3])->not->toBeEmpty()
                    ->and(json_encode($result['outside']['ssh']))->toContain('coolify.yaml');
            },
        ],
        'opens the setup window without a user' => $boot + [
            'different' => $texts,
            'before' => function () {
                DB::table('sessions')->delete();
                DB::table('team_user')->delete();
                DB::table('users')->delete();
            },
            'check' => fn (array $result) => expect($result['cache'])->toHaveKey('root-setup-window-closes-at'),
        ],
        'keeps the setup window closed for a predefined root user' => $boot + [
            'different' => $texts,
            'env' => ['ROOT_USER_EMAIL' => 'root@example.com', 'ROOT_USER_PASSWORD' => 'x'], 'config' => ['constants.seeder.is_root_user_predefined' => true],
            'before' => function () {
                DB::table('team_user')->delete();
                DB::table('users')->delete();
            },
            'check' => fn (array $result) => expect($result['cache'])->not->toHaveKey('root-setup-window-closes-at'),
        ],
        'sends the alive signal and turns the update off' => $boot + [
            'different' => $texts,
            'env' => ['AUTOUPDATE' => 'false', 'APP_ID' => 'an id'], 'config' => ['constants.coolify.autoupdate' => false, 'app.id' => 'an id'],
            'http' => [['match' => 'https://undead.coolify.io/v4/alive', 'body' => 'ok']],
            'before' => fn () => InstanceSettings::query()->update(['do_not_track' => false, 'is_auto_update_enabled' => true]),
            'check' => fn (array $result) => expect($result['rows']['instance_settings']['changed'][0]['is_auto_update_enabled'])->toBe([true, false]),
        ],
        'turns the update on' => $boot + [
            'different' => $texts, 'env' => ['AUTOUPDATE' => 'true'], 'config' => ['constants.coolify.autoupdate' => true],
            'before' => fn () => InstanceSettings::query()->update(['is_auto_update_enabled' => false]),
        ],
        'does only the first steps on Cloud' => $boot + ['different' => $texts, 'env' => ['SELF_HOSTED' => 'false'], 'config' => ['constants.coolify.self_hosted' => false]],
        'closes the data directory of the servers with the root user' => ['command' => 'servers:close-data-directory', 'check' => fn (array $result) => expect($result['queued'])->toHaveCount(2)],
        'lists the servers without a job' => ['command' => 'servers:close-data-directory --dry-run', 'idle' => true],
        'checks Traefik' => ['command' => 'traefik:check-version'],
    ],
];
