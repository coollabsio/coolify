<?php

use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Notifications\Database\BackupMissing as MissingDatabase;
use App\Notifications\VolumeBackup\BackupMissing as MissingVolume;
use Illuminate\Support\Carbon;

require dirname(__DIR__, 4).'/vendor/autoload.php';

// Resolve absent resources explicitly. These notifications do not need a database or any channel credentials.
$database = new ScheduledDatabaseBackup(['uuid' => 'db-a', 'description' => 'fixture database', 'missing_backup_notification_days' => 2]);
$database->setRelation('database', null);
$volume = new ScheduledVolumeBackup(['uuid' => 'vol-a', 'missing_backup_notification_days' => 2]);
$volume->setRelation('backupable', null);

echo json_encode([
    (new MissingDatabase($database, null))->toWebhook(),
    (new MissingVolume($volume, Carbon::parse('2026-01-08 00:00:00', 'UTC')))->toWebhook(),
], JSON_THROW_ON_ERROR);
