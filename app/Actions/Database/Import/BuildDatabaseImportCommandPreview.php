<?php

namespace App\Actions\Database\Import;

use App\Support\DatabaseImport\DatabaseImportCommandBuilder;
use App\Support\DatabaseImport\DatabaseImportSource;
use Illuminate\Database\Eloquent\Model;
use InvalidArgumentException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Import command" of the import form: the exact script the import runs, so the confirmation matches the
 * restore (ImportForm::refreshRestoreCommandText()). Livewire ImportForm and Web\Database\DatabaseImportController
 * use this action. The caller authorizes `view`.
 */
class BuildDatabaseImportCommandPreview
{
    use AsAction;

    public function __construct(private readonly DatabaseImportCommandBuilder $commands) {}

    /**
     * The options of $options (its type and path are ignored). Empty for an unsupported database or invalid options.
     */
    public function handle(?Model $resource, DatabaseImportSource $options): string
    {
        try {
            return $resource && $this->commands->supports($resource)
                ? $this->commands->buildRestoreCommand($resource, '<temp_backup_file>', $options->dumpAll, $options->replaceExisting, $options->keepOwners, $options->sqliteDatabase, $options->restoreMysqlUsers, $options->postgresDatabase, $options->createDatabase)
                : '';
        } catch (InvalidArgumentException) {
            return '';
        }
    }
}
