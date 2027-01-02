<?php

namespace App\Exceptions;

use RuntimeException;

/**
 * A command on a server failed, or the server does not answer. The code is the exit code.
 */
class RemoteCommandException extends RuntimeException {}
