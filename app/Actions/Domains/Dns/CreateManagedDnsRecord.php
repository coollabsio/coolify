<?php

namespace App\Actions\Domains\Dns;

use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Exceptions\DnsRecordConflictException;
use App\Services\Dns\CloudflareDnsProvider;
use App\Services\Dns\ResourceDnsRecords;
use App\Support\DnsRecordHints;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Create DNS record" / "Add with ..." of the Domains pages: creates the record of a domain hostname in a zone of
 * the resource team. A different existing record becomes a conflict ($result->dnsConflicts) that the user can replace.
 */
class CreateManagedDnsRecord
{
    use AsAction;

    public function handle(DomainDnsTarget $target, string $hostname, int $zoneId, ?string $content, DomainResult $result): void
    {
        Gate::authorize('update', $target->dnsResource());
        $hostname = strtolower($hostname);
        $cloudflare = app(CloudflareDnsProvider::class);
        $addresses = $target->serverDnsAddresses();
        if ($addresses->publicAddresses() === []) {
            $result->toast('error', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return;
        }
        $zone = LoadDnsProviderProposals::findTeamZone($target, $zoneId, $hostname);
        $content = $addresses->recordContent($content);
        if ($zone === null || $content === null || ! DomainHostnames::isOfResource($target, $hostname)) {
            $result->toast('error', 'No connected DNS provider or public server IP is available for this domain.');

            return;
        }
        $dns = app(ResourceDnsRecords::class);
        if (! $dns->mayClaimHostname($target->dnsResource(), $hostname)) {
            $result->toast('error', CloudflareDnsProvider::TEAM_WIDE_ACCESS_MESSAGE);

            return;
        }
        try {
            $cloudflare->createRecord(
                $zone,
                $hostname,
                $content,
                $target->dnsResourceForHostname($hostname),
                $target->otherDnsResourcesForHostname($hostname),
                onlyUnusedHostname: ! $dns->canUseTeamDns($target->dnsResource()),
            );
            $target->markDnsStatus([$hostname], 'ok', "DNS record created through {$zone->integrationToken->name}.");
            $result->toast('success', "DNS record created for {$hostname}.");
            $result->dnsProviderProposals = LoadDnsProviderProposals::run($target);
        } catch (DnsRecordConflictException $e) {
            $result->dnsConflicts[$hostname.'|'.$zoneId] = [
                'record_id' => $e->providerRecordId, 'current' => $e->currentValue, 'proposed' => $e->proposedValue,
            ];
        } catch (LockTimeoutException) {
            $result->toast('error', self::busyMessage($hostname));
        } catch (\Throwable $e) {
            $result->toast('error', $e->getMessage());
        }
    }

    public static function busyMessage(string $hostname): string
    {
        return "Another DNS change for {$hostname} is in progress. Try again in a few seconds.";
    }
}
