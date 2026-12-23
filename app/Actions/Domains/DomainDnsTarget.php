<?php

namespace App\Actions\Domains;

use App\Models\Server;
use App\Services\Dns\ServerDnsAddresses;
use Illuminate\Database\Eloquent\Model;

/**
 * The domains of one application or service, as the DNS actions (app/Actions/Domains/Dns) use them:
 * ApplicationDomains and ServiceDomains.
 */
interface DomainDnsTarget
{
    /** The application or service whose domains these are (the resource that `update` is authorized on). */
    public function dnsResource(): Model;

    /**
     * Team of the resource. The session team can differ: a user can switch teams in another tab while a page stays open.
     */
    public function dnsTeamId(): int;

    public function dnsTargetServer(): ?Server;

    public function serverDnsAddresses(): ServerDnsAddresses;

    public function serverIp(): ?string;

    /**
     * The domain rows (built on the server from the stored domains): url, dns_status, is_suggested, ...
     *
     * @return array<int, array<string, mixed>>
     */
    public function domainRows(): array;

    /** The application or service application that owns the hostname. */
    public function dnsResourceForHostname(string $hostname): ?Model;

    /**
     * Service domains can share a hostname across several service applications; each of them references the record.
     *
     * @return array<int, Model>
     */
    public function otherDnsResourcesForHostname(string $hostname): array;

    /**
     * Sets the DNS status of the rows of the hostnames and stores the statuses.
     *
     * @param  array<int, string>  $hostnames  lower-case hostnames
     */
    public function markDnsStatus(array $hostnames, string $status, string $message): void;
}
