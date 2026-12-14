<?php

namespace App\Services\TrustedPublishers;

use RuntimeException;

/**
 * A refused token exchange. The message is safe to show to the client; the detail goes only to the audit log.
 */
class TrustedPublisherException extends RuntimeException
{
    public function __construct(
        string $message,
        public readonly string $reason,
        public readonly ?string $issuer = null,
        public readonly ?string $detail = null,
    ) {
        parent::__construct($message);
    }
}
