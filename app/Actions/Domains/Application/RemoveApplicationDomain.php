<?php

namespace App\Actions\Domains\Application;

use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\Dns\ReleaseManagedDns;
use App\Actions\Domains\DomainResult;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Remove domain" of the application Domains page (Livewire Project\Application\Domains::removeDomain() and
 * Sections\DomainsSection::remove()): removes one domain and releases its managed DNS record (deleted at the
 * provider only with the `deleteManagedDns` choice).
 */
class RemoveApplicationDomain
{
    use AsAction;

    /**
     * @param  array<int, mixed>  $selectedActions  the checkboxes of the confirmation
     */
    public function handle(ApplicationDomains $domains, int $index, array $selectedActions, DomainResult $result): void
    {
        try {
            Gate::authorize('update', $domains->application);

            if ($domains->labelsAreWritable) {
                $result->toast('error', 'Domains cannot be edited while container labels are writable.');

                return;
            }

            if (! isset($domains->domainRows[$index]) || ($domains->domainRows[$index]['is_suggested'] ?? false)) {
                return;
            }

            $url = $domains->domainRows[$index]['url'];
            $service = $domains->domainRows[$index]['service'];
            $updated = $domains->currentDomainList($service)->reject(fn (string $item) => $item === $url)->values();

            if (! $domains->saveDomainList($result, $updated, $service, checkConflicts: false)) {
                return;
            }

            ReleaseManagedDns::run($url, $domains->application, $domains->dnsTeamId(), in_array('deleteManagedDns', $selectedActions, true), $result);

            $result->data['saved'] = true;
            $result->toast('success', 'Domain removed.');
            $domains->refresh();
            $domains->pruneDomainDnsStatusesToCurrentDomains();
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }
}
