<?php

namespace App\Services\Dns\Providers;

use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\PendingRequest;
use Illuminate\Http\Client\Response;
use Illuminate\Support\Facades\Http;
use RuntimeException;
use Throwable;

/**
 * DigitalOcean DNS (https://docs.digitalocean.com/reference/api/reference/domain-records/). A record has a numeric
 * id and no comment field, so the ownership comment is stored in a TXT record next to it (see OwnershipTxtRecord).
 * The TXT value is `<comment> id=<record id>`, so the comment belongs
 * only to that record: a mark left after the record was deleted elsewhere, or another record with the same name and
 * type, has no comment.
 */
class DigitalOceanDnsApi implements DnsProviderApi
{
    private const API = 'https://api.digitalocean.com/v2';

    private const TTL = 300;

    public static function isNameServer(string $nameServer): bool
    {
        return preg_match('/^ns\d+\.digitalocean\.com$/', $nameServer) === 1;
    }

    public function listZones(IntegrationToken $token): array
    {
        $zones = [];
        $url = self::API.'/domains?per_page=200';
        while (is_string($url)) {
            $response = $this->client($token)->get($url);
            $this->throwUnlessSuccessful($response, 'DigitalOcean domains could not be synchronized.');
            foreach ($response->json('domains', []) as $domain) {
                $zones[] = ['id' => (string) $domain['name'], 'name' => (string) $domain['name'], 'account_id' => null, 'account_name' => null];
            }
            $url = $response->json('links.pages.next');
        }

        return $zones;
    }

    public function listRecords(DnsProviderZone $zone, string $hostname, ?string $type, int $timeoutSeconds = 30): array
    {
        $records = $this->recordsNamed($zone, $hostname, $type, $timeoutSeconds);
        $marks = [];
        foreach (array_unique(array_column($records, 'type')) as $recordType) {
            $marks[$recordType] = $this->ownershipRecord($zone, $hostname, $recordType, $timeoutSeconds);
        }

        return array_map(fn (array $record): array => $this->toRemote($zone, $record, $marks[$record['type']] ?? null), $records);
    }

    public function findRecord(DnsProviderZone $zone, string $recordId): ?array
    {
        $response = $this->client($zone->integrationToken)->get($this->recordsUrl($zone, $recordId));
        if ($response->status() === 404) {
            return null;
        }
        $this->throwUnlessSuccessful($response, 'DigitalOcean DNS records could not be checked.');
        $record = $response->json('domain_record');
        if (! is_array($record)) {
            throw new RuntimeException('DigitalOcean DNS records could not be checked.');
        }
        $hostname = $this->hostname($zone, (string) $record['name']);

        return $this->toRemote($zone, $record, $this->ownershipRecord($zone, $hostname, (string) $record['type']));
    }

    public function createRecord(DnsProviderZone $zone, string $type, string $hostname, string $content, bool $proxied, string $comment): string
    {
        return $this->insertRecord($zone, $type, $hostname, $content, $comment, self::TTL);
    }

    /**
     * DigitalOcean cannot change the type of a record, so a new type deletes the record and creates it again. When the
     * new record fails, the old record comes back with its value, TTL, and ownership mark.
     *
     * @throws DnsRecordRestoredException when the old record came back with a new id
     */
    public function updateRecord(DnsProviderZone $zone, array $remote, string $type, string $content, bool $proxied): string
    {
        if ($remote['type'] === $type) {
            $response = $this->client($zone->integrationToken)->patch($this->recordsUrl($zone, $remote['id']), ['data' => $this->value($type, $content)]);
            $this->throwUnlessSuccessful($response, 'DigitalOcean could not replace the conflicting DNS record.');

            return $remote['id'];
        }

        $this->deleteRecord($zone, $remote);
        $ttl = $remote['ttl'] ?? self::TTL;
        try {
            return $this->insertRecord($zone, $type, $remote['name'], $content, $remote['comment'], $ttl);
        } catch (Throwable $e) {
            try {
                $restoredId = $this->insertRecord($zone, $remote['type'], $remote['name'], $remote['content'], $remote['comment'], $ttl);
            } catch (Throwable) {
                throw new RuntimeException('DigitalOcean could not replace the conflicting DNS record or restore the old DNS record.', 0, $e);
            }
            throw new DnsRecordRestoredException($e->getMessage(), $restoredId, $e);
        }
    }

    public function updateComment(DnsProviderZone $zone, array $remote, string $comment): void
    {
        $this->writeOwnershipRecord($zone, $remote['name'], $remote['type'], $remote['id'], $comment);
    }

    public function deleteRecord(DnsProviderZone $zone, array $remote): bool
    {
        $response = $this->client($zone->integrationToken)->delete($this->recordsUrl($zone, $remote['id']));
        if ($response->status() !== 404) {
            $this->throwUnlessSuccessful($response, 'DigitalOcean could not delete the DNS record.');
        }
        if ($remote['comment'] !== null) {
            $this->deleteOwnershipRecord($zone, $remote['name'], $remote['type']);
        }

        return $response->status() !== 404;
    }

    /** Creates the record, and its ownership TXT record when it has a comment. */
    private function insertRecord(DnsProviderZone $zone, string $type, string $hostname, string $content, ?string $comment, int $ttl): string
    {
        $response = $this->client($zone->integrationToken)->post($this->recordsUrl($zone), [
            'type' => $type, 'name' => $this->relativeName($zone, $hostname), 'data' => $this->value($type, $content), 'ttl' => $ttl,
        ]);
        $this->throwUnlessSuccessful($response, 'DigitalOcean could not create the DNS record.');
        $recordId = $response->json('domain_record.id');
        if ($recordId === null) {
            throw new RuntimeException('DigitalOcean could not create the DNS record.');
        }
        if ($comment === null) {
            return (string) $recordId;
        }
        try {
            $this->writeOwnershipRecord($zone, $hostname, $type, (string) $recordId, $comment);
        } catch (Throwable $e) {
            $this->deleteUnmarkedRecord($zone, $type, $hostname, (string) $recordId, $e);
            throw $e;
        }

        return (string) $recordId;
    }

    /**
     * Removes a new record whose ownership TXT record could not be written. A record without the mark is not
     * Coolify's, so a record that stays must be deleted by the user: the error names it.
     */
    private function deleteUnmarkedRecord(DnsProviderZone $zone, string $type, string $hostname, string $recordId, Throwable $cause): void
    {
        try {
            $response = $this->client($zone->integrationToken)->delete($this->recordsUrl($zone, $recordId));
            $deleted = $response->successful() || $response->status() === 404;
        } catch (ConnectionException) {
            $deleted = false;
        }
        if (! $deleted) {
            throw new RuntimeException(
                "{$cause->getMessage()} The new {$type} record {$hostname} (id {$recordId}) could not be deleted. Delete it in DigitalOcean.",
                previous: $cause,
            );
        }
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function recordsNamed(DnsProviderZone $zone, string $hostname, ?string $type, int $timeoutSeconds = 30): array
    {
        $response = $this->client($zone->integrationToken)->timeout($timeoutSeconds)->get(
            $this->recordsUrl($zone),
            array_filter(['name' => $hostname, 'type' => $type, 'per_page' => 200]),
        );
        $this->throwUnlessSuccessful($response, 'DigitalOcean DNS records could not be checked.');

        return array_values(array_filter($response->json('domain_records', []), 'is_array'));
    }

    /** @return array<string, mixed>|null */
    private function ownershipRecord(DnsProviderZone $zone, string $hostname, string $type, int $timeoutSeconds = 30): ?array
    {
        return $this->recordsNamed($zone, OwnershipTxtRecord::name($zone, $hostname, $type), 'TXT', $timeoutSeconds)[0] ?? null;
    }

    private function writeOwnershipRecord(DnsProviderZone $zone, string $hostname, string $type, string $recordId, string $comment): void
    {
        $existing = $this->ownershipRecord($zone, $hostname, $type);
        $data = "{$comment} id={$recordId}";
        $response = $existing === null
            ? $this->client($zone->integrationToken)->post($this->recordsUrl($zone), [
                'type' => 'TXT', 'name' => $this->relativeName($zone, OwnershipTxtRecord::name($zone, $hostname, $type)), 'data' => $data, 'ttl' => self::TTL,
            ])
            : $this->client($zone->integrationToken)->patch($this->recordsUrl($zone, (string) $existing['id']), ['data' => $data]);
        $this->throwUnlessSuccessful($response, 'DigitalOcean could not write the ownership TXT record.');
    }

    private function deleteOwnershipRecord(DnsProviderZone $zone, string $hostname, string $type): void
    {
        $existing = $this->ownershipRecord($zone, $hostname, $type);
        if ($existing !== null) {
            $this->client($zone->integrationToken)->delete($this->recordsUrl($zone, (string) $existing['id']));
        }
    }

    /**
     * The ownership comment of the record: the TXT mark without its ` id=<record id>` end, when the id is this record.
     *
     * @param  array<string, mixed>|null  $mark
     */
    private function commentFor(array $record, ?array $mark): ?string
    {
        $suffix = ' id='.($record['id'] ?? '');
        $data = trim((string) ($mark['data'] ?? ''), '"');

        return str_ends_with($data, $suffix) && strlen($data) > strlen($suffix) ? substr($data, 0, -strlen($suffix)) : null;
    }

    /**
     * @param  array<string, mixed>  $record
     * @param  array<string, mixed>|null  $mark
     * @return array{id: string, type: string, name: string, content: string, proxied: bool|null, ttl: int|null, comment: string|null}
     */
    private function toRemote(DnsProviderZone $zone, array $record, ?array $mark): array
    {
        $type = (string) ($record['type'] ?? '');
        $data = (string) ($record['data'] ?? '');
        $comment = $this->commentFor($record, $mark);

        return [
            'id' => (string) ($record['id'] ?? ''),
            'type' => $type,
            'name' => $this->hostname($zone, (string) ($record['name'] ?? '@')),
            'content' => $type === 'CNAME' ? rtrim($data, '.') : $data,
            'proxied' => null,
            'ttl' => isset($record['ttl']) ? (int) $record['ttl'] : null,
            'comment' => $comment,
        ];
    }

    /** DigitalOcean returns names relative to the domain, and `@` is the apex. */
    private function hostname(DnsProviderZone $zone, string $name): string
    {
        $name = strtolower($name);

        return $name === '@' ? $zone->name : $name.'.'.$zone->name;
    }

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

    private function throwUnlessSuccessful(Response $response, string $message): void
    {
        if ($response->successful()) {
            return;
        }
        throw new RuntimeException(match ($response->status()) {
            401 => 'The DigitalOcean token is not valid. Create a new personal access token.',
            403 => 'The DigitalOcean token needs the domain read, create, update, and delete scopes.',
            429 => 'The DigitalOcean API rate limit is reached. Try again later.',
            default => $message,
        });
    }

    private function recordsUrl(DnsProviderZone $zone, ?string $recordId = null): string
    {
        return self::API."/domains/{$zone->provider_zone_id}/records".($recordId === null ? '' : '/'.$recordId);
    }

    private function client(IntegrationToken $token): PendingRequest
    {
        return Http::withToken($token->token)->acceptJson();
    }
}
