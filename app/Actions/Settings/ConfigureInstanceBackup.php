<?php

namespace App\Actions\Settings;

use App\Models\ScheduledDatabaseBackup;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Configure backup" of the instance backup page: registers the Coolify database (coolify-db on the instance server)
 * as the instance database (id 0) and gives it a daily backup schedule. Livewire\SettingsBackup and its Svelte version
 * (Web\Settings\BackupController) use this action. The caller authorizes `update` on the instance settings.
 */
class ConfigureInstanceBackup
{
    use AsAction;

    public function handle(): ScheduledDatabaseBackup
    {
        $database = StandalonePostgresql::find(0);
        if (! $database) {
            $server = Server::findOrFail(0);
            $out = instant_remote_process(['docker inspect coolify-db'], $server);
            $envs = format_docker_envs_to_json($out);
            $database = new StandalonePostgresql;
            $database->forceFill([
                'id' => 0,
                'name' => 'coolify-db',
                'description' => 'Coolify database',
                'postgres_user' => $envs['POSTGRES_USER'],
                'postgres_password' => $envs['POSTGRES_PASSWORD'],
                'postgres_db' => $envs['POSTGRES_DB'],
                'status' => 'running',
                'destination_type' => StandaloneDocker::class,
                'destination_id' => 0,
            ]);
            $database->save();
        }
        $backup = $database->scheduledBackups()->first()
            ?? ScheduledDatabaseBackup::create([
                'enabled' => true,
                'save_s3' => false,
                'frequency' => '0 0 * * *',
                'database_id' => $database->id,
                'database_type' => StandalonePostgresql::class,
                'team_id' => 0,
            ]);
        $wasRecentlyCreated = $backup->wasRecentlyCreated;
        $database->refresh();
        $backup->refresh();
        if ($wasRecentlyCreated) {
            auditLog('ui.database.backup_schedule_created', [
                'team_id' => $backup->team_id,
                'database_uuid' => $database->uuid,
                'database_name' => $database->name,
                'backup_uuid' => $backup->uuid,
                'frequency' => $backup->frequency,
                'save_s3' => (bool) $backup->save_s3,
            ]);
        }

        return $backup;
    }

    /**
     * What mount() of the page does: the instance database always counts as running, and its schedule is turned off
     * while the instance server is not functional. Returns the schedule, or null without the instance database.
     */
    public static function syncState(Server $server, ?StandalonePostgresql $database): ?ScheduledDatabaseBackup
    {
        if (! $database) {
            return null;
        }
        if ($database->status !== 'running') {
            $database->status = 'running';
            $database->save();
        }
        $backup = $database->scheduledBackups->first();
        if ($backup && ! $server->isFunctional()) {
            $backup->enabled = false;
            $backup->save();
        }

        return $backup;
    }
}
