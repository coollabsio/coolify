<?php

use App\Models\LocalPersistentVolume;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\ServiceApplication;

return static function (object $f, Closure $get): void {
    $s3 = S3Storage::create([
        'team_id' => $f->team->id,
        'name' => 'backup-target',
        'key' => 'fixture',
        'secret' => 'fixture',
        'bucket' => 'backups',
        'region' => 'us-east-1',
        'endpoint' => 'https://storage.example.test',
        'is_usable' => true,
    ]);
    $base = "/api/v1/databases/{$f->database->uuid}/backups";
    $get($base, 401, 'anonymous');
    $get($base, 403, 'deploy');
    $get($base, 404, 'foreign');
    $get($base, 404, 'application');
    $get($base, 200)->assertJsonCount(0);
    $backup = ScheduledDatabaseBackup::create([
        'team_id' => $f->team->id,
        'database_id' => $f->database->id,
        'database_type' => $f->database->getMorphClass(),
        's3_storage_id' => $s3->id,
        'frequency' => '0 4 * * *',
        'enabled' => false,
    ]);
    $history = "$base/{$backup->uuid}/executions";
    $get("$base/missing/executions", 404);
    $get($history, 404, 'foreign');
    $get($history, 200)->assertJsonCount(0);
    $get("$history?page=0&per_page=101", 422)->assertJsonValidationErrors(['page', 'per_page']);
    foreach (['success', 'failed'] as $index => $status) {
        $backup->executions()->create([
            'status' => $status,
            'filename' => "db-$index.sql",
            'message' => 'backup log',
            'size' => 2048,
            'finished_at' => '2025-01-03 02:01:00',
        ])->forceFill(['created_at' => "2025-01-03 02:00:0$index"])->save();
    }
    $get($base, 200)->assertJsonCount(1)
        ->assertJsonPath('0.s3_storage_uuids', [$s3->uuid])
        ->assertJsonPath('0.executions.0.status', 'failed')
        ->assertJsonPath('0.executions.0.message', null)
        ->assertJsonMissingPath('0.executions.0.worker_host');
    $get($history, 200)->assertJsonCount(2)->assertHeaderMissing('X-Total-Count');
    $get("$history?page=2&per_page=1", 200)->assertHeader('X-Total-Count', 2)
        ->assertJsonPath('0.status', 'success')->assertJsonPath('0.size', 2048);

    $component = ServiceApplication::create([
        'service_id' => $f->service->id,
        'name' => 'backup-component',
        'image' => 'nginx:alpine',
    ]);
    $previous = null;
    foreach (['application' => $f->application, 'service' => $component, 'database' => $f->database] as $type => $owner) {
        $base = "/api/v1/{$type}s/{$f->{$type}->uuid}/storages";
        $volume = LocalPersistentVolume::create([
            'name' => "$type-data",
            'mount_path' => "/$type-data",
            'resource_id' => $owner->id,
            'resource_type' => $owner->getMorphClass(),
        ]);
        if ($previous !== null) {
            $get("$base/$previous/backups", 404)->assertJsonPath('message', 'Storage not found.');
        }
        $previous = $volume->uuid;
        $schedule = "$base/{$volume->uuid}/backups";
        $get($schedule, 404)->assertJsonPath('message', 'Storage backup schedule not found.');
        $backup = ScheduledVolumeBackup::create([
            'team_id' => $f->team->id,
            'backupable_id' => $volume->id,
            'backupable_type' => $volume->getMorphClass(),
            's3_storage_id' => $s3->id,
            'frequency' => '0 3 * * *',
            'enabled' => false,
        ]);
        $backup->s3Storages()->sync([$s3->id]);
        $get($schedule, 200)->assertJsonPath('storage_type', 'persistent')
            ->assertJsonPath('s3_storage_uuid', $s3->uuid)->assertJsonMissingPath('id');
        $get($schedule, 404, 'foreign');
        $get($schedule, $type === 'application' ? 200 : 404, 'application');
        $history = "$schedule/executions";
        $get($history, 401, 'anonymous');
        $get($history, 403, 'deploy');
        $get($history, 404, 'foreign');
        $get("$history?per_page=101", 422)->assertJsonValidationErrors('per_page');
        $get($history, 200)->assertJsonPath('total', 0);
        $backup->executions()->create([
            'status' => 'failed',
            'message' => 'upload failed password=fixture',
            'finished_at' => '2025-01-03 02:03:00',
        ]);
        $get($history, 200)->assertJsonPath('total', 1)->assertJsonMissingPath('executions.0.message');
        $get("$history?per_page=1", 200, 'sensitive')
            ->assertJsonPath('executions.0.message', 'upload failed password=<REDACTED>');
    }
};
