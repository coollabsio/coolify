<?php

namespace App\Actions\Database\Import;

use App\Actions\Database\StartDatabaseImport;
use App\Models\S3Storage;
use App\Support\DatabaseImport\DatabaseImportException;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Check file" of a backup in a storage (ImportForm::checkS3File()). Livewire ImportForm and
 * Web\Database\DatabaseImportController use this action. The caller authorizes `update`.
 */
class CheckDatabaseImportS3File
{
    use AsAction;

    /**
     * The size in bytes of the file in a storage of the team of the database. Messages for the user are
     * DatabaseImportExceptions; a missing storage (ModelNotFoundException) or a failed connection throws its own error.
     *
     * @throws DatabaseImportException
     */
    public function handle(Model $resource, ?int $storageId, string $s3Path): int
    {
        if (! $storageId) {
            throw new DatabaseImportException('Please select a storage.');
        }

        if (blank($s3Path)) {
            throw new DatabaseImportException('Please provide a file path.');
        }

        $cleanPath = ltrim($s3Path, '/');

        // Validated early: the key goes into commands later.
        if (! self::isSafePath($cleanPath)) {
            throw new DatabaseImportException('Invalid file path. Path must contain only safe characters (alphanumerics, dots, dashes, underscores, slashes).');
        }

        if (! StartDatabaseImport::allowsSourcePath($resource, $cleanPath)) {
            throw new DatabaseImportException(StartDatabaseImport::OWN_BACKUPS_ONLY_MESSAGE);
        }

        $s3Storage = S3Storage::ownedByCurrentTeamAPI((int) $resource->team()?->id)->findOrFail($storageId);

        if ($s3Storage->isS3() && ! self::isValidBucketName($s3Storage->bucket)) {
            throw new DatabaseImportException('Invalid S3 bucket name. Bucket name must contain only letters, numbers, dots, and dashes, and must follow S3 bucket naming rules.');
        }

        // Before testConnection(), which saves the host key of an SFTP storage in memory only.
        $disk = $s3Storage->filesystem();
        $s3Storage->testConnection();

        if (! $disk->exists($cleanPath)) {
            throw new DatabaseImportException('File not found in the storage. Please check the path.');
        }

        return (int) $disk->size($cleanPath);
    }

    public static function isValidBucketName(string $bucket): bool
    {
        return ValidationPatterns::isValidS3BucketName($bucket);
    }

    /**
     * A key of alphanumerics, dots, dashes, underscores, slashes, spaces, plus, equals, and at signs, without
     * traversal or shell metacharacters.
     */
    public static function isSafePath(string $path): bool
    {
        if (empty($path)) {
            return false;
        }

        foreach (CheckDatabaseImportServerFile::DANGEROUS_PATTERNS as $pattern) {
            if (str_contains($path, $pattern)) {
                return false;
            }
        }

        return preg_match('/^[a-zA-Z0-9.\-_\/\s+@=]+$/', $path) === 1;
    }
}
