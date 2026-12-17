<?php

namespace App\Actions\Service;

use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Services\Dns\ResourceDnsRecords;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The save of Livewire Project\Service\Index::submitApplication() / submitDatabase() and of their Svelte endpoint:
 * saves the filled attributes of a compose application or database, writes the audit log, queues the DNS record
 * changes of an application, and writes the attributes back into the Compose file. The caller authorizes `update`,
 * validates, and fills the attributes.
 */
class SaveServiceSubResource
{
    use AsAction;

    /**
     * @param  array<int, string>|null  $previousDnsHostnames  Application: the managed hostnames before the change (ManagedDnsRecordCleanup::hostnamesOf()).
     * @param  array<int, string>|null  $previousServiceDnsHostnames  Application: the hostnames of the service before the change.
     */
    public function handle(ServiceApplication|ServiceDatabase $resource, ?array $previousDnsHostnames = null, ?array $previousServiceDnsHostnames = null): void
    {
        $changedFields = auditChangedFields($resource);
        $resource->save();
        AuditServiceSubResource::updated($resource, $changedFields);
        $resource->refresh();
        if ($resource instanceof ServiceApplication && $previousDnsHostnames !== null && $previousServiceDnsHostnames !== null) {
            $service = $resource->service;
            app(ManagedDnsRecordCleanup::class)->queueReleaseOfRemovedHostnames($resource, $previousDnsHostnames, $service->team()->id);
            app(ResourceDnsRecords::class)->queueAutomaticRecords($service, $previousServiceDnsHostnames);
        }
        updateCompose($resource);
    }
}
