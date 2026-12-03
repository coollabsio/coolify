<?php

namespace App\Support;

use League\Flysystem\Config;
use League\Flysystem\DirectoryAttributes;
use League\Flysystem\FileAttributes;
use League\Flysystem\FilesystemAdapter;
use League\Flysystem\PathPrefixer;
use League\Flysystem\UnableToCheckExistence;
use League\Flysystem\UnableToCopyFile;
use League\Flysystem\UnableToCreateDirectory;
use League\Flysystem\UnableToDeleteDirectory;
use League\Flysystem\UnableToDeleteFile;
use League\Flysystem\UnableToListContents;
use League\Flysystem\UnableToMoveFile;
use League\Flysystem\UnableToReadFile;
use League\Flysystem\UnableToRetrieveMetadata;
use League\Flysystem\UnableToSetVisibility;
use League\Flysystem\UnableToWriteFile;
use RuntimeException;
use Throwable;

/**
 * The SFTP adapter of backup storages, on the OpenSSH client (see SftpConnection). Downloads write straight to the
 * destination stream instead of a temporary copy of the whole file.
 */
class SftpFilesystemAdapter implements DeletesEmptyDirectories, FilesystemAdapter, StreamsDownloads
{
    private PathPrefixer $prefixer;

    /**
     * @param  string  $root  The base directory: absolute with a leading slash, else relative to the login directory.
     */
    public function __construct(private SftpConnection $connection, string $root)
    {
        $this->prefixer = new PathPrefixer($root);
    }

    public function fileExists(string $path): bool
    {
        try {
            return ($this->connection->stat($this->location($path))['type'] ?? null) === 'file';
        } catch (Throwable $exception) {
            throw UnableToCheckExistence::forLocation($path, $exception);
        }
    }

    public function directoryExists(string $path): bool
    {
        try {
            return ($this->connection->stat($this->location($path))['type'] ?? null) === 'directory';
        } catch (Throwable $exception) {
            throw UnableToCheckExistence::forLocation($path, $exception);
        }
    }

    public function write(string $path, string $contents, Config $config): void
    {
        $stream = fopen('php://temp', 'w+b');
        fwrite($stream, $contents);
        rewind($stream);

        try {
            $this->writeStream($path, $stream, $config);
        } finally {
            fclose($stream);
        }
    }

    /**
     * The error has the SFTP status of the server, for example "SSH_FX_PERMISSION_DENIED".
     */
    public function writeStream(string $path, $contents, Config $config): void
    {
        $location = $this->location($path);

        try {
            $this->makeDirectory(dirname($location));
            $this->connection->upload($location, $contents);
        } catch (Throwable $exception) {
            throw UnableToWriteFile::atLocation($path, $exception->getMessage(), $exception);
        }
    }

    public function read(string $path): string
    {
        $stream = $this->readStream($path);

        try {
            return (string) stream_get_contents($stream);
        } finally {
            fclose($stream);
        }
    }

    public function readStream(string $path)
    {
        $stream = fopen('php://temp', 'w+b');

        try {
            $this->download($path, $stream, PHP_INT_MAX);
        } catch (Throwable $exception) {
            fclose($stream);

            throw $exception;
        }
        rewind($stream);

        return $stream;
    }

    /**
     * Reads at most `$maxBytes` bytes, so a file that grew since its size was read cannot overrun the response.
     */
    public function download(string $path, $destination, int $maxBytes): void
    {
        try {
            $this->connection->download($this->location($path), function (string $chunk) use ($destination): void {
                fwrite($destination, $chunk);
            }, $maxBytes);
        } catch (Throwable $exception) {
            throw UnableToReadFile::fromLocation($path, $exception->getMessage(), $exception);
        }
    }

    /**
     * A file that is gone already counts as deleted.
     */
    public function delete(string $path): void
    {
        try {
            $this->connection->remove($this->location($path));
        } catch (SftpRequestFailed $exception) {
            if (! $exception->isNotFound()) {
                throw UnableToDeleteFile::atLocation($path, $exception->getMessage(), $exception);
            }
        } catch (Throwable $exception) {
            throw UnableToDeleteFile::atLocation($path, $exception->getMessage(), $exception);
        }
    }

    public function deleteDirectory(string $path): void
    {
        try {
            $this->deleteTree($this->location($path));
        } catch (Throwable $exception) {
            throw UnableToDeleteDirectory::atLocation($path, $exception->getMessage(), $exception);
        }
    }

    /**
     * RMDIR, which the server refuses for a directory that is not empty. deleteDirectory() deletes the content first.
     */
    public function deleteEmptyDirectory(string $path): bool
    {
        try {
            $this->connection->removeDirectory($this->location($path));

            return true;
        } catch (SftpRequestFailed) {
            return false;
        }
    }

    public function createDirectory(string $path, Config $config): void
    {
        try {
            $this->makeDirectory($this->location($path));
        } catch (Throwable $exception) {
            throw UnableToCreateDirectory::atLocation($path, $exception->getMessage(), $exception);
        }
    }

    /**
     * Creates the base directory with its parents, as rclone does before the first upload.
     */
    public function createRootDirectory(string $root): void
    {
        try {
            $this->makeDirectory($root);
        } catch (Throwable $exception) {
            throw UnableToCreateDirectory::atLocation($root, $exception->getMessage(), $exception);
        }
    }

    public function setVisibility(string $path, string $visibility): void
    {
        throw UnableToSetVisibility::atLocation($path, 'SFTP storages do not support visibility.');
    }

    public function visibility(string $path): FileAttributes
    {
        throw UnableToRetrieveMetadata::visibility($path, 'SFTP storages do not support visibility.');
    }

    public function mimeType(string $path): FileAttributes
    {
        throw UnableToRetrieveMetadata::mimeType($path, 'SFTP storages do not return MIME types.');
    }

    public function lastModified(string $path): FileAttributes
    {
        $modified = $this->fileStat($path, FileAttributes::ATTRIBUTE_LAST_MODIFIED)['modified'];
        if ($modified === null) {
            throw UnableToRetrieveMetadata::lastModified($path, 'The server does not return the modification time.');
        }

        return new FileAttributes($path, lastModified: $modified);
    }

    public function fileSize(string $path): FileAttributes
    {
        $size = $this->fileStat($path, FileAttributes::ATTRIBUTE_FILE_SIZE)['size'];
        if ($size === null) {
            throw UnableToRetrieveMetadata::fileSize($path, 'The server does not return the file size.');
        }

        return new FileAttributes($path, fileSize: $size);
    }

    public function listContents(string $path, bool $deep): iterable
    {
        try {
            $entries = $this->connection->listDirectory($this->location($path));
        } catch (SftpRequestFailed $exception) {
            // A directory that does not exist yet has no files. The first upload creates it.
            if ($exception->isNotFound()) {
                return;
            }

            throw UnableToListContents::atLocation($path, $deep, $exception);
        } catch (Throwable $exception) {
            throw UnableToListContents::atLocation($path, $deep, $exception);
        }

        $prefix = trim($path, '/');
        foreach ($entries as $name => $entry) {
            $location = ltrim($prefix.'/'.$name, '/');
            if ($entry['type'] === 'directory') {
                yield new DirectoryAttributes($location, lastModified: $entry['modified']);
                if ($deep) {
                    yield from $this->listContents($location, true);
                }
            } else {
                yield new FileAttributes($location, $entry['size'], lastModified: $entry['modified']);
            }
        }
    }

    public function move(string $source, string $destination, Config $config): void
    {
        $target = $this->location($destination);

        try {
            $this->makeDirectory(dirname($target));
            $this->connection->rename($this->location($source), $target);
        } catch (Throwable $exception) {
            throw UnableToMoveFile::fromLocationTo($source, $destination, $exception);
        }
    }

    public function copy(string $source, string $destination, Config $config): void
    {
        throw UnableToCopyFile::fromLocationTo($source, $destination, new RuntimeException('SFTP storages do not support copies.'));
    }

    /**
     * The host key that the server presented, as "<key type> <base64>".
     */
    public function presentedHostKey(): ?string
    {
        return $this->connection->presentedHostKey();
    }

    /**
     * The path on the server. "." is the login directory: SFTP servers refuse an empty path.
     */
    private function location(string $path): string
    {
        $location = $this->prefixer->prefixPath(trim($path, '/'));
        $location = $location === '/' ? $location : rtrim($location, '/');

        return $location === '' ? '.' : $location;
    }

    /**
     * @return array{type: 'file'|'directory'|'other', size: int|null, modified: int|null}
     */
    private function fileStat(string $path, string $type): array
    {
        try {
            $stat = $this->connection->stat($this->location($path));
        } catch (Throwable $exception) {
            throw UnableToRetrieveMetadata::create($path, $type, $exception->getMessage(), $exception);
        }
        if ($stat === null || $stat['type'] !== 'file') {
            throw UnableToRetrieveMetadata::create($path, $type, 'The file does not exist.');
        }

        return $stat;
    }

    /**
     * Creates the directory and its parents. "" and "." are the login directory, which exists.
     */
    private function makeDirectory(string $directory): void
    {
        $directory = rtrim($directory, '/');
        if ($directory === '' || $directory === '.') {
            return;
        }
        $type = $this->connection->stat($directory)['type'] ?? null;
        if ($type === 'directory') {
            return;
        }
        if ($type !== null) {
            throw new RuntimeException("\"{$directory}\" exists and is not a directory.");
        }
        $this->makeDirectory(dirname($directory));

        try {
            $this->connection->makeDirectory($directory);
        } catch (SftpRequestFailed $exception) {
            // Another upload can create the directory at the same time.
            if (($this->connection->stat($directory)['type'] ?? null) !== 'directory') {
                throw $exception;
            }
        }
    }

    private function deleteTree(string $directory): void
    {
        foreach ($this->connection->listDirectory($directory) as $name => $entry) {
            $location = rtrim($directory, '/').'/'.$name;
            if ($entry['type'] === 'directory') {
                $this->deleteTree($location);
            } else {
                $this->connection->remove($location);
            }
        }
        $this->connection->removeDirectory($directory);
    }
}
