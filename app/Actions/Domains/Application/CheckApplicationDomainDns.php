<?php

namespace App\Actions\Domains\Application;

use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\DomainResult;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Check DNS" of one domain row or "Check all DNS" (Livewire Project\Application\Domains::checkDomainDns() and
 * ::checkAllDns()): queues a DNS check job per domain.
 */
class CheckApplicationDomainDns
{
    use AsAction;

    /**
     * @param  int|null  $index  the row of $domains->domainRows; null checks all rows
     */
    public function handle(ApplicationDomains $domains, ?int $index, DomainResult $result): void
    {
        Gate::authorize('update', $domains->application);

        if ($index === null) {
            foreach ($domains->domainRows as $row) {
                $domains->queueUrlsDns([$row['url']], $result, $row['service'] ?? null);
            }

            return;
        }

        if (! isset($domains->domainRows[$index])) {
            return;
        }

        $row = $domains->domainRows[$index];
        $domains->queueUrlsDns([$row['url']], $result, $row['service'] ?? null);
    }
}
