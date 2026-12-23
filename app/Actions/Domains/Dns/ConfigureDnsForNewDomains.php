<?php

namespace App\Actions\Domains\Dns;

use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Jobs\ConfigureDnsRecordJob;
use App\Services\Dns\ResourceDnsRecords;
use App\Support\DnsRecordHints;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * After domains were added or edited: when a connected DNS provider manages their hostnames, Coolify creates the
 * records (ConfigureDnsRecordJob) or asks the user in the DNS provider dialog. The caller then skips the DNS check.
 */
class ConfigureDnsForNewDomains
{
    use AsAction;

    /**
     * @param  array<int, string>  $urls
     * @return bool whether a DNS provider handles the hostnames
     */
    public function handle(DomainDnsTarget $target, array $urls, DomainResult $result): bool
    {
        $hostnames = collect($urls)->map(fn (string $url) => parse_url($url, PHP_URL_HOST))
            ->filter(fn ($hostname) => is_string($hostname))->map(fn (string $hostname) => strtolower($hostname))
            ->unique()->values()->all();
        $proposals = LoadDnsProviderProposals::run($target, $hostnames);
        $result->dnsProviderProposals = $proposals;
        if ($proposals === []) {
            return false;
        }
        $serverIp = $target->serverIp();
        if (blank($serverIp) || filter_var($serverIp, FILTER_VALIDATE_IP) === false) {
            return false;
        }
        $content = $target->serverDnsAddresses()->recordContent();
        if ($content === null) {
            $result->toast('warning', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return false;
        }
        $target->markDnsStatus($hostnames, 'pending', 'A connected DNS provider can create this record.');

        $proposalsByHostname = collect($proposals)->groupBy('hostname');
        $dns = app(ResourceDnsRecords::class);
        $resource = $target->dnsResource();
        $canConfigureAutomatically = $proposalsByHostname->every(function ($hostnameProposals, string $hostname) use ($dns, $resource, $target): bool {
            if ($hostnameProposals->count() !== 1 || ! $dns->mayClaimHostname($resource, $hostname)) {
                return false;
            }

            $zone = LoadDnsProviderProposals::findTeamZone($target, (int) $hostnameProposals->first()['zone_id']);

            return $zone?->integrationToken->automaticDnsEnabled() === true;
        });

        if (! $canConfigureAutomatically) {
            $result->showDnsProviderModal = true;

            return true;
        }

        $onlyUnusedHostname = ! $dns->canUseTeamDns($resource);
        foreach ($proposals as $proposal) {
            $zone = LoadDnsProviderProposals::findTeamZone($target, (int) $proposal['zone_id']);
            if ($zone === null) {
                continue;
            }

            $hostnameResource = $target->dnsResourceForHostname($proposal['hostname']);
            ConfigureDnsRecordJob::dispatch(
                $target->dnsTeamId(),
                $zone->id,
                $hostnameResource?->getMorphClass(),
                $hostnameResource?->getKey(),
                $proposal['hostname'],
                $content,
                $onlyUnusedHostname,
            );
            $result->toast('info', "Adding DNS record for {$proposal['hostname']}.");
        }

        return true;
    }

    /**
     * Configures DNS for the hostnames that a domain edit added, like handle() does for a new domain.
     *
     * @param  array<int, string>  $urls  the URLs of the edit that need a DNS check
     * @param  array<int, string>  $previousHostnames  the hostnames of the resource before the edit
     * @return array<int, string> the URLs that still need a DNS check
     */
    public static function afterEdit(DomainDnsTarget $target, array $urls, array $previousHostnames, DomainResult $result): array
    {
        $addedUrls = array_values(array_filter($urls, function (string $url) use ($previousHostnames): bool {
            $hostname = parse_url($url, PHP_URL_HOST);

            return is_string($hostname) && ! in_array(strtolower($hostname), $previousHostnames, true);
        }));

        if ($addedUrls === [] || ! self::run($target, $addedUrls, $result)) {
            return $urls;
        }

        return array_values(array_diff($urls, $addedUrls));
    }
}
