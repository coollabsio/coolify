<?php

namespace App\Support;

use League\Flysystem\FilesystemException;
use RuntimeException;

/**
 * The ssh client could not connect, log in, or keep the SFTP connection.
 */
class SftpConnectionFailed extends RuntimeException implements FilesystemException {}
