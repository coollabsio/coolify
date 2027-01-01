<?php

namespace App\Services\Dns;

/**
 * A single parsed DNS record: an address (A or AAAA), or a name server (NS).
 */
final class DnsRecord
{
    public function __construct(
        private readonly string $type,
        private readonly string $data,
    ) {}

    public function getType(): string
    {
        return $this->type;
    }

    public function getData(): string
    {
        return $this->data;
    }
}
