<?php

namespace App\Actions\Domains\Service;

use App\Actions\Domains\Dns\ReleaseManagedDns;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Actions\Domains\ServiceDomains;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Remove domain" of the service Domains page (Livewire Project\Service\Domains::removeDomain() and
 * Sections\ServiceDomainsSection::remove()): removes one domain of a service application and releases its managed
 * DNS record (deleted at the provider only with the `deleteManagedDns` choice).
 */
class RemoveServiceDomain
{
    use AsAction;

    /**
     * @param  array<int, mixed>  $selectedActions  the checkboxes of the confirmation
     */
    public function handle(ServiceDomains $domains, int $index, array $selectedActions, DomainResult $result): void
    {
        try {
            Gate::authorize('update', $domains->service);

            if (! isset($domains->domainRows[$index]) || ($domains->domainRows[$index]['is_suggested'] ?? false)) {
                return;
            }

            $app = $domains->findServiceApp((int) $domains->domainRows[$index]['service_application_id']);
            if (! $app) {
                return;
            }

            $url = $domains->domainRows[$index]['url'];
            $updated = collect(DomainUrls::split($app->fqdn))->reject(fn (string $item) => $item === $url)->values();

            $domains->forceSaveDomains = true;
            $domains->forceRemovePort = true;
            if (! $domains->saveDomainListForApp($result, $app, $updated, checkConflicts: false)) {
                return;
            }

            ReleaseManagedDns::run($url, $app, $domains->dnsTeamId(), in_array('deleteManagedDns', $selectedActions, true), $result);

            $domains->forceSaveDomains = false;
            $domains->forceRemovePort = false;
            $result->data['saved'] = true;
            $result->toast('success', 'Domain removed.');
            $domains->pruneDomainDnsStatusesToCurrentDomains();
            $domains->refresh();
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }
}
