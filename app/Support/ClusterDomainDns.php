<?php

namespace App\Support;

use App\Enums\DomainDnsStatus;
use App\Models\NodeWorkload;
use App\Services\Dns\DomainDnsStatusDetector;
use App\Services\Dns\NodeWorkloadDnsRecords;

/**
 * The managed DNS records of the domains of a cluster application (decision 0019), for both UIs: Livewire
 * Project\ClusterApplication\DomainDns and Sections\ClusterDomainsSection (Svelte). Zones, tokens, and records come from the
 * team of the workload. The caller authorizes: `view` to read, `update` to create records.
 */
final class ClusterDomainDns
{
    /**
     * A row for each hostname that needs DNS records. Generated sslip.io domains resolve by themselves.
     *
     * @return array{addresses: list<string>, rows: list<array{hostname: string, zones: list<array{id: int, zone: string, credential: string, automatic: bool}>, records: list<array{type: string, content: string, owned: bool}>, missing: list<string>, problem: ?string, status: string, dns: array{status: DomainDnsStatus, provider: ?string}}>}
     */
    public static function data(NodeWorkload $workload): array
    {
        ['addresses' => $addresses, 'hostnames' => $hostnames] = app(NodeWorkloadDnsRecords::class)->status($workload);
        $detector = app(DomainDnsStatusDetector::class);

        return [
            'addresses' => $addresses,
            'rows' => collect($hostnames)
                ->reject(fn (array $row): bool => str_ends_with($row['hostname'], '.sslip.io'))
                ->map(fn (array $row): array => [
                    ...$row,
                    'status' => self::status($row, $addresses),
                    'dns' => $detector->detect((int) $workload->team_id, $row['hostname']),
                ])
                ->values()
                ->all(),
        ];
    }

    /**
     * Creates the missing records of one hostname in one of the zones that manage it.
     *
     * @return array{type: 'success'|'error', message: string}
     */
    public static function createRecords(NodeWorkload $workload, string $hostname, int $zoneId): array
    {
        $workload->refresh();
        $hostname = strtolower($hostname);
        $records = app(NodeWorkloadDnsRecords::class);
        $zone = in_array($hostname, $workload->dnsHostnames(), true)
            ? $records->zones($workload, $hostname)->firstWhere('id', $zoneId)
            : null;
        if ($zone === null) {
            return ['type' => 'error', 'message' => 'No connected DNS provider of the team manages this domain.'];
        }
        $problem = $records->create($workload, $hostname, $zone);

        return $problem === null
            ? ['type' => 'success', 'message' => "DNS records created for {$hostname}."]
            : ['type' => 'error', 'message' => $problem];
    }

    /**
     * @param  array{zones: list<array{automatic: bool}>, missing: list<string>, problem: ?string}  $row
     * @param  list<string>  $addresses
     */
    private static function status(array $row, array $addresses): string
    {
        return match (true) {
            $row['zones'] === [] => 'Manual',
            filled($row['problem']) => 'Failed',
            $addresses !== [] && $row['missing'] === [] => 'Managed',
            count($row['zones']) > 1 => 'Choose a provider',
            $row['zones'][0]['automatic'] && $addresses !== [] => 'Pending',
            default => 'Not created',
        };
    }
}
