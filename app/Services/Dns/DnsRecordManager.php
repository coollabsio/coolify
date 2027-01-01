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
use App\Services\Dns\Providers\CloudflareDnsApi;
use App\Services\Dns\Providers\DigitalOceanDnsApi;
use App\Services\Dns\Providers\DnsProviderApi;
use App\Services\Dns\Providers\DnsRecordRestoredException;
use App\Services\Dns\Providers\HetznerDnsApi;
use App\Support\DnsRecordHints;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Once;
use RuntimeException;
use Throwable;

class DnsRecordManager
{
    public const TEAM_WIDE_ACCESS_MESSAGE = 'You need write access on the whole team to change a DNS record that Coolify did not create or that other resources use.';

    /** @var array<int, Collection<int, DnsProviderZone>> */
    private array $zoneCache = [];

    public function __construct(private ManagedDnsHostnameLock $hostnameLock) {}

    public function syncZones(IntegrationToken $token): int
    {
        unset($this->zoneCache[$token->team_id]);
        $zones = $this->api($token)->listZones($token);

        DB::transaction(function () use ($token, $zones): void {
            $ids = [];
            foreach ($zones as $zone) {
                $ids[] = $zone['id'];
                $token->dnsZones()->updateOrCreate(['provider_zone_id' => $zone['id']], [
                    'name' => strtolower($zone['name']), 'account_id' => $zone['account_id'], 'account_name' => $zone['account_name'],
                ]);
            }
            $token->dnsZones()->whereNotIn('provider_zone_id', $ids)->whereDoesntHave('managedRecords')->delete();
            $metadata = $token->metadata ?? [];
            $metadata['zones_synced_at'] = now()->toIso8601String();
            $token->update(['metadata' => $metadata]);
        });

        return count($zones);
    }

    /**
     * The zones with the longest name that manage the hostname, of one provider when $provider is set.
     *
     * @return Collection<int, DnsProviderZone>
     */
    public function findZones(int $teamId, string $hostname, ?string $provider = null): Collection
    {
        $hostname = strtolower(rtrim($hostname, '.'));
        $matches = $this->zonesForTeam($teamId)->filter(
            fn (DnsProviderZone $zone) => ($provider === null || $zone->integrationToken->provider === $provider)
                && ($hostname === $zone->name || str_ends_with($hostname, '.'.$zone->name))
        );
        $longest = $matches->max(fn (DnsProviderZone $zone) => strlen($zone->name));

        return $matches->filter(fn (DnsProviderZone $zone) => strlen($zone->name) === $longest)->values();
    }

    /** @return Collection<int, DnsProviderZone> */
    private function zonesForTeam(int $teamId): Collection
    {
        return $this->zoneCache[$teamId] ??= DnsProviderZone::query()
            ->whereHas('integrationToken', fn ($query) => $query->where('team_id', $teamId)->whereIn('provider', IntegrationToken::DNS_PROVIDERS))
            ->with('integrationToken')
            ->get();
    }

    /**
     * All records of the given type (all types when null) for a hostname (several records form a round-robin set).
     *
     * @return array<int, array{id: string, type: string, name: string, content: string, proxied: bool|null, ttl: int|null, comment: string|null}>
     */
    public function findRecords(DnsProviderZone $zone, string $hostname, ?string $type, int $timeoutSeconds = 30): array
    {
        return $this->api($zone->integrationToken)->listRecords($zone, strtolower(rtrim($hostname, '.')), $type, $timeoutSeconds);
    }

    /**
     * Whether Cloudflare sends a proxied hostname to another server than the given one. A Cloudflare IP in DNS hides
     * the origin, so the zone's records are read: the hostname's own record, or else the closest wildcard record that
     * covers it (a Cloudflare wildcard also covers deeper names, so `*.example.com` covers `app.apps.example.com`).
     * Only Cloudflare zones count, because only Cloudflare hides the origin.
     * False when Coolify cannot tell: no Cloudflare zone of the server's team manages the hostname, the records cannot be read,
     * a CNAME sends the hostname on, or no record is found.
     */
    public function sendsHostnameToAnotherServer(Server $server, string $hostname, ?string $expectedIp = null, int $timeoutSeconds = 5): bool
    {
        $hostname = strtolower(rtrim($hostname, '.'));
        $zone = $server->team_id === null ? null : $this->findZones($server->team_id, $hostname, 'cloudflare')->first();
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
                throw new RuntimeException("{$zone->integrationToken->providerName()} DNS records could not be checked.");
            }

            $record = $this->trackExistingRecord($zone, $matching, $type, $hostname, $content, $resource);
            $this->auditDnsRecord('adopted', $zone, $hostname, $resource);

            return $record;
        }
        if (count($remoteRecords) > 1) {
            throw new RuntimeException("Several DNS records already exist for {$hostname}. Update them in {$zone->integrationToken->providerName()}.");
        }
        if (count($remoteRecords) === 1) {
            throw new DnsRecordConflictException($remoteRecords[0]['id'], $remoteRecords[0]['content'], $content, $remoteRecords[0]['comment']);
        }

        $uuid = new_public_id();
        $recordId = $this->api($zone->integrationToken)->createRecord(
            $zone, $type, $hostname, $content,
            $proxied ?? $zone->integrationToken->proxiedDnsEnabled(),
            ManagedDnsRecord::ownershipCommentFor($uuid),
        );

        $record = ManagedDnsRecord::query()->create([
            'uuid' => $uuid, 'team_id' => $zone->integrationToken->team_id, 'integration_token_id' => $zone->integration_token_id,
            'dns_provider_zone_id' => $zone->id, 'provider_record_id' => $recordId,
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
            throw new RuntimeException("Several DNS records already exist for {$hostname}. Update them in {$zone->integrationToken->providerName()}.");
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

        try {
            $newRecordId = $this->api($zone->integrationToken)->updateRecord($zone, $remote, $type, $content, $proxied);
        } catch (DnsRecordRestoredException $e) {
            ManagedDnsRecord::query()->where('dns_provider_zone_id', $zone->id)->where('provider_record_id', $remote['id'])
                ->update(['provider_record_id' => $e->restoredRecordId]);
            throw $e;
        }

        $record = $this->trackExistingRecord($zone, $remote, $type, $hostname, $content, $resource, $newRecordId);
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

        try {
            $api = $this->api($record->integrationToken);
            $remote = $api->findRecord($record->zone, $record->provider_record_id);
            if ($remote === null) {
                return $this->forgetDeletedRecord($record, ManagedDnsDeletionResult::AlreadyGone, $resource);
            }
            if (! $this->remoteMatches($remote, $record, $record->ownershipComment())) {
                return ManagedDnsDeletionResult::ChangedExternally;
            }
            if (! $api->deleteRecord($record->zone, $remote)) {
                return $this->forgetDeletedRecord($record, ManagedDnsDeletionResult::AlreadyGone, $resource);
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
            if ($record->zone === null || ! $record->integrationToken?->isDnsProvider()) {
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
            if ($record->zone === null || ! $record->integrationToken?->isDnsProvider()) {
                return false;
            }

            return $this->hostnameLock->run(
                (int) $record->integrationToken->team_id,
                $record->name,
                function () use ($record): bool {
                    $comment = $this->api($record->integrationToken)->findRecord($record->zone, $record->provider_record_id)['comment'] ?? null;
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
        $api = $this->api($record->integrationToken);
        $remote = $api->findRecord($record->zone, $record->provider_record_id);
        if ($remote === null || ! $this->remoteMatches($remote, $record, $previousComment)) {
            return false;
        }

        $api->updateComment($record->zone, $remote, $record->ownershipComment());
        $this->auditDnsRecord('ownership_adopted', $record->zone, $record->name, null);

        return true;
    }

    /**
     * @param  array{type: string, name: string, content: string, comment: string|null}  $remote
     */
    private function remoteMatches(array $remote, ManagedDnsRecord $record, string $comment): bool
    {
        return $remote['type'] === $record->type
            && $remote['name'] === $record->name
            && DnsRecordHints::sameAddress($remote['content'], $record->content)
            && $remote['comment'] === $comment;
    }

    private function forgetDeletedRecord(ManagedDnsRecord $record, ManagedDnsDeletionResult $result, ?Model $resource): ManagedDnsDeletionResult
    {
        $record->delete();
        $this->auditDnsRecord($result === ManagedDnsDeletionResult::Deleted ? 'deleted' : 'already_deleted', $record->zone, $record->name, $resource);

        return $result;
    }

    /**
     * Tracks a record that already exists in the provider. A new row is owned only when the record has this instance's
     * ownership comment with a uuid that no row uses: Coolify created it, but the worker stopped before the row was saved.
     * An owned row whose provider comment no longer matches loses its ownership. $newRecordId is the provider id after a
     * change of the type.
     *
     * @param  array{id: string, comment: string|null}  $remote
     */
    private function trackExistingRecord(DnsProviderZone $zone, array $remote, string $type, string $name, string $content, ?Model $resource, ?string $newRecordId = null): ManagedDnsRecord
    {
        $record = ManagedDnsRecord::query()->firstOrNew(['dns_provider_zone_id' => $zone->id, 'provider_record_id' => $remote['id']]);
        $record->fill([
            'provider_record_id' => $newRecordId ?? $remote['id'],
            'team_id' => $zone->integrationToken->team_id, 'integration_token_id' => $zone->integration_token_id,
            'type' => $type, 'name' => $name, 'content' => $content,
        ]);
        if (! $record->exists) {
            $uuid = ManagedDnsRecord::uuidFromOwnershipComment($remote['comment']);
            $record->owned = $uuid !== null && ! ManagedDnsRecord::query()->where('uuid', $uuid)->exists();
            if ($record->owned) {
                $record->uuid = $uuid;
            }
        } elseif ($remote['comment'] !== $record->ownershipComment()) {
            $record->owned = false;
        }
        $record->save();
        if ($resource !== null) {
            $record->addReference($resource);
        }

        return $record;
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
            'provider' => $zone->integrationToken->provider,
            'zone' => $zone->name,
        ]);
    }

    private function api(IntegrationToken $token): DnsProviderApi
    {
        return match ($token->provider) {
            'cloudflare' => app(CloudflareDnsApi::class),
            'hetzner' => app(HetznerDnsApi::class),
            'digitalocean' => app(DigitalOceanDnsApi::class),
            default => throw new RuntimeException("{$token->providerName()} is not a DNS provider."),
        };
    }
}
