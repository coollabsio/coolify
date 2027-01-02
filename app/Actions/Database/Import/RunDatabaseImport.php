<?php

namespace App\Actions\Database\Import;

use App\Actions\Database\StartDatabaseImport;
use App\Models\Server;
use App\Support\DatabaseImport\DatabaseImportException;
use App\Support\DatabaseImport\DatabaseImportSource;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;

/**
 * "Restore from file" and "Restore from storage" of the import form (ImportForm::runImport() and restoreFromS3()).
 * Livewire ImportForm and Web\Database\DatabaseImportController use this action. The caller confirms the password
 * and authorizes `update`; StartDatabaseImport validates the source again.
 */
class RunDatabaseImport
{
    use AsAction;

    /**
     * Starts the import for the team of the database and writes the audit log. Messages for the user are
     * DatabaseImportExceptions.
     *
     * @throws DatabaseImportException
     */
    public function handle(Model $resource, DatabaseImportSource $source): Activity
    {
        if ($source->type !== 'upload') {
            DatabaseImportUpload::discard($resource);
        }

        $team = $resource->team();
        $activity = StartDatabaseImport::run($resource, $source, (int) $team?->id);

        auditLog($source->type === 's3' ? 'ui.database.restore_started' : 'ui.database.import_started', [
            'team_id' => $team?->id,
            'database_uuid' => $resource->uuid,
            'database_name' => $resource->name,
            'source' => match ($source->type) {
                's3' => 's3',
                's3-upload' => 's3_upload',
                default => 'file',
            },
            'replace_existing' => $source->replaceExisting,
            'postgres_database' => $source->postgresDatabase,
            'create_database' => $source->createDatabase,
            ...($source->type === 's3' ? ['storage_id' => (int) $source->s3StorageUuid] : []),
        ]);

        return $activity;
    }

    /**
     * @throws DatabaseImportException
     */
    public static function assertContainer(string $container): void
    {
        if (! ValidationPatterns::isValidContainerName($container)) {
            throw new DatabaseImportException('Invalid container name.');
        }
    }

    /**
     * @throws DatabaseImportException
     */
    public static function assertServer(?Server $server): void
    {
        if (! $server) {
            throw new DatabaseImportException('Server not found. Please refresh the page.');
        }
    }
}
