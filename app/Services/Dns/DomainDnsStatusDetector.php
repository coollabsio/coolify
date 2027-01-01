<?php

namespace App\Services\Dns;

use App\Enums\DomainDnsStatus;
use App\Models\IntegrationToken;
use App\Support\DomainConnect\CloudflareDomainConnect;
use Illuminate\Support\Facades\Cache;
use InvalidArgumentException;
use Throwable;

/**
 * The DNS status of a domain for a team (decision 0019, amendment of 2026-12-16): the zones and tokens of the team
 * decide Automatic and Automatic DNS off; otherwise the NS records of the domain's zone tell whether a supported
 * provider serves it. Only the DNS servers of the instance settings are asked, and only for the domain and its
 * parents up to the registered domain.
 */
class DomainDnsStatusDetector
{
    public const CACHE_SECONDS = 3600;

    public function __construct(private DnsRecordManager $records) {}

    /**
     * Pass the team of the resource that uses the hostname, never the session team.
     *
     * @return array{status: DomainDnsStatus, provider: ?string}
     */
    public function detect(int $teamId, string $hostname): array
    {
        $hostname = strtolower(rtrim($hostname, '.'));
        $zones = $this->records->findZones($teamId, $hostname);
        if ($zones->isNotEmpty()) {
            $token = $zones->first()->integrationToken;
            $automatic = $zones->count() === 1 && $token->automaticDnsEnabled();

            return [
                'status' => $automatic ? DomainDnsStatus::Automatic : DomainDnsStatus::AutomaticOff,
                'provider' => $zones->count() === 1 ? $token->providerName() : null,
            ];
        }

        $provider = $this->nameServerProvider($hostname);

        return $provider === null
            ? ['status' => DomainDnsStatus::Manual, 'provider' => null]
            : ['status' => DomainDnsStatus::NotConnected, 'provider' => IntegrationToken::PROVIDER_NAMES[$provider]];
    }

    /** The key of the supported provider whose name servers serve the zone of the hostname, or null. */
    private function nameServerProvider(string $hostname): ?string
    {
        $hostname = str_starts_with($hostname, '*.') ? substr($hostname, 2) : $hostname;
        if (filter_var($hostname, FILTER_VALIDATE_DOMAIN, FILTER_FLAG_HOSTNAME) === false || str_ends_with($hostname, '.sslip.io')) {
            return null;
        }

        $provider = Cache::remember("domain-dns-name-servers:{$hostname}", self::CACHE_SECONDS, function () use ($hostname): string {
            $nameServers = $this->nameServers($hostname);
            foreach (DnsRecordManager::PROVIDER_APIS as $key => $api) {
                if (collect($nameServers)->contains(fn (string $nameServer): bool => $api::isNameServer($nameServer))) {
                    return $key;
                }
            }

            return '';
        });

        return $provider === '' ? null : $provider;
    }

    /**
     * The NS names of the closest zone: the first of the hostname and its parents, up to the registered domain,
     * that has NS records. Empty when no name has them or a query fails.
     *
     * @return list<string>
     */
    private function nameServers(string $hostname): array
    {
        try {
            $registered = CloudflareDomainConnect::splitHostname($hostname)['domain'];
        } catch (InvalidArgumentException) {
            return [];
        }
        $resolvers = str((string) data_get(instanceSettings(), 'custom_dns_servers'))->explode(',')
            ->map(fn (string $server): string => trim($server))->filter()->values();

        for ($name = $hostname; ; $name = substr($name, strpos($name, '.') + 1)) {
            $answer = $this->queryNameServers($resolvers->all(), $name);
            if ($answer === null) {
                return [];
            }
            if ($answer !== []) {
                return $answer;
            }
            if ($name === $registered || ! str_contains($name, '.')) {
                return [];
            }
        }
    }

    /**
     * The NS records of one name from the first resolver that answers. Null when no resolver answers.
     *
     * @param  list<string>  $resolvers
     * @return list<string>|null
     */
    private function queryNameServers(array $resolvers, string $name): ?array
    {
        foreach ($resolvers as $resolver) {
            try {
                $records = queryDnsServer($resolver, $name, DnsResolver::TYPE_NS, 3);
            } catch (Throwable) {
                continue;
            }
            if ($records !== false) {
                return collect($records)->map(fn (DnsRecord $record): string => $record->getData())->values()->all();
            }
        }

        return null;
    }
}
