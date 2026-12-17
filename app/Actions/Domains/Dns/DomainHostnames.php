<?php

namespace App\Actions\Domains\Dns;

use App\Actions\Domains\DomainDnsTarget;
use App\Support\DnsRecordHints;

/**
 * The hostnames of the domains of an application or service, and the DNS records they still need (the DNS entries
 * dialog of the Domains pages).
 */
final class DomainHostnames
{
    /**
     * Unique hostnames from domain rows and optional form inputs, sorted.
     *
     * @param  bool  $onlyNeedingDns  When true, skip hosts whose DNS status is already ok.
     * @param  array<int, string>  $candidates  Domains typed into a form (the new or edited domain).
     * @return array<int, string>
     */
    public static function all(DomainDnsTarget $target, bool $onlyNeedingDns = false, array $candidates = []): array
    {
        $hosts = [];
        $workingHosts = [];

        foreach ($target->domainRows() as $row) {
            $url = $row['url'] ?? null;
            if (! is_string($url) || $url === '') {
                continue;
            }
            $host = parse_url($url, PHP_URL_HOST);
            if (! is_string($host) || $host === '') {
                continue;
            }
            $host = strtolower($host);

            // Working configured domains: DNS already points at this server.
            if (($row['dns_status'] ?? null) === 'ok' && ! ($row['is_suggested'] ?? false)) {
                $workingHosts[$host] = true;
            }

            $hosts[] = $host;
        }

        foreach ($candidates as $candidate) {
            $candidate = self::normalizeHostnameInput($candidate);
            if ($candidate !== '') {
                $hosts[] = strtolower($candidate);
            }
        }

        $hosts = array_values(array_unique(array_filter($hosts)));

        if ($onlyNeedingDns) {
            $hosts = array_values(array_filter($hosts, fn (string $host) => ! isset($workingHosts[$host])));
        }

        sort($hosts);

        return $hosts;
    }

    /**
     * DNS records for hosts that still need attention (not already resolving correctly).
     *
     * @param  array<int, string>  $candidates
     * @return array<int, array{type: string, name: string, value: string}>
     */
    public static function recordHints(DomainDnsTarget $target, array $candidates = []): array
    {
        [$ipv4, $ipv6] = $target->serverDnsAddresses()->addresses();

        return DnsRecordHints::forHostnames(self::all($target, true, $candidates), $ipv4, $ipv6);
    }

    /**
     * Whether the hostname belongs to a domain row of the resource. The rows are built on the server; form inputs
     * such as the new or edited domain are not trusted.
     */
    public static function isOfResource(DomainDnsTarget $target, string $hostname): bool
    {
        return collect($target->domainRows())->contains(function (array $row) use ($hostname): bool {
            $rowHostname = parse_url((string) ($row['url'] ?? ''), PHP_URL_HOST);

            return is_string($rowHostname) && strtolower($rowHostname) === strtolower($hostname);
        });
    }

    public static function normalizeHostnameInput(string $hostname): string
    {
        $hostname = trim($hostname);
        $hostname = preg_replace('#^https?://#i', '', $hostname) ?? $hostname;
        $hostname = explode('/', $hostname)[0] ?? $hostname;
        $hostname = explode(':', $hostname)[0] ?? $hostname;

        return rtrim($hostname, '.');
    }
}
