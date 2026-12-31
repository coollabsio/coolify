<?php

namespace App\Jobs;

use App\Events\DnsRecordConfigurationFinished;
use App\Exceptions\DnsRecordConflictException;
use App\Exceptions\StaleDnsRecordContentException;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Services\Dns\CloudflareDnsProvider;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Support\DnsRecordHints;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\Relation;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Facades\DB;
use Throwable;

class ConfigureDnsRecordJob implements ShouldQueue
{
    use Queueable, SerializesModels;

    /** Only a busy hostname lock is retried; any other exception fails the job at once. */
    public int $tries = 3;

    public int $maxExceptions = 1;

    public int $timeout = 30;

    public function __construct(
        public int $teamId,
        public int $zoneId,
        public ?string $resourceType,
        public int|string|null $resourceId,
        public string $hostname,
        public string $content,
        /** Set when the actor who queued the job has no write access on the whole team. */
        public bool $onlyUnusedHostname = true,
    ) {}

    /**
     * A record with another value blocks the create. Coolify replaces it only when it is a record that Coolify created
     * and that no other resource uses. Otherwise the conflict goes to the UI, where the user can replace it.
     */
    public function handle(CloudflareDnsProvider $provider): void
    {
        $zone = DnsProviderZone::query()
            ->with('integrationToken')
            ->whereKey($this->zoneId)
            ->whereHas('integrationToken', fn ($query) => $query->where('team_id', $this->teamId))
            ->firstOrFail();

        if (! DnsRecordHints::isPublicAddress($this->content)) {
            $this->finished($zone, false, DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE);

            return;
        }

        $resource = $this->resource();
        if ($resource === null && $this->resourceType !== null) {
            // The resource was deleted while the job waited, for example the preview of a closed pull request.
            return;
        }
        if ($this->previewDroppedHostname($resource)) {
            return;
        }

        try {
            try {
                $provider->createRecord(
                    $zone, $this->hostname, $this->content, $resource,
                    onlyUnusedHostname: $this->onlyUnusedHostname, onlyCurrentAddress: true,
                );
                $message = "DNS record added for {$this->hostname}.";
            } catch (DnsRecordConflictException $conflict) {
                if ($resource === null || ! app(ManagedDnsRecordCleanup::class)->isUnusedCoolifyRecord(
                    $zone, $conflict->providerRecordId, $conflict->currentComment, $this->hostname, [$resource],
                )) {
                    $this->finished($zone, false, $conflict->getMessage(), [
                        'zone_id' => $zone->id, 'record_id' => $conflict->providerRecordId,
                        'current' => $conflict->currentValue, 'proposed' => $conflict->proposedValue,
                    ]);

                    return;
                }

                $provider->replaceRecord(
                    $zone, $conflict->providerRecordId, $this->hostname, $this->content, $resource, $conflict->currentValue,
                    onlyUnusedCoolifyRecord: true, onlyCurrentAddress: true,
                );
                $message = "DNS record replaced for {$this->hostname}. It pointed to {$conflict->currentValue}, which no other resource uses.";
            }
        } catch (LockTimeoutException) {
            if ($this->attempts() < $this->tries) {
                $this->release(10 * $this->attempts());

                return;
            }

            $this->finished($zone, false, 'Another DNS change for this hostname is still in progress. Try again later.');

            return;
        } catch (StaleDnsRecordContentException) {
            // The server got another address while the job waited. A result here could hide the one of a newer job.
            return;
        } catch (Throwable $exception) {
            $this->finished($zone, false, $exception->getMessage());

            return;
        }

        if ($this->previewDroppedHostname($resource)) {
            // The domain changed before the record had its reference, so that change found no record to release.
            app(ManagedDnsRecordCleanup::class)->queueReleaseOfRemovedHostnames($resource, [$this->hostname], $this->teamId);

            return;
        }

        $this->finished($zone, true, $message);
    }

    /** True when the domains of the preview changed after the job was queued and no longer include the hostname. */
    private function previewDroppedHostname(?Model $resource): bool
    {
        return $resource instanceof ApplicationPreview
            && app(ManagedDnsRecordCleanup::class)->removedHostnames($resource, [$this->hostname]) !== [];
    }

    /** @param  array{zone_id: int, record_id: string, current: string, proposed: string}|null  $conflict */
    private function finished(DnsProviderZone $zone, bool $successful, string $message, ?array $conflict = null): void
    {
        $this->storePreviewDnsStatus($successful, $message);

        DnsRecordConfigurationFinished::dispatch(
            $this->teamId,
            $this->resourceType,
            $this->resourceId,
            $this->hostname,
            $successful,
            $zone->integrationToken->name,
            $message,
            $conflict,
        );
    }

    public function failed(?Throwable $exception): void
    {
        $this->storePreviewDnsStatus(false, 'The DNS zone is no longer available.');

        DnsRecordConfigurationFinished::dispatch(
            $this->teamId,
            $this->resourceType,
            $this->resourceId,
            $this->hostname,
            false,
            '',
            'The DNS zone is no longer available.',
        );
    }

    private function storePreviewDnsStatus(bool $successful, string $message): void
    {
        if ($this->resourceType === null || $this->resourceId === null) {
            return;
        }

        $resourceClass = Relation::getMorphedModel($this->resourceType) ?? $this->resourceType;
        if ($resourceClass !== ApplicationPreview::class) {
            return;
        }

        DB::transaction(function () use ($successful, $message): void {
            $preview = ApplicationPreview::query()->with('application')->lockForUpdate()->find($this->resourceId);
            if ($preview === null || $preview->team()?->id !== $this->teamId) {
                return;
            }

            $hostname = strtolower(rtrim(trim($this->hostname), '.'));
            $statuses = $preview->domain_dns_statuses ?? [];
            $changed = false;
            foreach ($preview->dnsDomainEntries() as $entry) {
                $entryHost = parse_url($entry['url'], PHP_URL_HOST);
                if (! is_string($entryHost) || strtolower(rtrim($entryHost, '.')) !== $hostname) {
                    continue;
                }

                $statuses[ApplicationPreview::dnsStatusKey($entry['url'], $entry['service'])] = [
                    'status' => $successful ? 'ok' : 'failed',
                    'message' => $message,
                    'check_id' => null,
                ];
                $changed = true;
            }

            if (! $changed) {
                return;
            }

            $preview->domain_dns_statuses = $statuses === [] ? null : $statuses;
            $preview->save();
        });
    }

    private function resource(): ?Model
    {
        $resourceClass = $this->resourceType === null ? null : (Relation::getMorphedModel($this->resourceType) ?? $this->resourceType);
        if ($resourceClass === null || $this->resourceId === null || ! is_subclass_of($resourceClass, Model::class)) {
            return null;
        }

        return $resourceClass::query()->find($this->resourceId);
    }
}
