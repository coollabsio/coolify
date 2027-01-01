<?php

namespace App\Services\Dns;

use App\Enums\ManagedDnsDeletionResult;
use App\Exceptions\DnsRecordConflictException;
use App\Exceptions\StaleDnsRecordContentException;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Support\DnsRecordHints;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\PendingRequest;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Once;
use RuntimeException;
use Throwable;

class CloudflareDnsProvider
{
    public const TEAM_WIDE_ACCESS_MESSAGE = 'You need write access on the whole team to change a DNS record that Coolify did not create or that other resources use.';

    /** @var array<int, Collection<int, DnsProviderZone>> */
    private array $zoneCache = [];

    public function __construct(private ManagedDnsHostnameLock $hostnameLock) {}

    public function syncZones(IntegrationToken $token): int
    {
        unset($this->zoneCache[$token->team_id]);
        $zones = [];
        $page = 1;
        do {
            $response = $this->client($token)->get('https://api.cloudflare.com/client/v4/zones', ['page' => $page, 'per_page' => 50]);
            if ($response->status() === 403) {
                throw new RuntimeException(self::missingPermissionMessage('Zone → Zone → Read'));
            }
            if (! $response->successful() || $response->json('success') !== true) {
                throw new RuntimeException('Cloudflare zones could not be synchronized.');
            }
            array_push($zones, ...$response->json('result', []));
            $totalPages = max(1, (int) $response->json('result_info.total_pages', 1));
            $page++;
        } while ($page <= $totalPages);

        DB::transaction(function () use ($token, $zones): void {
            $ids = [];
            foreach ($zones as $zone) {
                $ids[] = $zone['id'];
                $token->dnsZones()->updateOrCreate(['provider_zone_id' => $zone['id']], [
                    'name' => strtolower($zone['name']), 'account_id' => data_get($zone, 'account.id'),
                    'account_name' => data_get($zone, 'account.name'),
                ]);
            }
            $token->dnsZones()->whereNotIn('provider_zone_id', $ids)->whereDoesntHave('managedRecords')->delete();
            $metadata = $token->metadata ?? [];
            $metadata['zones_synced_at'] = now()->toIso8601String();
            $token->update(['metadata' => $metadata]);
        });

        return count($zones);
    }

    /** @return Collection<int, DnsProviderZone> */
    public function findZones(int $teamId, string $hostname): Collection
    {
        $hostname = strtolower(rtrim($hostname, '.'));
        $matches = $this->zonesForTeam($teamId)->filter(
            fn (DnsProviderZone $zone) => $hostname === $zone->name || str_ends_with($hostname, '.'.$zone->name)
        );
        $longest = $matches->max(fn (DnsProviderZone $zone) => strlen($zone->name));

        return $matches->filter(fn (DnsProviderZone $zone) => strlen($zone->name) === $longest)->values();
    }

    /** @return Collection<int, DnsProviderZone> */
    private function zonesForTeam(int $teamId): Collection
    {
        return $this->zoneCache[$teamId] ??= DnsProviderZone::query()
            ->whereHas('integrationToken', fn ($query) => $query->where('team_id', $teamId)->where('provider', 'cloudflare'))
            ->with('integrationToken')
            ->get();
    }

    public static function missingPermissionMessage(string $permission): string
    {
        return "The Cloudflare token needs the {$permission} permission.";
    }

    /**
     * All records of the given type (all types when null) for a hostname (several records form a round-robin set).
     *
     * @return array<int, array{id: string, type: string, name: string, content: string, proxied: bool|null, ttl: int|null, comment: string|null}>
     */
    public function findRecords(DnsProviderZone $zone, string $hostname, ?string $type, int $timeoutSeconds = 30): array
    {
        $hostname = strtolower(rtrim($hostname, '.'));
        $response = $this->client($zone->integrationToken)->timeout($timeoutSeconds)->get(
            "https://api.cloudflare.com/client/v4/zones/{$zone->provider_zone_id}/dns_records",
            array_filter(['type' => $type, 'name' => $hostname, 'per_page' => 100]),
        );
        if ($response->status() === 403) {
            throw new RuntimeException(self::missingPermissionMessage('Zone → DNS → Edit'));
        }
        if (! $response->successful()) {
            throw new RuntimeException('Cloudflare DNS records could not be checked.');
        }

        return collect($response->json('result', []))
            ->filter(fn ($remote): bool => is_array($remote))
            ->map(fn (array $remote): array => $this->normalizeRemoteRecord($remote, $hostname, $type ?? ''))
            ->values()
            ->all();
    }

    /**
     * Whether Cloudflare sends a proxied hostname to another server than the given one. A Cloudflare IP in DNS hides
     * the origin, so the zone's records are read: the hostname's own record, or else the closest wildcard record that
     * covers it (a Cloudflare wildcard also covers deeper names, so `*.example.com` covers `app.apps.example.com`).
     * False when Coolify cannot tell: no zone of the server's team manages the hostname, the records cannot be read,
     * a CNAME sends the hostname on, or no record is found.
     */
    public function sendsHostnameToAnotherServer(Server $server, string $hostname, ?string $expectedIp = null, int $timeoutSeconds = 5): bool
    {
        $hostname = strtolower(rtrim($hostname, '.'));
        $zone = $server->team_id === null ? null : $this->findZones($server->team_id, $hostname)->first();
        if ($zone === null) {
            return false;
        }
        $addresses = array_filter([$expectedIp, ...ServerDnsAddresses::forServer($server)->addresses()]);
        if ($addresses === []) {
            return false;
        }

        $names = [$hostname];
        for ($parent = str($hostname)->after('.')->value(); str_ends_with($parent, '.'.$zone->name); $parent = str($parent)->after('.')->value()) {
            $names[] = '*.'.$parent;
        }
        if (str_ends_with($hostname, '.'.$zone->name)) {
            $names[] = '*.'.$zone->name;
        }

        try {
            foreach ($names as $name) {
                $records = collect($this->findRecords($zone, $name, null, $timeoutSeconds))
                    ->filter(fn (array $record): bool => in_array($record['type'], ['A', 'AAAA', 'CNAME'], true));
                if ($records->isEmpty()) {
                    continue;
                }
                if ($records->contains('type', 'CNAME')) {
                    return false;
                }

                return ! $records->contains(fn (array $record): bool => collect($addresses)
                    ->contains(fn (string $address): bool => DnsRecordHints::sameAddress($record['content'], $address)));
            }
        } catch (RuntimeException|ConnectionException) {
            return false;
        }

        return false;
    }

    /**
     * Records that block a new record of the type. A CNAME cannot share its name with A, AAAA, or other CNAME records.
     *
     * @return array<int, array{id: string, type: string, name: string, content: string, proxied: bool|null, ttl: int|null, comment: string|null}>
     */
    private function conflictingRecords(DnsProviderZone $zone, string $hostname, string $type): array
    {
        if ($type !== 'CNAME') {
            return $this->findRecords($zone, $hostname, $type);
        }

        return array_values(array_filter(
            $this->findRecords($zone, $hostname, null),
            fn (array $remote): bool => in_array($remote['type'], ['A', 'AAAA', 'CNAME'], true),
        ));
    }

    /**
     * Creates the record with Coolify's ownership comment, or references an existing record that already has the wanted content.
     * Existing records that Coolify did not create are only referenced and never marked as owned.
     * Runs under the hostname lock and always checks the provider again, so a create that waited for a release
     * creates the record again when the release deleted it.
     * With $onlyUnusedHostname, no resource other than the given ones may use the hostname (checked while the hostname
     * is locked), for callers without write access on the whole team.
     * With $onlyCurrentAddress, the content must still be an address of the resource's server (checked while the hostname
     * is locked), for callers that chose the content earlier, such as a queued job.
     *
     * @param  array<int, Model>  $additionalResources  Other resources that use the hostname and also reference the record.
     *
     * @throws LockTimeoutException when another change for the hostname does not finish in time
     * @throws AuthorizationException when $onlyUnusedHostname is set and another resource uses the hostname
     * @throws StaleDnsRecordContentException when $onlyCurrentAddress is set and the server has another address now
     */
    public function createRecord(
        DnsProviderZone $zone,
        string $hostname,
        string $content,
        ?Model $resource = null,
        array $additionalResources = [],
        ?bool $proxied = null,
        bool $onlyUnusedHostname = false,
        bool $onlyCurrentAddress = false,
    ): ManagedDnsRecord {
        $this->assertResourcesManagedHere([$resource, ...$additionalResources]);
        $hostname = strtolower(rtrim($hostname, '.'));

        return $this->hostnameLock->run(
            (int) $zone->integrationToken->team_id,
            $hostname,
            function () use ($zone, $hostname, $content, $resource, $additionalResources, $proxied, $onlyUnusedHostname, $onlyCurrentAddress): ManagedDnsRecord {
                if ($onlyCurrentAddress && $resource !== null) {
                    $this->assertCurrentAddress($resource, $hostname, $content);
                }
                $ownKeys = array_map(fn (Model $user): string => $user->getMorphClass().'|'.$user->getKey(), array_filter([$resource, ...$additionalResources]));
                if ($onlyUnusedHostname && app(ManagedDnsRecordCleanup::class)->resourcesUsingHostname($hostname, $ownKeys)->isNotEmpty()) {
                    throw new AuthorizationException(self::TEAM_WIDE_ACCESS_MESSAGE);
                }
                $record = $this->createRecordLocked($zone, $hostname, $content, $resource, $proxied);
                foreach ($additionalResources as $additionalResource) {
                    $record->addReference($additionalResource);
                }

                return $record;
            },
        );
    }

    private function createRecordLocked(DnsProviderZone $zone, string $hostname, string $content, ?Model $resource, ?bool $proxied): ManagedDnsRecord
    {
        $type = $this->recordType($content);
        $remoteRecords = $this->conflictingRecords($zone, $hostname, $type);
        $matching = collect($remoteRecords)->first(fn (array $remote): bool => $remote['type'] === $type && DnsRecordHints::sameAddress($remote['content'], $content));
        if ($matching !== null) {
            if ($matching['id'] === '') {
                throw new RuntimeException('Cloudflare DNS records could not be checked.');
            }

            $record = $this->trackExistingRecord($zone, $matching, $type, $hostname, $content, $resource);
            $this->auditDnsRecord('adopted', $zone, $hostname, $resource);

            return $record;
        }
        if (count($remoteRecords) > 1) {
            throw new RuntimeException("Several DNS records already exist for {$hostname}. Update them in Cloudflare.");
        }
        if (count($remoteRecords) === 1) {
            throw new DnsRecordConflictException($remoteRecords[0]['id'], $remoteRecords[0]['content'], $content, $remoteRecords[0]['comment']);
        }

        $uuid = new_public_id();
        $response = $this->client($zone->integrationToken)->post("https://api.cloudflare.com/client/v4/zones/{$zone->provider_zone_id}/dns_records", [
            'type' => $type, 'name' => $hostname, 'content' => $content, 'ttl' => 1,
            'proxied' => $proxied ?? $zone->integrationToken->proxiedDnsEnabled(),
            'comment' => ManagedDnsRecord::ownershipCommentFor($uuid),
        ]);
        if ($response->status() === 403) {
            throw new RuntimeException(self::missingPermissionMessage('Zone → DNS → Edit'));
        }
        if (! $response->successful() || ! is_string($response->json('result.id'))) {
            throw new RuntimeException('Cloudflare could not create the DNS record.');
        }

        $record = ManagedDnsRecord::query()->create([
            'uuid' => $uuid, 'team_id' => $zone->integrationToken->team_id, 'integration_token_id' => $zone->integration_token_id,
            'dns_provider_zone_id' => $zone->id, 'provider_record_id' => $response->json('result.id'),
            'type' => $type, 'name' => $hostname, 'content' => $content, 'owned' => true,
        ]);
        if ($resource !== null) {
            $record->addReference($resource);
        }
        $this->auditDnsRecord('created', $zone, $hostname, $resource);

        return $record;
    }

    /**
     * Points an existing (conflicting) record at the new content after explicit user confirmation.
     * Only the content (and the type, when it differs) changes: TTL, comment and other settings stay as they are.
     * The proxy status changes only when $proxied is set.
     * With $onlyUnusedCoolifyRecord, the record must be one that Coolify created and that no other resource uses
     * (checked while the hostname is locked), for callers without write access on the whole team.
     * $onlyCurrentAddress works as in createRecord().
     *
     * @param  array<int, Model>  $additionalResources  Other resources that use the hostname and also reference the record.
     *
     * @throws LockTimeoutException when another change for the hostname does not finish in time
     * @throws AuthorizationException when $onlyUnusedCoolifyRecord is set and the record is not an unused Coolify record
     * @throws StaleDnsRecordContentException when $onlyCurrentAddress is set and the server has another address now
     */
    public function replaceRecord(
        DnsProviderZone $zone,
        string $recordId,
        string $hostname,
        string $content,
        ?Model $resource = null,
        ?string $expectedCurrent = null,
        array $additionalResources = [],
        bool $proxied = false,
        bool $onlyUnusedCoolifyRecord = false,
        bool $onlyCurrentAddress = false,
    ): ManagedDnsRecord {
        $this->assertResourcesManagedHere([$resource, ...$additionalResources]);
        $hostname = strtolower(rtrim($hostname, '.'));
        $users = $onlyUnusedCoolifyRecord ? array_values(array_filter([$resource, ...$additionalResources])) : null;

        return $this->hostnameLock->run(
            (int) $zone->integrationToken->team_id,
            $hostname,
            function () use ($zone, $recordId, $hostname, $content, $resource, $expectedCurrent, $additionalResources, $proxied, $users, $onlyCurrentAddress): ManagedDnsRecord {
                if ($onlyCurrentAddress && $resource !== null) {
                    $this->assertCurrentAddress($resource, $hostname, $content);
                }
                $record = $this->replaceRecordLocked($zone, $recordId, $hostname, $content, $resource, $expectedCurrent, $proxied, $users);
                foreach ($additionalResources as $additionalResource) {
                    $record->addReference($additionalResource);
                }

                return $record;
            },
        );
    }

    private function replaceRecordLocked(
        DnsProviderZone $zone,
        string $recordId,
        string $hostname,
        string $content,
        ?Model $resource,
        ?string $expectedCurrent,
        bool $proxied,
        ?array $onlyUnusedCoolifyRecordOf,
    ): ManagedDnsRecord {
        $type = $this->recordType($content);
        $remoteRecords = $this->conflictingRecords($zone, $hostname, $type);
        if (count($remoteRecords) > 1) {
            throw new RuntimeException("Several DNS records already exist for {$hostname}. Update them in Cloudflare.");
        }
        $remote = $remoteRecords[0] ?? null;
        if ($remote === null
            || $remote['id'] === ''
            || $remote['id'] !== $recordId
            || ($expectedCurrent !== null && ! DnsRecordHints::sameAddress($remote['content'], $expectedCurrent))
            || $remote['name'] !== $hostname) {
            throw new RuntimeException('The DNS conflict is no longer available. Check the record again.');
        }
        if ($onlyUnusedCoolifyRecordOf !== null && ! app(ManagedDnsRecordCleanup::class)
            ->isUnusedCoolifyRecord($zone, $remote['id'], $remote['comment'], $hostname, $onlyUnusedCoolifyRecordOf)) {
            throw new AuthorizationException(self::TEAM_WIDE_ACCESS_MESSAGE);
        }

        $changes = ['content' => $content];
        if ($remote['type'] !== $type) {
            $changes['type'] = $type;
        }
        if ($proxied) {
            $changes['proxied'] = true;
        }
        $response = $this->client($zone->integrationToken)->patch(
            "https://api.cloudflare.com/client/v4/zones/{$zone->provider_zone_id}/dns_records/{$remote['id']}",
            $changes,
        );
        if ($response->status() === 403) {
            throw new RuntimeException(self::missingPermissionMessage('Zone → DNS → Edit'));
        }
        if (! $response->successful()) {
            throw new RuntimeException('Cloudflare could not replace the conflicting DNS record.');
        }

        $record = $this->trackExistingRecord($zone, $remote, $type, $hostname, $content, $resource);
        $this->auditDnsRecord('replaced', $zone, $hostname, $resource);

        return $record;
    }

    /**
     * Deletes the provider record only when Coolify created it and it still carries Coolify's ownership comment and value.
     * Removes the local row when the provider record is gone.
     */
    /**
     * Another Coolify instance manages the DNS records of the resources of a transferred server.
     *
     * @param  array<int, Model|null>  $resources
     *
     * @throws RuntimeException
     */
    private function assertResourcesManagedHere(array $resources): void
    {
        foreach ($resources as $resource) {
            $this->serverOf($resource)?->assertNotTransferredAway();
        }
    }

    /**
     * Reads the resource and its server again, because the address can change while the caller waits for the lock.
     */
    private function assertCurrentAddress(Model $resource, string $hostname, string $content): void
    {
        // The public IPs of the server that runs Coolify come from the memoized instance settings.
        Once::flush();

        if (ServerDnsAddresses::forServer($this->serverOf($resource->fresh()))->recordContent($content) === null) {
            throw new StaleDnsRecordContentException($hostname, $content);
        }
    }

    private function serverOf(?Model $resource): ?Server
    {
        return match (true) {
            $resource instanceof Server => $resource,
            $resource instanceof Application => $resource->destination?->server,
            $resource instanceof ApplicationPreview => $resource->application?->destination?->server,
            $resource instanceof ServiceApplication => $resource->service?->server,
            default => null,
        };
    }

    public function deleteRecord(ManagedDnsRecord $record, ?Model $resource = null): ManagedDnsDeletionResult
    {
        if (! $record->owned) {
            return ManagedDnsDeletionResult::NotOwned;
        }

        $record->loadMissing(['zone', 'integrationToken']);
        $url = "https://api.cloudflare.com/client/v4/zones/{$record->zone->provider_zone_id}/dns_records/{$record->provider_record_id}";

        try {
            $response = $this->client($record->integrationToken)->get($url);
            if ($response->status() === 404) {
                return $this->forgetDeletedRecord($record, ManagedDnsDeletionResult::AlreadyGone, $resource);
            }
            $remote = $response->json('result');
            if (! $response->successful() || ! is_array($remote)) {
                return ManagedDnsDeletionResult::Failed;
            }
            if (($remote['type'] ?? null) !== $record->type
                || strtolower((string) ($remote['name'] ?? '')) !== $record->name
                || ! DnsRecordHints::sameAddress(is_string($remote['content'] ?? null) ? $remote['content'] : null, $record->content)
                || ($remote['comment'] ?? null) !== $record->ownershipComment()) {
                return ManagedDnsDeletionResult::ChangedExternally;
            }

            $deleteResponse = $this->client($record->integrationToken)->delete($url);
            if ($deleteResponse->status() === 404) {
                return $this->forgetDeletedRecord($record, ManagedDnsDeletionResult::AlreadyGone, $resource);
            }
            if (! $deleteResponse->successful()) {
                return ManagedDnsDeletionResult::Failed;
            }
        } catch (Throwable) {
            return ManagedDnsDeletionResult::Failed;
        }

        return $this->forgetDeletedRecord($record, ManagedDnsDeletionResult::Deleted, $resource);
    }

    /**
     * Takes ownership of a record that another Coolify instance created, after a server transfer. The provider
     * comment changes from $previousComment to the ownership comment of this instance only when the record still
     * has the expected type, name, value and comment. Never throws; returns false when the record was not adopted.
     */
    public function adoptRecord(ManagedDnsRecord $record, string $previousComment): bool
    {
        try {
            $record->loadMissing(['zone', 'integrationToken']);
            if ($record->zone === null || $record->integrationToken?->provider !== 'cloudflare') {
                return false;
            }

            return $this->hostnameLock->run(
                (int) $record->integrationToken->team_id,
                $record->name,
                fn (): bool => $this->adoptRecordLocked($record, $previousComment),
            );
        } catch (Throwable) {
            return false;
        }
    }

    /**
     * Takes a record back after a take back, when another Coolify instance may have adopted it meanwhile. The
     * provider comment must be an ownership comment for this record uuid, from this or any other instance.
     * Never throws; returns false when the record was not taken back.
     */
    public function reclaimRecord(ManagedDnsRecord $record): bool
    {
        try {
            $record->loadMissing(['zone', 'integrationToken']);
            if ($record->zone === null || $record->integrationToken?->provider !== 'cloudflare') {
                return false;
            }

            return $this->hostnameLock->run(
                (int) $record->integrationToken->team_id,
                $record->name,
                function () use ($record): bool {
                    $url = "https://api.cloudflare.com/client/v4/zones/{$record->zone->provider_zone_id}/dns_records/{$record->provider_record_id}";
                    $comment = $this->client($record->integrationToken)->get($url)->json('result.comment');
                    $pattern = '/^'.preg_quote(ManagedDnsRecord::OWNERSHIP_COMMENT_PREFIX, '/').' \\S+\\/'.preg_quote($record->uuid, '/').'$/';
                    if (! is_string($comment) || preg_match($pattern, $comment) !== 1) {
                        return false;
                    }

                    return $comment === $record->ownershipComment() || $this->adoptRecordLocked($record, $comment);
                },
            );
        } catch (Throwable) {
            return false;
        }
    }

    private function adoptRecordLocked(ManagedDnsRecord $record, string $previousComment): bool
    {
        $url = "https://api.cloudflare.com/client/v4/zones/{$record->zone->provider_zone_id}/dns_records/{$record->provider_record_id}";
        $response = $this->client($record->integrationToken)->get($url);
        $remote = $response->json('result');
        if (! $response->successful() || ! is_array($remote)) {
            return false;
        }
        if (($remote['type'] ?? null) !== $record->type
            || strtolower((string) ($remote['name'] ?? '')) !== $record->name
            || ! DnsRecordHints::sameAddress(is_string($remote['content'] ?? null) ? $remote['content'] : null, $record->content)
            || ($remote['comment'] ?? null) !== $previousComment) {
            return false;
        }

        $patchResponse = $this->client($record->integrationToken)->patch($url, ['comment' => $record->ownershipComment()]);
        if (! $patchResponse->successful()) {
            return false;
        }
        $this->auditDnsRecord('ownership_adopted', $record->zone, $record->name, null);

        return true;
    }

    private function forgetDeletedRecord(ManagedDnsRecord $record, ManagedDnsDeletionResult $result, ?Model $resource): ManagedDnsDeletionResult
    {
        $record->delete();
        $this->auditDnsRecord($result === ManagedDnsDeletionResult::Deleted ? 'deleted' : 'already_deleted', $record->zone, $record->name, $resource);

        return $result;
    }

    /**
     * Tracks a record that already exists in the provider. New rows are never owned; an owned row whose
     * provider comment no longer matches loses its ownership.
     *
     * @param  array{id: string, comment: string|null}  $remote
     */
    private function trackExistingRecord(DnsProviderZone $zone, array $remote, string $type, string $name, string $content, ?Model $resource): ManagedDnsRecord
    {
        $record = ManagedDnsRecord::query()->firstOrNew(['dns_provider_zone_id' => $zone->id, 'provider_record_id' => $remote['id']]);
        $record->fill([
            'team_id' => $zone->integrationToken->team_id, 'integration_token_id' => $zone->integration_token_id,
            'type' => $type, 'name' => $name, 'content' => $content,
        ]);
        if (! $record->exists || $remote['comment'] !== $record->ownershipComment()) {
            $record->owned = false;
        }
        $record->save();
        if ($resource !== null) {
            $record->addReference($resource);
        }

        return $record;
    }

    /**
     * @param  array<string, mixed>  $remote
     * @return array{id: string, type: string, name: string, content: string, proxied: bool|null, ttl: int|null, comment: string|null}
     */
    private function normalizeRemoteRecord(array $remote, string $hostname, string $type): array
    {
        return [
            'id' => (string) ($remote['id'] ?? ''),
            'type' => (string) ($remote['type'] ?? $type),
            'name' => strtolower((string) ($remote['name'] ?? $hostname)),
            'content' => (string) ($remote['content'] ?? ''),
            'proxied' => isset($remote['proxied']) ? (bool) $remote['proxied'] : null,
            'ttl' => isset($remote['ttl']) ? (int) $remote['ttl'] : null,
            'comment' => isset($remote['comment']) && is_string($remote['comment']) ? $remote['comment'] : null,
        ];
    }

    private function recordType(string $content): string
    {
        return match (true) {
            filter_var($content, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false => 'AAAA',
            filter_var($content, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4) !== false => 'A',
            default => 'CNAME',
        };
    }

    private function auditDnsRecord(string $action, DnsProviderZone $zone, string $hostname, ?Model $resource): void
    {
        $resourceType = $resource ? str(class_basename($resource))->snake()->value() : 'dns_record';

        $source = match (true) {
            auth()->user()?->currentAccessToken() !== null => 'api',
            auth()->check() => 'ui',
            default => 'system',
        };
        auditLog("{$source}.dns_record.{$action}", [
            'team_id' => $zone->integrationToken->team_id,
            'resource' => $resourceType,
            "{$resourceType}_uuid" => $resource?->getAttribute('uuid'),
            "{$resourceType}_name" => $resource?->getAttribute('name'),
            'hostname' => $hostname,
            'provider' => 'cloudflare',
            'zone' => $zone->name,
        ]);
    }

    private function client(IntegrationToken $token): PendingRequest
    {
        return Http::withToken($token->token)->acceptJson();
    }
}
