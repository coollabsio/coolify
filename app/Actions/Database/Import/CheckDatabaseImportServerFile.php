<?php

namespace App\Actions\Database\Import;

use App\Actions\Database\StartDatabaseImport;
use App\Models\Server;
use App\Support\DatabaseImport\DatabaseImportException;
use Closure;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Check file" of a server path in the import form (ImportForm::checkFile()). Livewire ImportForm and
 * Web\Database\DatabaseImportController use this action. The caller authorizes `update`.
 */
class CheckDatabaseImportServerFile
{
    use AsAction;

    /** Shell metacharacters and traversal that a server path or S3 key must not contain. */
    public const DANGEROUS_PATTERNS = ['..', '$(', '`', '|', ';', '&', '>', '<', "\n", "\r", "\0", "'", '"', '\\'];

    /**
     * Checks that the file exists on the server of the database, then deletes an earlier upload that was not
     * imported. Messages for the user are DatabaseImportExceptions; a failed SSH command throws its own error.
     *
     * @param  (Closure(string): bool)|null  $fileExists  the existence check (default: `ls -l` on the server)
     *
     * @throws DatabaseImportException
     */
    public function handle(Model $resource, string $path, ?Server $server, ?Closure $fileExists = null): void
    {
        if (! self::isSafePath($path)) {
            throw new DatabaseImportException('Invalid file path. Path must be absolute and contain only safe characters (alphanumerics, dots, dashes, underscores, slashes).');
        }

        if (! StartDatabaseImport::allowsSourcePath($resource, $path)) {
            throw new DatabaseImportException(StartDatabaseImport::OWN_BACKUPS_ONLY_MESSAGE);
        }

        if (! $server) {
            throw new DatabaseImportException('Server not found. Please refresh the page.');
        }

        $exists = $fileExists ? $fileExists($path) : self::fileExists($server, $path);
        if (! $exists) {
            throw new DatabaseImportException('The file does not exist or has been deleted.');
        }

        DatabaseImportUpload::discard($resource);
    }

    public static function fileExists(Server $server, string $path): bool
    {
        $escapedPath = escapeshellarg($path);

        return filled(instant_remote_process(["ls -l {$escapedPath}"], $server, throwError: false));
    }

    /**
     * An absolute path of alphanumerics, dots, dashes, underscores, slashes, and spaces, without traversal or
     * shell metacharacters.
     */
    public static function isSafePath(string $path): bool
    {
        if (! str_starts_with($path, '/')) {
            return false;
        }

        foreach (self::DANGEROUS_PATTERNS as $pattern) {
            if (str_contains($path, $pattern)) {
                return false;
            }
        }

        return preg_match('/^[a-zA-Z0-9.\-_\/\s]+$/', $path) === 1;
    }
}
