<?php

namespace App\Actions\Database;

use App\Models\ScheduledDatabaseBackup;
use App\Models\ServiceDatabase;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "New Scheduled Backup" of a database: creates an enabled schedule without S3 that backs up the default database.
 * Livewire\Project\Database\CreateScheduledBackup and the Svelte backups page (Web\Database\DatabaseBackupsController)
 * use this action. The caller authorizes `manageBackups` on the database and checks that backups are available for
 * it and that the frequency is a valid cron expression.
 */
class CreateDatabaseBackupSchedule
{
    use AsAction;

    public function handle(Model $database, string $frequency): ScheduledDatabaseBackup
    {
        $payload = [
            'enabled' => true,
            'frequency' => $frequency,
            'save_s3' => false,
            's3_storage_id' => null,
            'database_id' => $database->id,
            'database_type' => $database->getMorphClass(),
            'team_id' => $database->team()->id,
        ];

        if ($database->type() === 'standalone-postgresql') {
            $payload['databases_to_backup'] = $database->postgres_db;
        } elseif ($database->type() === 'standalone-mysql') {
            $payload['databases_to_backup'] = $database->mysql_database;
        } elseif ($database->type() === 'standalone-mariadb') {
            $payload['databases_to_backup'] = $database->mariadb_database;
        } elseif ($database->type() === 'standalone-clickhouse') {
            $payload['databases_to_backup'] = $database->clickhouse_db;
        } elseif ($database->type() === 'standalone-influxdb') {
            $payload['databases_to_backup'] = $database->influxdb_bucket;
        }

        // Odoo keeps its data in databases that the user creates in Odoo, so the database
        // that the container env names (POSTGRES_DB=postgres) stays empty.
        if ($database instanceof ServiceDatabase && $database->service?->service_type === 'odoo') {
            $payload['dump_all'] = true;
        }

        $databaseBackup = ScheduledDatabaseBackup::create($payload);
        auditLog('ui.database.backup_schedule_created', [
            'team_id' => $database->team()?->id,
            'database_uuid' => $database->uuid,
            'database_name' => $database->name,
            'backup_uuid' => $databaseBackup->uuid,
            'frequency' => $databaseBackup->frequency,
            'save_s3' => (bool) $databaseBackup->save_s3,
        ]);

        return $databaseBackup;
    }
}
