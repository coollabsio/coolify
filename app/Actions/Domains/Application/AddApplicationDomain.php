<?php

namespace App\Actions\Domains\Application;

use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\Dns\ConfigureDnsForNewDomains;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Support\DomainPortOverrides;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Add domain" of the application Domains page (Livewire Project\Application\Domains::addDomain() and
 * Sections\DomainsSection::add()): adds a domain and its www/non-www counterpart to the application or a compose
 * service, then lets a connected DNS provider create the records or queues DNS checks.
 *
 * Needs the user for a conflict with other resources ($result->conflicts; repeat with forceSaveDomains) or an
 * unrecognized internal port ($result->unrecognizedPort; repeat with forceUseUnknownPort).
 */
class AddApplicationDomain
{
    use AsAction;

    /**
     * @param  array<string, mixed>  $parts  the domain input (scheme, host, port, path)
     */
    public function handle(ApplicationDomains $domains, string $newDomain, array $parts, bool $partsChanged, ?string $service, DomainResult $result): void
    {
        try {
            Gate::authorize('update', $domains->application);

            if ($domains->labelsAreWritable) {
                $result->toast('error', 'Domains cannot be edited while container labels are writable. Set domains in the Labels section on General.');

                return;
            }

            $newDomain = DomainUrls::formValue($newDomain, $parts, $partsChanged);
            $result->data['newDomain'] = $newDomain;
            DomainUrls::validate('newDomain', $newDomain, $result);

            $normalized = ValidationPatterns::normalizeApplicationDomains($newDomain);
            if (blank($normalized)) {
                $result->fieldError('newDomain', 'Please enter a valid domain URL.');

                return;
            }

            $newUrls = DomainUrls::split($normalized);
            $pairedUrls = collect($newUrls)
                ->map(fn (string $url) => DomainUrls::wwwCounterpartUrl($url))
                ->filter()
                ->values()
                ->all();
            $current = $domains->currentDomainList($service);
            $currentCanonicalDomains = $current->map(fn (string $url): string => DomainPortOverrides::withoutPort($url));

            foreach ($newUrls as $url) {
                if ($currentCanonicalDomains->contains(DomainPortOverrides::withoutPort($url))) {
                    $result->fieldError('newDomain', "Domain {$url} is already configured.");

                    return;
                }
            }

            $port = DomainUrls::portFromParts(DomainUrls::parts($parts));
            if ($domains->shouldConfirmPort($port, serviceName: $service)) {
                $result->unrecognizedPort = $port;

                return;
            }

            $merged = $current->merge($newUrls)->merge($pairedUrls)->unique()->values();
            $result->pending('add');
            if (! $domains->saveDomainList($result, $merged, $service)) {
                return;
            }

            $domains->forceSaveDomains = false;
            $result->pending(null);
            $domains->forceUseUnknownPort = false;
            $result->data['saved'] = true;
            $result->event('close-modal');
            $domains->refresh();
            $addedUrls = array_values(array_unique(array_merge($newUrls, $pairedUrls)));
            if (ConfigureDnsForNewDomains::run($domains, $addedUrls, $result)) {
                $result->toast('success', 'Domain added.');

                return;
            }

            $dnsChecks = collect($domains->dnsEntriesForUrls($addedUrls, $service))
                ->map(fn (string $url, string $statusKey) => [
                    'status_key' => $statusKey,
                    'url' => $url,
                    'check_id' => new_public_id(),
                ]);

            foreach ($dnsChecks as $dnsCheck) {
                $domains->markUrlsAsChecking([$dnsCheck['url']], $service, $dnsCheck['check_id']);
            }
            $domains->persistDomainDnsStatuses($dnsChecks->pluck('status_key')->all());

            $failedDnsChecks = 0;
            foreach ($dnsChecks as $dnsCheck) {
                try {
                    $domains->dispatchDnsCheck($dnsCheck['status_key'], $dnsCheck['url'], $dnsCheck['check_id']);
                } catch (\Throwable) {
                    $failedDnsChecks++;
                    $domains->markUrlsDnsCheckUnavailable([$dnsCheck['url']], $service, $dnsCheck['check_id']);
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
