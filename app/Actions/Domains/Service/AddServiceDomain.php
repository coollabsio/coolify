<?php

namespace App\Actions\Domains\Service;

use App\Actions\Domains\Dns\ConfigureDnsForNewDomains;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Actions\Domains\ServiceDomains;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Add domain" of the service Domains page (Livewire Project\Service\Domains::addDomain() and
 * Sections\ServiceDomainsSection::add()): adds a domain to a service application, with its www/non-www counterpart
 * when the application redirects, then lets a connected DNS provider create the records or queues DNS checks. For a
 * service application with several endpoints (Garage, MinIO, Logto), the port of the selected endpoint is set on the
 * new domain.
 *
 * Needs the user for a conflict with other resources ($result->conflicts; repeat with forceSaveDomains) or a port
 * that the service does not require ($result->portRequirement; repeat with forceRemovePort).
 */
class AddServiceDomain
{
    use AsAction;

    /**
     * @param  array<string, mixed>  $parts  the domain input (scheme, host, port, path)
     * @param  string|null  $endpoint  the key of the selected endpoint; null selects the first one
     */
    public function handle(ServiceDomains $domains, string $newDomain, array $parts, bool $partsChanged, ?int $serviceApplicationId, DomainResult $result, ?string $endpoint = null): void
    {
        try {
            Gate::authorize('update', $domains->service);
            $newDomain = DomainUrls::formValue($newDomain, $parts, $partsChanged, composeWhenHostFilled: false);
            $result->data['newDomain'] = $newDomain;
            DomainUrls::validate('newDomain', $newDomain, $result);

            $app = $domains->findServiceApp($serviceApplicationId);
            if (! $app) {
                $result->toast('error', 'Select a service application.');

                return;
            }

            $normalized = ValidationPatterns::normalizeApplicationDomains($newDomain);
            if (blank($normalized)) {
                $result->fieldError('newDomain', 'Please enter a valid domain URL.');

                return;
            }

            $newUrls = DomainUrls::split($normalized);
            $selectedEndpoint = $domains->selectedEndpoint($app, $endpoint);
            if ($selectedEndpoint) {
                $newUrls = array_map(function (string $url) use ($selectedEndpoint): string {
                    $parts = DomainUrlParts::split($url);
                    if (blank($parts['host'])) {
                        return $url;
                    }
                    $parts['port'] = (string) $selectedEndpoint->port;

                    return DomainUrlParts::compose(...$parts);
                }, $newUrls);
            }
            $pairedUrls = in_array(DomainUrls::normalizeRedirect($app->redirect), ['www', 'non-www'], true)
                ? collect($newUrls)
                    ->map(fn (string $url) => DomainUrls::wwwCounterpartUrl($url))
                    ->filter()
                    ->values()
                    ->all()
                : [];
            $current = collect(DomainUrls::split($app->fqdn));
            $currentCanonicalDomains = $current->map(fn (string $url): string => DomainPortOverrides::withoutPort($url));
            foreach ($newUrls as $url) {
                if ($currentCanonicalDomains->contains(DomainPortOverrides::withoutPort($url))) {
                    $result->fieldError('newDomain', "Domain {$url} is already configured for this service.");

                    return;
                }
            }

            $merged = $current->merge($newUrls)->merge($pairedUrls)->unique()->values();
            $result->pending('add');

            if (! $domains->saveDomainListForApp($result, $app, $merged)) {
                return;
            }

            $result->data['saved'] = true;
            $domains->forceSaveDomains = false;
            $domains->forceRemovePort = false;
            $result->pending(null);
            $result->event('close-modal');
            $domains->refresh();
            $addedUrls = array_values(array_unique(array_merge($newUrls, $pairedUrls)));
            if (ConfigureDnsForNewDomains::run($domains, $addedUrls, $result)) {
                $result->toast('success', 'Domain added.');

                return;
            }

            $serviceApplicationId = (int) $app->id;
            $dnsChecks = collect($addedUrls)->map(fn (string $url) => [
                'url' => $url,
                'check_id' => new_public_id(),
            ]);

            foreach ($dnsChecks as $dnsCheck) {
                $domains->markUrlsAsChecking([$dnsCheck['url']], $serviceApplicationId, $dnsCheck['check_id']);
            }
            $domains->persistDomainDnsStatuses($dnsChecks->pluck('url')->all());

            $failedDnsChecks = 0;
            foreach ($dnsChecks as $dnsCheck) {
                try {
                    $domains->dispatchDnsCheck($app, $dnsCheck['url'], $dnsCheck['check_id']);
                } catch (\Throwable) {
                    $failedDnsChecks++;
                    $domains->markUrlsDnsCheckUnavailable([$dnsCheck['url']], $serviceApplicationId, $dnsCheck['check_id']);
                }
            }

            if ($failedDnsChecks > 0) {
                $domains->persistDomainDnsStatuses();
                $result->toast('error', 'Some DNS checks could not be started. Try again from the Domains page.');
            }

            $result->toast('success', $failedDnsChecks === $dnsChecks->count()
                ? 'Domain added.'
                : 'Domain added. DNS check started.');
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }
}
