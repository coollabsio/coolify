<?php

namespace App\Actions\Domains\Dns;

use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use Illuminate\Contracts\Encryption\DecryptException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The DnsRecordConfigurationFinished team event of ConfigureDnsRecordJob, which the browser passes on: marks the
 * hostname as managed, or shows the failure and a conflict in the DNS provider dialog. The payload comes from the
 * browser; it only changes the DNS status shown for a hostname of this resource, and members without update
 * access are ignored.
 */
class ApplyDnsRecordConfigurationFinished
{
    use AsAction;

    /**
     * @param  array<string, mixed>  $event  the event as the browser received it (the data encrypted in `payload`)
     */
    public function handle(DomainDnsTarget $target, array $event, DomainResult $result): void
    {
        if (! auth()->user()?->can('update', $target->dnsResource())) {
            return;
        }

        $event = self::payload($event);

        if (! is_string($event['hostname'] ?? null) || ! is_string($event['resourceType'] ?? null)
            || ! is_scalar($event['resourceId'] ?? null) || ! is_bool($event['successful'] ?? null)
            || ! is_string($event['credential'] ?? null) || ! is_string($event['message'] ?? null)
            || ! is_numeric($event['teamId'] ?? null) || (int) $event['teamId'] !== $target->dnsTeamId()) {
            return;
        }

        $resource = $target->dnsResourceForHostname($event['hostname']);
        if ($resource === null || $resource->getMorphClass() !== $event['resourceType']
            || (string) $resource->getKey() !== (string) $event['resourceId']) {
            return;
        }

        if ($event['successful']) {
            $target->markDnsStatus([strtolower($event['hostname'])], 'ok', "DNS record created through {$event['credential']}.");
            $result->toast('success', $event['message']);

            return;
        }

        $conflict = $event['conflict'] ?? null;
        if (is_array($conflict) && is_numeric($conflict['zone_id'] ?? null) && is_string($conflict['record_id'] ?? null)
            && is_string($conflict['current'] ?? null) && is_string($conflict['proposed'] ?? null)) {
            $result->dnsConflicts[strtolower($event['hostname']).'|'.(int) $conflict['zone_id']] = [
                'record_id' => $conflict['record_id'], 'current' => $conflict['current'], 'proposed' => $conflict['proposed'],
            ];
            $result->dnsProviderProposals = LoadDnsProviderProposals::run($target);
            $result->showDnsProviderModal = true;
        }

        $target->markDnsStatus([strtolower($event['hostname'])], 'failed', $event['message']);
        $result->toast('error', "DNS record could not be added for {$event['hostname']}: {$event['message']}");
    }

    /**
     * The data of the team channel event (ListensToTeamChannel::teamChannelPayload()): encrypted in `payload`, because
     * the team channel also reaches members without access to the resource.
     *
     * @param  array<string, mixed>  $event
     * @return array<string, mixed>
     */
    private static function payload(array $event): array
    {
        if (! array_key_exists('payload', $event)) {
            return $event;
        }

        try {
            // The payload comes from the browser: unserialize it without classes.
            $payload = unserialize(decrypt($event['payload'], false), ['allowed_classes' => false]);
        } catch (DecryptException) {
            return [];
        }

        return is_array($payload) ? $payload : [];
    }
}
