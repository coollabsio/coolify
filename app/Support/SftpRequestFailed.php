<?php

namespace App\Support;

use League\Flysystem\FilesystemException;
use RuntimeException;

/**
 * The SFTP server refused a request, for example with SSH_FX_PERMISSION_DENIED.
 */
class SftpRequestFailed extends RuntimeException implements FilesystemException
{
    public function __construct(public readonly int $status, string $message)
    {
        parent::__construct($message);
    }

    public function isNotFound(): bool
    {
        return $this->status === SftpConnection::STATUS_NO_SUCH_FILE;
    }
}
