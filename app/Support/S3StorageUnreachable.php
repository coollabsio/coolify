<?php

namespace App\Support;

use RuntimeException;

/**
 * The server cannot open a connection to the S3 storage. The message is safe to show to the user.
 */
class S3StorageUnreachable extends RuntimeException {}
