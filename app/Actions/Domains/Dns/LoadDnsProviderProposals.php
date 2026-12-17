<?php

namespace App\Actions\Domains\Dns;

use App\Actions\Domains\DomainDnsTarget;
use App\Models\DnsProviderZone;
use App\Models\ManagedDnsRecord;
use App\Services\Dns\CloudflareDnsProvider;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The zones of the connected DNS providers (of the resource team) that can manage the hostnames of the domains:
 * one proposal per hostname and zone, with the record target and whether Coolify already manages the record.
 */
class LoadDnsProviderProposals
{
    use AsAction;

    /**
     * @param  array<int, string>|null  $hostnames  null: all hostnames of the domains
     * @return array<int, array{hostname: string, zone_id: int, zone: string, credential: string, target: ?string, managed: bool}>
     */
    public function handle(DomainDnsTarget $target, ?array $hostnames = null): array
    {
        $provider = app(CloudflareDnsProvider::class);
        $hostnames ??= DomainHostnames::all($target);
        $teamId = $target->dnsTeamId();
        $content = $target->serverDnsAddresses()->recordContent();
        $managed = ManagedDnsRecord::query()->where('team_id', $teamId)->whereIn('name', $hostnames)->pluck('id', 'name');

        return collect($hostnames)->flatMap(fn (string $hostname) => $provider->findZones($teamId, $hostname)
            ->map(fn (DnsProviderZone $zone) => [
                'hostname' => $hostname, 'zone_id' => $zone->id, 'zone' => $zone->name,
                'credential' => $zone->integrationToken->name, 'target' => $content,
                'managed' => $managed->has($hostname),
            ])->all())->values()->all();
    }

    /**
     * Zone of the resource team. With a hostname, only a zone that manages that hostname.
     */
    public static function findTeamZone(DomainDnsTarget $target, int $zoneId, ?string $hostname = null): ?DnsProviderZone
    {
        if ($hostname !== null) {
            return app(CloudflareDnsProvider::class)->findZones($target->dnsTeamId(), $hostname)->firstWhere('id', $zoneId);
        }

        return DnsProviderZone::query()->whereKey($zoneId)
            ->whereHas('integrationToken', fn ($query) => $query->where('team_id', $target->dnsTeamId()))->first();
    }
}
