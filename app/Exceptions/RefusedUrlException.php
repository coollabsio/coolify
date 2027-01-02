<?php

namespace App\Exceptions;

use RuntimeException;

/**
 * A request cannot go to this address: the URL is not valid, its host has no address, or the address is not allowed.
 */
class RefusedUrlException extends RuntimeException {}
