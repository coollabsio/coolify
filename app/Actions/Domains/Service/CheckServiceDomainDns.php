<?php

namespace App\Actions\Domains\Service;

use App\Actions\Domains\DomainResult;
use App\Actions\Domains\ServiceDomains;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Check DNS" of one domain row or "Check all DNS" of a service (Livewire Project\Service\Domains::checkDomainDns()
 * and ::checkAllDns()): queues a DNS check job per domain.
 */
class CheckServiceDomainDns
{
    use AsAction;

    /**
     * @param  int|null  $index  the row of $domains->domainRows; null checks all rows
     */
    public function handle(ServiceDomains $domains, ?int $index, DomainResult $result): void
    {
        Gate::authorize('update', $domains->service);

        if ($index !== null && ! isset($domains->domainRows[$index])) {
            return;
        }

        $rows = $index === null ? $domains->domainRows : [$domains->domainRows[$index]];
        foreach ($rows as $row) {
            $application = $domains->findServiceApp((int) $row['service_application_id']);
            if ($application) {
                $domains->queueUrlsDns([$row['url']], $application, $result);
            }
        }
    }
}
