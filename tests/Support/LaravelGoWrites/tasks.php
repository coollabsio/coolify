<?php

use App\Models\NotificationThrottle;
use App\Models\ScheduledTask;
use App\Notifications\ScheduledTask\TaskFailed;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        foreach (['application' => $f->application, 'service' => $f->service] as $kind => $resource) {
            foreach (['one' => ['enabled' => true], 'off' => ['enabled' => false], 'gone' => ['enabled' => true]] as $name => $more) {
                ScheduledTask::forceCreate($more + ['uuid' => "store-$kind-$name", 'name' => $name, 'command' => 'true', 'frequency' => 'daily', 'team_id' => $f->team->id, "{$kind}_id" => $resource->id]);
            }
            $failing = ScheduledTask::forceCreate(['uuid' => "store-$kind-failing", 'enabled' => false, 'name' => 'failing', 'command' => 'false', 'frequency' => 'hourly', 'consecutive_failures' => 12, 'failing_since' => '2026-01-30 00:00:00', 'disabled_reason' => 'Too many', 'team_id' => $f->team->id, "{$kind}_id" => $resource->id]);
            NotificationThrottle::forceCreate(['notifiable_type' => $failing->getMorphClass(), 'notifiable_id' => $failing->id, 'notification' => TaskFailed::class, 'sent_at' => '2026-01-30 00:00:00']);
        }
        ScheduledTask::forceCreate(['uuid' => 'other-task', 'name' => 'x', 'command' => 'x', 'frequency' => 'daily', 'team_id' => $f->other->team->id, 'application_id' => $f->other->application->id]);
    },
    'run' => function (object $f, Calls $call): void {
        foreach (['application', 'service'] as $kind) {
            $tasks = "/api/v1/{$kind}s/store-$kind/scheduled-tasks";
            $one = "$tasks/store-$kind-one";
            $new = ['name' => 'New', 'command' => 'php artisan x | tee', 'frequency' => '* * * * *'];

            foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('POST', $tasks, $new, $status, $role);
                $call('PATCH', $one, ['name' => 'x'], $status, $role);
                $call('DELETE', $one, null, $status, $role);
                $call('POST', "$one/execute", null, $status, $role);
            }
            $call('POST', $tasks, $new, 403, 'deploy');
            $call('DELETE', $one, null, 403, 'write');
            $call('POST', "$one/execute", null, 403, 'write');

            // Validation
            foreach ([
                [], ['name' => null], ['name' => 5], ['name' => str_repeat('ü', 256)], ['command' => ['x']], ['command' => ''], ['frequency' => 5], ['frequency' => 'sometimes'], ['frequency' => '61 * * * *'],
                ['container' => 5], ['timeout' => 0], ['timeout' => 36001], ['timeout' => 'x'], ['timeout' => null], ['use_shell' => 'yes'], ['enabled' => null], ['id' => 1, 'team_id' => 0], ['task_uuid' => 'x'],
            ] as $i => $body) {
                $call('POST', $tasks, $i ? $body + $new : ['name' => 'x'], 422);
                if ($i) {
                    $call('PATCH', $one, $body, 422);
                }
            }
            foreach (['POST' => $tasks, 'PATCH' => $one] as $method => $path) {
                $call($method, $path, [], 400);
                $call($method, $path, '{"name":', 400);
                $call($method, $path, '[]', 400);
            }
            $call->withOtherUuid('PATCH', $one, 'missing', ['name' => 'x'], 422);

            // Changes
            $call('POST', $tasks, $new, 201);
            $call('POST', $tasks, $new, 201, 'granted');
            $call('POST', $tasks, ['name' => ' <b>Tag</b> & "x" ', 'timeout' => '60', 'use_shell' => 0, 'container' => 'web', 'frequency' => '@daily'] + $new, 201);
            $call('POST', $tasks, $new, 403, 'write');
            $call('POST', $tasks, $new + ['enabled' => '0'], 201, 'write');
            $call('PATCH', $one, ['name' => 'x'], 403, 'write');
            $call('PATCH', "$tasks/store-$kind-off", ['name' => 'Renamed', 'container' => null, 'command' => 'id'], 200, 'write');
            $call('PATCH', "$tasks/store-$kind-off", ['enabled' => true], 403, 'write');
            $call('PATCH', $one, ['enabled' => false, 'timeout' => 30, 'use_shell' => false], 200, 'write');
            $call('PATCH', $one, ['timeout' => '30', 'frequency' => 'daily', 'enabled' => 0]);
            $call('PATCH', $one, ['frequency' => '*/5 * * * *', 'container' => 'db', 'enabled' => 1], 200, 'scoped');
            $call('PATCH', "$tasks/store-$kind-failing", ['name' => 'Still off']);
            $call('PATCH', "$tasks/store-$kind-failing", ['enabled' => true]);
            $call('PATCH', "$tasks/missing", ['name' => 'x'], 404);
            $call('PATCH', "$tasks/other-task", ['name' => 'x'], 404);

            $call('POST', "$one/execute");
            $call('POST', "$tasks/store-$kind-off/execute", null, 200, 'scoped');
            $call('POST', "$tasks/other-task/execute", null, 404);
            $call('POST', "$one/execute?task_uuid=store-$kind-gone");
            $call('DELETE', "$tasks/other-task", null, 404);
            $call('DELETE', "$tasks/store-$kind-gone");
            $call('DELETE', "$tasks/store-$kind-gone", null, 404);
            $call('DELETE', $one, null, 200, 'granted');
            $call('POST', "/api/v1/{$kind}s/missing/scheduled-tasks", $new, 404);
            $call('POST', "/api/v1/{$kind}s/other-$kind/scheduled-tasks", $new, 404);
        }
        $call('PATCH', '/api/v1/applications/store-application/scheduled-tasks/store-service-off', ['name' => 'x'], 404);
    },
];
