<?php

namespace App\Exceptions;

use RuntimeException;

/**
 * The target instance did not tell whether it took over a transferred server, so both instances could manage it.
 */
class UnconfirmedTransferException extends RuntimeException
{
    public function __construct(string $reason, string $targetUrl, string $serverUuid)
    {
        parent::__construct(
            "{$reason} This instance could not ask {$targetUrl} whether it imported the server. ".
            "Check the server on the target. If the target manages it, call POST /api/v1/servers/{$serverUuid}/transfer/complete on this instance. ".
            'If not, transfer again.'
        );
    }
}
