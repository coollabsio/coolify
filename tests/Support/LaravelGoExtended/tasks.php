<?php

use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;

return static function (object $f, Closure $get): void {
    $previous = null;
    foreach (['application', 'service'] as $type) {
        $base = "/api/v1/{$type}s/{$f->{$type}->uuid}/scheduled-tasks";
        $get($base, 401, 'anonymous');
        $get($base, 403, 'deploy');
        $get($base, 404, 'foreign');
        $get($base, 200)->assertJsonCount(0);

        $attributes = [
            'team_id' => $f->team->id,
            $type.'_id' => $f->{$type}->id,
            'frequency' => '0 12 * * *',
            'command' => 'echo test',
            'enabled' => false,
        ];
        ScheduledTask::create(['name' => 'Zulu'] + $attributes);
        $task = ScheduledTask::create(['name' => 'Alpha', 'timeout' => 90, 'use_shell' => false] + $attributes);
        $task->forceFill(['failing_since' => '2025-01-03 02:00:00', 'consecutive_failures' => 5])->save();

        $get($base, 200)
            ->assertJsonCount(2)
            ->assertJsonPath('0.uuid', $task->uuid)
            ->assertJsonPath('0.use_shell', false)
            ->assertJsonMissingPath('0.id')
            ->assertJsonMissingPath('0.command');
        $get($base, $type === 'application' ? 200 : 404, 'application');
        $get($base, 200, 'project')->assertJsonMissingPath('0.command');
        $get($base, 200, 'member')->assertJsonMissingPath('0.command');
        $get($base, 200, 'sensitive')->assertJsonPath('0.command', 'echo test');
        $history = "$base/{$task->uuid}/executions";
        $get($history, 404, 'foreign');
        $get("$base/missing/executions?page=0", 404);
        if ($previous !== null) {
            $get("$base/$previous/executions", 404);
        }
        $previous = $task->uuid;
        $get($history, 200)->assertJsonCount(0);
        foreach (['success', 'failed'] as $status) {
            ScheduledTaskExecution::forceCreate([
                'scheduled_task_id' => $task->id,
                'status' => $status,
                'message' => 'captured output',
                'started_at' => '2025-01-03 02:00:00',
                'finished_at' => '2025-01-03 02:00:01',
                'duration' => 1.25,
                'created_at' => '2025-01-03 02:00:00',
            ]);
        }
        $get($history, 200)
            ->assertJsonCount(2)
            ->assertJsonPath('0.status', 'failed')
            ->assertJsonMissingPath('0.worker_host')
            ->assertJsonMissingPath('0.message')
            ->assertHeaderMissing('X-Total-Count');
        $get($history.'?per_page=1&page=2', 200, 'sensitive')
            ->assertHeader('X-Total-Count', 2)
            ->assertJsonCount(1)
            ->assertJsonPath('0.status', 'success')
            ->assertJsonPath('0.message', 'captured output');
        $get($history.'?page=2', 200)->assertHeader('X-Total-Count', 2)->assertJsonCount(0);
        $get($history.'?page=0&per_page=101', 422)->assertJsonValidationErrors(['page', 'per_page']);
        $get($history.'?per_page=invalid', 422)->assertJsonValidationErrors(['per_page']);
    }
};
