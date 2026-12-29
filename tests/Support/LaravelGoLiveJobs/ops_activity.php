<?php

use App\Jobs\CoolifyTask;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\Team;
use App\Models\User;
use App\Support\DatabaseImport\DatabaseImportCleanup;
use App\Support\RemoteProcessCommand;
use App\Support\ResourceStartActivity;
use Illuminate\Support\Facades\DB;
use Spatie\Activitylog\Models\Activity;

/*
 * CoolifyTask runs the command of an activity. Activity 1 belongs to a root server, 2 to a server with a non-root
 * user, 3 to a service, 4 to an application, 5 to a database import, and 6 has no command left.
 */
$task = fn (int $id, array $more = []): array => $more + [
    'activity' => ['model' => 'Activity', 'id' => $id], 'ignore_errors' => false, 'call_event_on_finish' => null, 'call_event_data' => null,
];
$run = fn (string $outcome, array $args, array $more = []): array => $more + ['job' => CoolifyTask::class, 'args' => $args, 'outcome' => $outcome];
$proxy = ['call_event_on_finish' => 'ProxyStatusChanged', 'call_event_data' => ['server_id' => 0, 'team_id' => 0]];
$properties = fn (int $id, array $merge): Closure => function () use ($id, $merge) {
    $activity = Activity::findOrFail($id);
    $activity->properties = $activity->properties->merge($merge);
    $activity->save();
};
$changed = fn (array $result, int $id): array => $result['rows']['activity_log']['changed'][$id]['properties'][1];

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $user = User::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([0 => 'root', 1 => 'deploy'] as $id => $name) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $name, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        $project = Project::factory()->create(['team_id' => 0]);
        $environment = Environment::where('project_id', $project->id)->firstOrFail();
        $destination = Server::find(0)->standaloneDockers()->firstOrFail();
        $location = ['environment_id' => $environment->id, 'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass()];
        $service = Service::factory()->create($location + ['uuid' => 'service-1', 'server_id' => 0]);
        $application = Application::factory()->create($location + ['uuid' => 'application-1']);
        foreach ([$service, $application] as $resource) {
            EnvironmentVariable::create(['key' => 'API_TOKEN', 'value' => 'correct-horse-battery', 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id]);
        }

        $make = function (int $id, string $server, array $more = [], ?object $subject = null) use ($user): void {
            $activity = new Activity;
            $activity->forceFill(['id' => $id, 'log_name' => 'default', 'description' => '[]', 'event' => 'inline']);
            $activity->properties = collect([
                'server_uuid' => $server, ...RemoteProcessCommand::properties("echo 'start $id'\ndocker ps"),
                'type' => 'inline', 'type_uuid' => null, 'status' => 'queued', 'team_id' => 0, ...$more,
            ]);
            if ($subject) {
                $activity->subject()->associate($subject);
            }
            $activity->causer()->associate($user);
            $activity->save();
        };
        $make(1, 'server-0');
        $make(2, 'server-1');
        $make(3, 'server-0', ['type_uuid' => 'service-1']);
        $make(4, 'server-0', [], $application);
        $make(5, 'server-0', [
            'operation' => ResourceStartActivity::DATABASE_IMPORT_OPERATION, 'operation_uuid' => '0b7f7e1c-4f6e-4a53-9d52-1f3c5a1d2e3f',
            'cleanup' => ['serverId' => 0, 'operationUuid' => '0b7f7e1c-4f6e-4a53-9d52-1f3c5a1d2e3f', 'container' => 'db', 'scriptPath' => '/tmp/restore.sh', 'password' => 'never'],
        ]);
        $make(6, 'server-0');
        $forgotten = Activity::find(6);
        $forgotten->properties = $forgotten->properties->except(['command', 'command_encrypted']);
        $forgotten->save();
        $make(7, 'server-gone');
    },

    'cases' => [
        'saves the output and the exit code' => $run('done', $task(1), [
            'ssh' => [['match' => 'start 1', 'stdout' => "first\nsecond\nlast"]],
            'check' => function (array $result) use ($changed) {
                expect($changed($result, 1))->toMatchArray(['status' => 'finished', 'exitCode' => 0, 'stdout' => "first\nsecond\nlast"])
                    ->not->toHaveKey('command');
            },
        ]),
        'saves the error output' => $run('done', $task(1), ['ssh' => [['match' => 'start 1', 'stderr' => "careful\n"]]]),
        'runs on a non-root server' => $run('done', $task(2), ['ssh' => [['match' => 'start 2', 'stdout' => "ok\n"]]]),
        'dispatches the event with its data' => $run('done', $task(1, $proxy)),
        'gives the event without data the user' => $run('done', $task(1, ['call_event_on_finish' => 'DatabaseStatusChanged'])),
        'gives a team event without data the team' => $run('done', $task(1, ['call_event_on_finish' => 'ServiceStatusChanged'])),
        'fails and reports the error output' => $run('failed', $task(1, $proxy), [
            'ssh' => [['match' => 'start 1', 'stderr' => "no space left\n", 'exit_code' => 3]],
            'check' => fn (array $result) => expect($changed($result, 1))->toMatchArray(['status' => 'error', 'exitCode' => 3, 'error' => "no space left\n"]),
        ]),
        'fails without a message' => $run('failed', $task(1), ['ssh' => [['match' => 'start 1', 'exit_code' => 1]]]),
        'ignores a failed command' => $run('done', $task(1, ['ignore_errors' => true]), ['ssh' => [['match' => 'start 1', 'stderr' => 'busy', 'exit_code' => 1]]]),
        'hides known secrets of the service' => $run('done', $task(3), [
            'ssh' => [['match' => 'start 3', 'stdout' => "token correct-horse-battery\nhttps://bot:hunter22@example.com/x\n"]],
            'check' => fn (array $result) => expect(json_encode($result['rows']))->not->toContain('correct-horse-battery')->not->toContain('hunter22'),
        ]),
        'hides known secrets of the application' => $run('failed', $task(4), [
            'ssh' => [['match' => 'start 4', 'stderr' => 'bad token correct-horse-battery', 'exit_code' => 1]],
            'check' => fn (array $result) => expect(json_encode($result['rows']['activity_log']))->toContain('REDACTED'),
        ]),
        'hides an unfinished private key' => $run('done', $task(1), ['ssh' => [['match' => 'start 1', 'stdout' => "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n"]]]),
        'fails when the command was removed' => $run('failed', $task(6)),
        'fails when the server is gone' => $run('failed', $task(7)),
        'refuses another kind of activity' => $run('failed', $task(1), ['before' => $properties(1, ['type' => 'deployment'])]),
        'keeps the error status of the activity' => $run('done', $task(1), ['before' => $properties(1, ['status' => 'error'])]),

        'finishes an import' => $run('done', $task(5)),
        'does not run a stopped import again' => $run('done', $task(5), ['before' => $properties(5, [DatabaseImportCleanup::STOP_REQUESTED_PROPERTY => '2026-03-04T05:00:00+00:00'])]),
        'stops an import that lost its connection' => $run('failed', $task(5), [
            'ssh' => [['match' => 'start 5', 'stderr' => 'client_loop: send disconnect: Broken pipe', 'exit_code' => 255]],
            'check' => fn (array $result) => expect($changed($result, 5))->toMatchArray(['status' => 'queued', 'stop_reason' => 'The connection to the server was lost.']),
        ]),
        'fails an import whose restore failed' => $run('failed', $task(5), ['ssh' => [['match' => 'start 5', 'stderr' => 'syntax error', 'exit_code' => 1]]]),
        'fails a finished import without a stop' => $run('failed', $task(5), [
            'before' => $properties(5, ['status' => 'error']),
            'ssh' => [['match' => 'start 5', 'exit_code' => 124]],
        ]),
    ],
];
