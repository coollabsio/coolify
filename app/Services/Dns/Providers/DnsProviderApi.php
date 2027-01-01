<?php

namespace App\Services\Dns\Providers;

use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use RuntimeException;

/**
 * The API calls of one DNS provider. `DnsRecordManager` owns the locking, conflict checks, ownership, and the local
 * rows; an implementation only reads and writes records at the provider. Each method throws a RuntimeException with
 * a message for the user when the provider rejects the request.
 *
 * A record is one value with one ownership comment. The `id` identifies it at the provider and can change when its
 * type or its value changes (providers that store record sets use `name/type/value`, so each value of a set has its
 * own id).
 *
 * @phpstan-type RemoteRecord array{id: string, type: string, name: string, content: string, proxied: bool|null, ttl: int|null, comment: string|null}
 */
interface DnsProviderApi
{
    /**
     * Whether a name server (lowercase, without the final dot) is one of the provider. The NS records of a zone
     * then tell that the provider serves the zone, also when no token of the team connects it.
     */
    public static function isNameServer(string $nameServer): bool;

    /**
     * @return array<int, array{id: string, name: string, account_id: string|null, account_name: string|null}>
     *
     * @throws RuntimeException
     */
    public function listZones(IntegrationToken $token): array;

    /**
     * Records with the hostname (lowercase, without the final dot), of the type or of all types when null.
     *
     * @return array<int, RemoteRecord>
     *
     * @throws RuntimeException
     */
    public function listRecords(DnsProviderZone $zone, string $hostname, ?string $type, int $timeoutSeconds = 30): array;

    /**
     * The record with the id. Null when the record is gone.
     *
     * @return RemoteRecord|null
     *
     * @throws RuntimeException
     */
    public function findRecord(DnsProviderZone $zone, string $recordId): ?array;

    /**
     * @return string The id of the new record.
     *
     * @throws RuntimeException
     */
    public function createRecord(DnsProviderZone $zone, string $type, string $hostname, string $content, bool $proxied, string $comment): string;

    /**
     * Sets the type and the value of the record. The comment and the TTL stay; the proxy status changes only when $proxied is true.
     *
     * @param  RemoteRecord  $remote
     * @return string The id of the record after the change.
     *
     * @throws RuntimeException
     */
    public function updateRecord(DnsProviderZone $zone, array $remote, string $type, string $content, bool $proxied): string;

    /**
     * @param  RemoteRecord  $remote
     *
     * @throws RuntimeException
     */
    public function updateComment(DnsProviderZone $zone, array $remote, string $comment): void;

    /**
     * Deletes the record. Returns false when it was already gone.
     *
     * @param  RemoteRecord  $remote
     *
     * @throws RuntimeException
     */
    public function deleteRecord(DnsProviderZone $zone, array $remote): bool;
}
