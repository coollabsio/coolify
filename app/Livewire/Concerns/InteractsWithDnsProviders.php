<?php

namespace App\Livewire\Concerns;

use App\Enums\ManagedDnsDeletionResult;
use App\Exceptions\DnsRecordConflictException;
use App\Jobs\ConfigureDnsRecordJob;
use App\Models\DnsProviderZone;
use App\Models\ManagedDnsRecord;
use App\Services\Dns\DnsRecordManager;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Services\Dns\ResourceDnsRecords;
use App\Support\DnsRecordHints;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Database\Eloquent\Model;
use Livewire\Attributes\Locked;
use RuntimeException;

trait InteractsWithDnsProviders
{
    public bool $showDnsProviderModal = false;

    #[Locked]
    public array $dnsProviderProposals = [];

    #[Locked]
    public array $dnsProviderConflicts = [];

    public bool $deleteManagedDns = true;

    public function openDnsProviderModal(): void
    {
        $this->authorizeDnsProviderChange();
        $this->loadDnsProviderProposals();
        if ($this->dnsProviderProposals === []) {
            $this->dispatch('error', 'No connected DNS provider can manage the configured domains.');

            return;
        }
        $this->showDnsProviderModal = true;
    }

    public function closeDnsProviderModal(): void
    {
        $this->showDnsProviderModal = false;
    }

    public function createManagedDnsRecord(string $hostname, int $zoneId, ?string $content = null): void
    {
        $this->authorizeDnsProviderChange();
        $hostname = strtolower($hostname);
        $dnsRecords = app(DnsRecordManager::class);
        if ($this->publicServerIpsForDnsProvider() === []) {
            $this->dispatch('error', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return;
        }
        $zone = $this->findTeamZone($zoneId, $hostname);
        $content = $this->dnsRecordContent($content);
        if ($zone === null || $content === null || ! $this->isDnsHostnameOfResource($hostname)) {
            $this->dispatch('error', 'No connected DNS provider or public server IP is available for this domain.');

            return;
        }
        $dns = app(ResourceDnsRecords::class);
        if (! $dns->mayClaimHostname($this->dnsResource(), $hostname)) {
            $this->dispatch('error', DnsRecordManager::TEAM_WIDE_ACCESS_MESSAGE);

            return;
        }
        try {
            $dnsRecords->createRecord(
                $zone,
                $hostname,
                $content,
                $this->dnsResourceForHostname($hostname),
                $this->otherDnsResourcesForHostname($hostname),
                onlyUnusedHostname: ! $dns->canUseTeamDns($this->dnsResource()),
            );
            $this->markDnsManaged($hostname, $zone->integrationToken->name);
            $this->dispatch('success', "DNS record created for {$hostname}.");
            $this->loadDnsProviderProposals();
        } catch (DnsRecordConflictException $e) {
            $this->dnsProviderConflicts[$hostname.'|'.$zoneId] = [
                'record_id' => $e->providerRecordId, 'current' => $e->currentValue, 'proposed' => $e->proposedValue,
            ];
        } catch (LockTimeoutException) {
            $this->dispatch('error', $this->dnsHostnameBusyMessage($hostname));
        } catch (\Throwable $e) {
            $this->dispatch('error', $e->getMessage());
        }
    }

    /** @param array<int, string> $urls */
    protected function hasDnsProviderForUrls(array $urls): bool
    {
        $provider = app(DnsRecordManager::class);

        return collect($urls)->contains(function (string $url) use ($provider): bool {
            $hostname = parse_url($url, PHP_URL_HOST);

            return is_string($hostname) && $provider->findZones($this->dnsTeamId(), $hostname)->isNotEmpty();
        });
    }

    /** @param array<int, string> $urls */
    protected function configureDnsAfterDomainAdd(array $urls): bool
    {
        $hostnames = collect($urls)->map(fn (string $url) => parse_url($url, PHP_URL_HOST))
            ->filter(fn ($hostname) => is_string($hostname))->map(fn (string $hostname) => strtolower($hostname))
            ->unique()->values()->all();
        $this->loadDnsProviderProposals($hostnames);
        if ($this->dnsProviderProposals === []) {
            return false;
        }
        if (blank($this->serverIp) || filter_var($this->serverIp, FILTER_VALIDATE_IP) === false) {
            return false;
        }
        $content = $this->dnsRecordContent();
        if ($content === null) {
            $this->dispatch('warning', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return false;
        }
        $this->markDnsPending($hostnames);

        $proposalsByHostname = collect($this->dnsProviderProposals)->groupBy('hostname');
        $dns = app(ResourceDnsRecords::class);
        $canConfigureAutomatically = $proposalsByHostname->every(function ($proposals, string $hostname) use ($dns): bool {
            if ($proposals->count() !== 1 || ! $dns->mayClaimHostname($this->dnsResource(), $hostname)) {
                return false;
            }

            $zone = $this->findTeamZone((int) $proposals->first()['zone_id']);

            return $zone?->integrationToken->automaticDnsEnabled() === true;
        });

        if (! $canConfigureAutomatically) {
            $this->showDnsProviderModal = true;

            return true;
        }

        $onlyUnusedHostname = ! $dns->canUseTeamDns($this->dnsResource());
        foreach ($this->dnsProviderProposals as $proposal) {
            $zone = $this->findTeamZone((int) $proposal['zone_id']);
            if ($zone === null) {
                continue;
            }

            $resource = $this->dnsResourceForHostname($proposal['hostname']);
            ConfigureDnsRecordJob::dispatch(
                $this->dnsTeamId(),
                $zone->id,
                $resource?->getMorphClass(),
                $resource?->getKey(),
                $proposal['hostname'],
                $content,
                $onlyUnusedHostname,
            );
            $this->dispatch('info', "Adding DNS record for {$proposal['hostname']}.");
        }

        return true;
    }

    /**
     * Configures DNS for the hostnames that a domain edit added, like configureDnsAfterDomainAdd() does for a new domain.
     *
     * @param  array<int, string>  $urls  the URLs of the edit that need a DNS check
     * @param  array<int, string>  $previousHostnames  the hostnames of the resource before the edit
     * @return array<int, string> the URLs that still need a DNS check
     */
    protected function configureDnsAfterDomainEdit(array $urls, array $previousHostnames): array
    {
        $addedUrls = array_values(array_filter($urls, function (string $url) use ($previousHostnames): bool {
            $hostname = parse_url($url, PHP_URL_HOST);

            return is_string($hostname) && ! in_array(strtolower($hostname), $previousHostnames, true);
        }));

        if ($addedUrls === [] || ! $this->configureDnsAfterDomainAdd($addedUrls)) {
            return $urls;
        }

        return array_values(array_diff($urls, $addedUrls));
    }

    public function openManualDnsRecords(): void
    {
        $this->authorizeDnsProviderChange();
        $this->loadDnsProviderProposals();
        $this->dispatch('open-dns-records-modal');
    }

    public function replaceManagedDnsRecord(string $hostname, int $zoneId, string $password = ''): void
    {
        $this->authorizeDnsProviderChange();
        $hostname = strtolower($hostname);
        $key = $hostname.'|'.$zoneId;
        $conflict = $this->dnsProviderConflicts[$key] ?? null;
        if ($this->publicServerIpsForDnsProvider() === []) {
            $this->dispatch('error', DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return;
        }
        $zone = $this->findTeamZone($zoneId, $hostname);
        $content = $this->dnsRecordContent($conflict['proposed'] ?? null);
        if ($conflict === null || $zone === null || $content === null || ! $this->isDnsHostnameOfResource($hostname)) {
            $this->dispatch('error', 'The DNS conflict is no longer available. Check the record again.');

            return;
        }
        $dns = app(ResourceDnsRecords::class);
        if (! $dns->mayClaimHostname($this->dnsResource(), $hostname)) {
            $this->dispatch('error', DnsRecordManager::TEAM_WIDE_ACCESS_MESSAGE);

            return;
        }
        try {
            app(DnsRecordManager::class)->replaceRecord(
                $zone,
                (string) ($conflict['record_id'] ?? ''),
                $hostname,
                $content,
                $this->dnsResourceForHostname($hostname),
                (string) ($conflict['current'] ?? ''),
                $this->otherDnsResourcesForHostname($hostname),
                onlyUnusedCoolifyRecord: ! $dns->canUseTeamDns($this->dnsResource()),
            );
            unset($this->dnsProviderConflicts[$key]);
            $this->dispatch('success', "DNS record replaced for {$hostname}.");
            $this->loadDnsProviderProposals();
        } catch (LockTimeoutException) {
            $this->dispatch('error', $this->dnsHostnameBusyMessage($hostname));
        } catch (\Throwable $e) {
            unset($this->dnsProviderConflicts[$key]);
            $this->dispatch('error', $e->getMessage());
        }
    }

    protected function loadDnsProviderProposals(?array $hostnames = null): void
    {
        $provider = app(DnsRecordManager::class);
        $hostnames ??= $this->allDomainHostnames();
        $teamId = $this->dnsTeamId();
        $target = $this->dnsRecordContent();
        $managed = ManagedDnsRecord::query()->where('team_id', $teamId)->whereIn('name', $hostnames)->pluck('id', 'name');
        $this->dnsProviderProposals = collect($hostnames)->flatMap(fn (string $hostname) => $provider->findZones($teamId, $hostname)
            ->map(fn (DnsProviderZone $zone) => [
                'hostname' => $hostname, 'zone_id' => $zone->id, 'zone' => $zone->name,
                'credential' => $zone->integrationToken->name, 'target' => $target,
                'managed' => $managed->has($hostname),
            ])->all())->values()->all();
    }

    protected function markDnsPending(array $hostnames): void
    {
        foreach ($this->domainRows as $index => $row) {
            $hostname = parse_url((string) ($row['url'] ?? ''), PHP_URL_HOST);
            if (is_string($hostname) && in_array(strtolower($hostname), $hostnames, true)) {
                $this->domainRows[$index]['dns_status'] = 'pending';
                $this->domainRows[$index]['dns_message'] = 'A connected DNS provider can create this record.';
                $this->domainRows[$index]['checked_at'] = now()->toIso8601String();
            }
        }
        $this->persistDomainDnsStatuses();
    }

    protected function markDnsManaged(string $hostname, string $credential): void
    {
        $this->markDnsStatus($hostname, 'ok', "DNS record created through {$credential}.");
    }

    private function markDnsStatus(string $hostname, string $status, string $message): void
    {
        foreach ($this->domainRows as $index => $row) {
            $rowHostname = parse_url((string) ($row['url'] ?? ''), PHP_URL_HOST);
            if (is_string($rowHostname) && strtolower($rowHostname) === strtolower($hostname)) {
                $this->domainRows[$index]['dns_status'] = $status;
                $this->domainRows[$index]['dns_message'] = $message;
                $this->domainRows[$index]['checked_at'] = now()->toIso8601String();
            }
        }
        $this->persistDomainDnsStatuses();
    }

    /**
     * The payload comes from the browser; members without update access also receive it and are ignored.
     */
    public function dnsRecordConfigurationFinished(array $event): void
    {
        if (! auth()->user()?->can('update', $this->dnsResource())) {
            return;
        }

        $event = $this->teamChannelPayload($event);

        if (! is_string($event['hostname'] ?? null) || ! is_string($event['resourceType'] ?? null)
            || ! is_scalar($event['resourceId'] ?? null) || ! is_bool($event['successful'] ?? null)
            || ! is_string($event['credential'] ?? null) || ! is_string($event['message'] ?? null)
            || ! is_numeric($event['teamId'] ?? null) || (int) $event['teamId'] !== $this->dnsTeamId()) {
            return;
        }

        $resource = $this->dnsResourceForHostname($event['hostname']);
        if ($resource === null || $resource->getMorphClass() !== $event['resourceType']
            || (string) $resource->getKey() !== (string) $event['resourceId']) {
            return;
        }

        if ($event['successful']) {
            $this->markDnsManaged($event['hostname'], $event['credential']);
            $this->dispatch('success', $event['message']);

            return;
        }

        $conflict = $event['conflict'] ?? null;
        if (is_array($conflict) && is_numeric($conflict['zone_id'] ?? null) && is_string($conflict['record_id'] ?? null)
            && is_string($conflict['current'] ?? null) && is_string($conflict['proposed'] ?? null)) {
            $this->dnsProviderConflicts[strtolower($event['hostname']).'|'.(int) $conflict['zone_id']] = [
                'record_id' => $conflict['record_id'], 'current' => $conflict['current'], 'proposed' => $conflict['proposed'],
            ];
            $this->loadDnsProviderProposals();
            $this->showDnsProviderModal = true;
        }

        $this->markDnsStatus($event['hostname'], 'failed', $event['message']);
        $this->dispatch('error', "DNS record could not be added for {$event['hostname']}: {$event['message']}");
    }

    /**
     * Releases the resource's reference to the managed DNS record of a removed URL. The provider record is deleted only when
     * $deleteRecord is set, Coolify created it, and no other resource or URL (in any team) still uses the hostname.
     */
    protected function releaseManagedDnsForUrl(string $url, ?Model $resource = null, bool $deleteRecord = true): void
    {
        $hostname = parse_url($url, PHP_URL_HOST);
        if (! is_string($hostname)) {
            return;
        }

        $resource ??= $this->dnsResourceForHostname($hostname);
        if ($resource === null) {
            return;
        }

        $result = app(ManagedDnsRecordCleanup::class)->releaseHostname($resource, $hostname, $this->dnsTeamId(), $deleteRecord);
        $this->reportManagedDnsRelease($result, 'removed');
    }

    /**
     * Captures the hostnames of a resource before a domain edit, for releaseManagedDnsForEditedDomains().
     *
     * @return array<int, string>
     */
    protected function managedDnsHostnamesOf(Model $resource): array
    {
        return app(ManagedDnsRecordCleanup::class)->hostnamesOf($resource->fresh() ?? $resource);
    }

    /**
     * Releases the hostnames that the resource no longer uses after a domain edit, like a removed domain.
     * An edit has no "also delete the DNS record" choice, so the safe default applies: only records that Coolify
     * created and that no live resource uses any more are deleted; records changed outside Coolify stay.
     *
     * @param  array<int, string>  $previousHostnames
     */
    protected function releaseManagedDnsForEditedDomains(Model $resource, array $previousHostnames): void
    {
        $result = app(ManagedDnsRecordCleanup::class)->releaseRemovedHostnames($resource, $previousHostnames, $this->dnsTeamId());
        $this->reportManagedDnsRelease($result, 'updated');
    }

    private function reportManagedDnsRelease(?ManagedDnsDeletionResult $result, string $change): void
    {
        if ($result === ManagedDnsDeletionResult::ChangedExternally) {
            $this->dispatch('warning', "The domain was {$change}, but its DNS record changed externally and was left untouched.");
        } elseif ($result === ManagedDnsDeletionResult::Failed) {
            $this->dispatch('warning', "The domain was {$change}, but the deletion of its DNS record could not be confirmed because the DNS provider did not respond. Coolify still tracks the record; check it at the DNS provider.");
        } elseif ($result === ManagedDnsDeletionResult::Busy) {
            $this->dispatch('warning', "The domain was {$change}, but another DNS change for the same hostname was in progress. Its DNS record was left untouched.");
        }
    }

    private function dnsHostnameBusyMessage(string $hostname): string
    {
        return "Another DNS change for {$hostname} is in progress. Try again in a few seconds.";
    }

    /**
     * Service domains can share a hostname across several service applications; each of them references the record.
     *
     * @return array<int, Model>
     */
    protected function otherDnsResourcesForHostname(string $hostname): array
    {
        if (property_exists($this, 'application') || ! property_exists($this, 'service') || $this->service === null) {
            return [];
        }

        $cleanup = app(ManagedDnsRecordCleanup::class);

        return $this->service->applications()->get()
            ->filter(fn (Model $application): bool => in_array(strtolower($hostname), $cleanup->hostnamesOf($application), true))
            ->values()
            ->all();
    }

    protected function authorizeDnsProviderChange(): void
    {
        $this->authorize('update', $this->dnsResource());
    }

    /** The application or service whose domains this component manages. */
    protected function dnsResource(): Model
    {
        return property_exists($this, 'application') ? $this->application : $this->service;
    }

    /**
     * Team of the resource. The session team can differ: a user can switch teams in another tab
     * while this component is still open.
     */
    protected function dnsTeamId(): int
    {
        return $this->dnsResource()->team()?->id ?? throw new RuntimeException('The resource has no team.');
    }

    /**
     * Whether the hostname belongs to a domain row of this resource. The rows are locked and built on the server;
     * form inputs such as the new or edited domain are not trusted.
     */
    protected function isDnsHostnameOfResource(string $hostname): bool
    {
        return collect($this->domainRows)->contains(function (array $row) use ($hostname): bool {
            $rowHostname = parse_url((string) ($row['url'] ?? ''), PHP_URL_HOST);

            return is_string($rowHostname) && strtolower($rowHostname) === strtolower($hostname);
        });
    }

    /**
     * Zone of the resource team. With a hostname, only a zone that manages that hostname.
     */
    protected function findTeamZone(int $zoneId, ?string $hostname = null): ?DnsProviderZone
    {
        if ($hostname !== null) {
            return app(DnsRecordManager::class)->findZones($this->dnsTeamId(), $hostname)->firstWhere('id', $zoneId);
        }

        return DnsProviderZone::query()->whereKey($zoneId)
            ->whereHas('integrationToken', fn ($query) => $query->where('team_id', $this->dnsTeamId()))->first();
    }

    /** @return array<int, string> */
    protected function publicServerIpsForDnsProvider(): array
    {
        return $this->serverDnsAddresses()->publicAddresses();
    }

    protected function dnsRecordContent(?string $requested = null): ?string
    {
        return $this->serverDnsAddresses()->recordContent($requested);
    }

    abstract protected function persistDomainDnsStatuses(): void;

    abstract protected function dnsResourceForHostname(string $hostname): ?Model;
}
