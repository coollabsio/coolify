<?php

namespace App\Services\Dns\Providers;

use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Support\DnsRecordHints;
use Illuminate\Http\Client\PendingRequest;
use Illuminate\Http\Client\Response;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;
use RuntimeException;

/**
 * Hetzner DNS through the Hetzner Cloud API (https://docs.hetzner.cloud/reference/cloud#tag/zones). Hetzner stores
 * record sets (name + type with up to 50 values), so a record id is `name/type` of its set and the value selects the
 * record in the set. Each value has its own comment, which holds Coolify's ownership comment.
 */
class HetznerDnsApi implements DnsProviderApi
{
    private const API = 'https://api.hetzner.cloud/v1';

    /** Hetzner applies a change in an action; Coolify waits this long for it. */
    private const ACTION_WAIT_SECONDS = 30;

    public function listZones(IntegrationToken $token): array
    {
        $zones = [];
        $page = 1;
        do {
            $response = $this->client($token)->get(self::API.'/zones', ['page' => $page, 'per_page' => 50]);
            $this->throwUnlessSuccessful($response, 'Hetzner DNS zones could not be synchronized.');
            foreach ($response->json('zones', []) as $zone) {
                if (($zone['mode'] ?? 'primary') !== 'primary') {
                    continue;
                }
                $zones[] = ['id' => (string) $zone['id'], 'name' => (string) $zone['name'], 'account_id' => null, 'account_name' => null];
            }
            $nextPage = $response->json('meta.pagination.next_page');
            $page = is_int($nextPage) ? $nextPage : null;
        } while ($page !== null);

        return $zones;
    }

    public function listRecords(DnsProviderZone $zone, string $hostname, ?string $type, int $timeoutSeconds = 30): array
    {
        $response = $this->client($zone->integrationToken)->timeout($timeoutSeconds)->get(
            $this->rrsetsUrl($zone),
            array_filter(['name' => $this->relativeName($zone, $hostname), 'type' => $type, 'per_page' => 50]),
        );
        $this->throwUnlessSuccessful($response, 'Hetzner DNS records could not be checked.');

        return collect($response->json('rrsets', []))
            ->filter(fn ($rrset): bool => is_array($rrset))
            ->flatMap(fn (array $rrset): array => $this->recordsOf($zone, $rrset))
            ->values()
            ->all();
    }

    public function findRecord(DnsProviderZone $zone, string $recordId, string $content): ?array
    {
        $response = $this->client($zone->integrationToken)->get($this->rrsetsUrl($zone, $recordId));
        if ($response->status() === 404) {
            return null;
        }
        $this->throwUnlessSuccessful($response, 'Hetzner DNS records could not be checked.');
        $records = is_array($response->json('rrset')) ? $this->recordsOf($zone, $response->json('rrset')) : [];

        return collect($records)->first(fn (array $record): bool => DnsRecordHints::sameAddress($record['content'], $content))
            ?? $records[0]
            ?? null;
    }

    public function createRecord(DnsProviderZone $zone, string $type, string $hostname, string $content, bool $proxied, string $comment): string
    {
        $name = $this->relativeName($zone, $hostname);
        $response = $this->client($zone->integrationToken)->post($this->rrsetsUrl($zone), [
            'name' => $name, 'type' => $type, 'records' => [['value' => $this->value($type, $content), 'comment' => $comment]],
        ]);
        $this->throwUnlessSuccessful($response, 'Hetzner could not create the DNS record.');
        $this->waitForAction($zone->integrationToken, $response);

        return "{$name}/{$type}";
    }

    public function updateRecord(DnsProviderZone $zone, array $remote, string $type, string $content, bool $proxied): string
    {
        $records = [['value' => $this->value($type, $content), 'comment' => $remote['comment'] ?? '']];
        if ($remote['type'] === $type) {
            $response = $this->client($zone->integrationToken)->post($this->rrsetsUrl($zone, $remote['id']).'/actions/set_records', ['records' => $records]);
            $this->throwUnlessSuccessful($response, 'Hetzner could not replace the conflicting DNS record.');
            $this->waitForAction($zone->integrationToken, $response);

            return $remote['id'];
        }

        $this->deleteRecord($zone, $remote);
        $name = $this->relativeName($zone, $remote['name']);
        $response = $this->client($zone->integrationToken)->post($this->rrsetsUrl($zone), ['name' => $name, 'type' => $type, 'records' => $records]);
        $this->throwUnlessSuccessful($response, 'Hetzner could not replace the conflicting DNS record.');
        $this->waitForAction($zone->integrationToken, $response);

        return "{$name}/{$type}";
    }

    public function updateComment(DnsProviderZone $zone, array $remote, string $comment): void
    {
        $response = $this->client($zone->integrationToken)->post($this->rrsetsUrl($zone, $remote['id']).'/actions/update_records', [
            'records' => [['value' => $this->value($remote['type'], $remote['content']), 'comment' => $comment]],
        ]);
        $this->throwUnlessSuccessful($response, 'Hetzner could not update the DNS record.');
        $this->waitForAction($zone->integrationToken, $response);
    }

    /** Removes only this value from its record set. Hetzner deletes the set when it has no values left. */
    public function deleteRecord(DnsProviderZone $zone, array $remote): bool
    {
        $response = $this->client($zone->integrationToken)->post($this->rrsetsUrl($zone, $remote['id']).'/actions/remove_records', [
            'records' => [['value' => $this->value($remote['type'], $remote['content'])]],
        ]);
        if ($response->status() === 404) {
            return false;
        }
        $this->throwUnlessSuccessful($response, 'Hetzner could not delete the DNS record.');
        $this->waitForAction($zone->integrationToken, $response);

        return true;
    }

    /**
     * @param  array<string, mixed>  $rrset
     * @return array<int, array{id: string, type: string, name: string, content: string, proxied: bool|null, ttl: int|null, comment: string|null}>
     */
    private function recordsOf(DnsProviderZone $zone, array $rrset): array
    {
        $name = (string) ($rrset['name'] ?? '');
        $type = (string) ($rrset['type'] ?? '');
        $hostname = $name === '@' ? $zone->name : strtolower($name).'.'.$zone->name;

        return collect($rrset['records'] ?? [])
            ->filter(fn ($record): bool => is_array($record) && is_string($record['value'] ?? null))
            ->map(fn (array $record): array => [
                'id' => "{$name}/{$type}",
                'type' => $type,
                'name' => $hostname,
                'content' => $type === 'CNAME' ? rtrim($record['value'], '.') : $record['value'],
                'proxied' => null,
                'ttl' => isset($rrset['ttl']) ? (int) $rrset['ttl'] : null,
                'comment' => is_string($record['comment'] ?? null) && $record['comment'] !== '' ? $record['comment'] : null,
            ])
            ->values()
            ->all();
    }

    /** Hetzner names are relative to the zone, and `@` is the zone apex. */
    private function relativeName(DnsProviderZone $zone, string $hostname): string
    {
        $hostname = strtolower(rtrim($hostname, '.'));

        return $hostname === $zone->name ? '@' : substr($hostname, 0, -strlen('.'.$zone->name));
    }

    /** A CNAME target must be a fully qualified name with the final dot. */
    private function value(string $type, string $content): string
    {
        return $type === 'CNAME' ? rtrim($content, '.').'.' : $content;
    }

    private function waitForAction(IntegrationToken $token, Response $response): void
    {
        $action = $response->json('action');
        for ($waited = 0; is_array($action) && ($action['status'] ?? null) === 'running' && $waited < self::ACTION_WAIT_SECONDS; $waited++) {
            Sleep::for(1)->second();
            $action = $this->client($token)->get(self::API.'/zones/actions/'.$action['id'])->json('action');
        }
        if (is_array($action) && ($action['status'] ?? null) === 'error') {
            throw new RuntimeException('Hetzner could not apply the DNS change: '.data_get($action, 'error.message', 'unknown error').'.');
        }
    }

    private function throwUnlessSuccessful(Response $response, string $message): void
    {
        if ($response->successful()) {
            return;
        }
        throw new RuntimeException(match (true) {
            $response->status() === 401 => 'The Hetzner token is not valid. Create a new API token in the Hetzner Console.',
            $response->status() === 403 => 'The Hetzner token needs the Read & Write permission.',
            $response->json('error.code') === 'incorrect_zone_mode' => 'The Hetzner zone is not in primary mode, so Coolify cannot change its records.',
            $response->status() === 429 => 'The Hetzner API rate limit is reached. Try again later.',
            default => $message,
        });
    }

    private function rrsetsUrl(DnsProviderZone $zone, ?string $recordId = null): string
    {
        return self::API."/zones/{$zone->provider_zone_id}/rrsets".($recordId === null ? '' : '/'.$recordId);
    }

    private function client(IntegrationToken $token): PendingRequest
    {
        return Http::withToken($token->token)->acceptJson();
    }
}
