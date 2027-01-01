<?php

namespace App\Exceptions;

use RuntimeException;

class StaleDnsRecordContentException extends RuntimeException
{
    public function __construct(string $hostname, string $content)
    {
        parent::__construct("{$content} is no longer an address of the server for {$hostname}.");
    }
}
