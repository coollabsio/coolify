<?php

namespace App\Actions\Domains\Dns;

use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Services\Dns\CloudflareDnsProvider;
use App\Services\Dns\ResourceDnsRecords;
use App\Support\DnsRecordHints;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Replace record" of a DNS provider conflict: replaces the existing record with the server address. The conflict
 * comes from the server (CreateManagedDnsRecord or the DnsRecordConfigurationFinished event), never from a form.
 */
class ReplaceManagedDnsRecord
{
    use AsAction;

    /**
     * @param  array{record_id?: string, current?: string, proposed?: string}|null  $conflict
     */
    public function handle(DomainDnsTarget $target, string $hostname, int $zoneId, ?array $conflict, DomainResult $result): void
    {
        Gate::authorize('update', $target->dnsResource());
        $hostname = strtolower($hostname);
        $key = $hostname.'|'.$zoneId;
        $addresses = $target->serverDnsAddresses();
        if ($addresses->publicAddresses() === []) {
            $result->toast('error', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return;
        }
        $zone = LoadDnsProviderProposals::findTeamZone($target, $zoneId, $hostname);
        $content = $addresses->recordContent($conflict['proposed'] ?? null);
        if ($conflict === null || $zone === null || $content === null || ! DomainHostnames::isOfResource($target, $hostname)) {
            $result->toast('error', 'The DNS conflict is no longer available. Check the record again.');

            return;
        }
        $dns = app(ResourceDnsRecords::class);
        if (! $dns->mayClaimHostname($target->dnsResource(), $hostname)) {
            $result->toast('error', CloudflareDnsProvider::TEAM_WIDE_ACCESS_MESSAGE);

            return;
        }
        try {
            app(CloudflareDnsProvider::class)->replaceRecord(
                $zone,
                (string) ($conflict['record_id'] ?? ''),
                $hostname,
                $content,
                $target->dnsResourceForHostname($hostname),
                (string) ($conflict['current'] ?? ''),
                $target->otherDnsResourcesForHostname($hostname),
                onlyUnusedCoolifyRecord: ! $dns->canUseTeamDns($target->dnsResource()),
            );
            $result->resolvedDnsConflicts[] = $key;
            $result->toast('success', "DNS record replaced for {$hostname}.");
            $result->dnsProviderProposals = LoadDnsProviderProposals::run($target);
        } catch (LockTimeoutException) {
            $result->toast('error', CreateManagedDnsRecord::busyMessage($hostname));
        } catch (\Throwable $e) {
            $result->resolvedDnsConflicts[] = $key;
            $result->toast('error', $e->getMessage());
        }
    }
}
