<?php

namespace App\Actions\Domains\Application;

use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\DomainResult;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Generate domain" of the application Domains page (Livewire Project\Application\Domains::generateDomain() and
 * Sections\DomainsSection::generate()): adds a domain on the wildcard domain of the server, completes the
 * www/non-www pairs of a www redirect, and checks DNS right away.
 */
class GenerateApplicationDomain
{
    use AsAction;

    public function handle(ApplicationDomains $domains, ?string $serviceName, ?string $newDomainService, DomainResult $result): void
    {
        $application = $domains->application;

        try {
            Gate::authorize('update', $application);

            if ($domains->labelsAreWritable) {
                $result->toast('error', 'Domains cannot be edited while container labels are writable.');

                return;
            }

            $server = data_get($application, 'destination.server');
            if (! $server) {
                $result->toast('error', 'No server found for this application.');

                return;
            }

            if ($domains->isCompose) {
                $serviceName = $serviceName ?: $newDomainService ?: ($domains->composeServices[0] ?? null);
                if (! $serviceName) {
                    $result->toast('error', 'No compose service available for domain generation.');

                    return;
                }

                $domain = generateUrl(server: $server, random: new_public_id());
                $merged = $domains->currentDomainList($serviceName)->push($domain)->unique()->values();

                if (! $domains->saveDomainList($result, $merged, $serviceName, checkConflicts: false)) {
                    return;
                }

                $pairedUrls = $domains->syncRedirectDomainPairs($result, $serviceName);
                $result->data['saved'] = true;
                $result->event('close-modal');
                $result->toast('success', 'Domain generated.');
                $domains->refresh();
                $domains->checkUrlsDns(array_values(array_unique(array_merge([$domain], $pairedUrls))), $serviceName);

                return;
            }

            $fqdn = generateUrl(server: $server, random: $application->uuid);
            $merged = $domains->currentDomainList()->push($fqdn)->unique()->values();
            if (! $domains->saveDomainList($result, $merged, null, checkConflicts: false)) {
                return;
            }

            $pairedUrls = $domains->syncRedirectDomainPairs($result, null);
            $result->data['saved'] = true;
            $result->event('close-modal');
            $result->toast('success', 'Domain generated.');
            $domains->refresh();
            $domains->checkUrlsDns(array_values(array_unique(array_merge([$fqdn], $pairedUrls))));
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }
}
