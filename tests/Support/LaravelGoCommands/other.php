<?php

use App\Jobs\DeleteResourceJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;

$logs = function (string $storage): void {
    file_put_contents("$storage/logs/scheduled-2026-03-03.log", implode("\n", [
        '[2026-03-03 00:00:01] {"task_id":7,"task_name":"nightly cleanup","frequency":"0 0 * * *"}',
        '[2026-03-03 01:00:01] {"backup_id":8,"backup_name":"store","frequency":"0 * * * *"}',
        '[2026-03-03 02:00:01] {"task_id":9,"task_name":"weekly","frequency":"@weekly"}',
    ])."\n");
    file_put_contents("$storage/logs/scheduled-errors-2026-03-03.log", '[2026-03-03 01:30:00] {"task_id":7,"task_name":"nightly cleanup","error":"x"}'."\n");
};
$lines = fn (string ...$texts): Closure => function (array $result) use ($texts): void {
    $found = array_values(array_filter($result['output'], fn (string $line): bool => str_starts_with($line, '[2026')));
    expect($found)->toHaveCount(count($texts));
    foreach ($texts as $i => $text) {
        expect($found[$i])->toContain($text);
    }
};
$log = fn (string $options, Closure $check): array => ['command' => "logs:scheduled --date=2026-03-03 $options", 'runtimes' => ['go'], 'before' => $logs, 'check' => $check];
// Prompts of PHP need a terminal, so these cases have the answers of Go only.
$delete = fn (string $answers, Closure $check): array => ['command' => 'services:delete', 'input' => $answers, 'runtimes' => ['go'], 'check' => $check];
$queues = fn (string $class, int $id): Closure => fn (array $result) => expect($result['queued'])->toHaveCount(1)
    ->and($result['queued'][0]['class'])->toBe(DeleteResourceJob::class)->and($result['queued'][0]['args']['resource'])->toBe(class_basename($class).":$id")
    ->and($result['rows'])->toBe([])->and(implode("\n", $result['output']))->not->toContain('secret');

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        Server::factory()->create(['id' => 0, 'team_id' => 0, 'ip' => '192.0.2.10', 'private_key_id' => $key->id, 'name' => 'localhost']);
        Server::factory()->create(['id' => 3, 'team_id' => 0, 'ip' => '192.0.2.13', 'private_key_id' => $key->id, 'name' => 'edge']);
        $project = Project::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => $project->id]);
        $place = ['environment_id' => $environment->id, 'destination_id' => StandaloneDocker::where('server_id', 0)->value('id'), 'destination_type' => StandaloneDocker::class];
        Application::factory()->create($place + ['id' => 11, 'name' => 'web']);
        (new StandalonePostgresql)->forceFill($place + ['id' => 12, 'name' => 'store', 'postgres_password' => 'secret'])->save();
        Service::factory()->create($place + ['id' => 13, 'name' => 'tools', 'server_id' => 0]);
    },
    'cases' => [
        'deletes an application' => $delete("Application\n11\nyes\n", $queues(Application::class, 11)),
        'deletes a database without printing its password' => $delete("Database\npostgresql_12\nyes\n", $queues(StandalonePostgresql::class, 12)),
        'deletes a service' => $delete("Service\n13\nyes\n", $queues(Service::class, 13)),
        'deletes a server' => $delete("Server\n3\nyes\n", fn (array $result) => expect(array_keys($result['rows']['servers']['changed'] ?? []) ?: $result['rows']['servers']['removed'])->toBe([3])),
        'deletes nothing without the consent' => $delete("Service\n13\nno\n", fn (array $result) => expect($result['queued'])->toBe([])->and($result['rows'])->toBe([])),

        'refuses a wrong date' => ['command' => 'logs:scheduled --date=yesterday', 'exit' => 2, 'idle' => true],
        'shows the last lines of the scheduled log' => $log('--lines=2', $lines('store', 'weekly')),
        'shows the lines of a task' => $log('--task-id=7', $lines('nightly cleanup')),
        'shows the lines of daily schedules' => $log('--daily', $lines('nightly cleanup')),
        'shows both logs by time' => $log('--all', $lines('00:00:01', '01:00:01', '01:30:00', '02:00:01')),

        'shows one setting' => ['command' => 'config:show api.rate_limit', 'env' => ['API_RATE_LIMIT' => '1000'], 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['output'][0])->toMatch('/^api\.rate_limit \.+ 1000$/')],
        'shows no secret' => ['command' => 'config:show app.key', 'exit' => 1, 'runtimes' => ['go'], 'check' => fn (array $result) => expect(implode($result['output']))->toContain('not available')->not->toContain(config('app.key'))],
        'shows the installation' => ['command' => 'about', 'runtimes' => ['go'], 'check' => fn (array $result) => expect(implode("\n", $result['output']))->toContain(config('constants.coolify.version'))->not->toContain('secret')],
    ],
];
