<?php

namespace App\Services\Dns\Providers;

use RuntimeException;
use Throwable;

/**
 * A type change failed after the provider deleted the old record, and the old record was created again with a new id.
 */
class DnsRecordRestoredException extends RuntimeException
{
    public function __construct(string $message, public readonly string $restoredRecordId, ?Throwable $previous = null)
    {
        parent::__construct($message, 0, $previous);
    }
}
