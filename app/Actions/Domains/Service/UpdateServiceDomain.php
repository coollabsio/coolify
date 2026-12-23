<?php

namespace App\Actions\Domains\Service;

use App\Actions\Domains\Dns\ConfigureDnsForNewDomains;
use App\Actions\Domains\Dns\ReleaseManagedDns;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Actions\Domains\ServiceDomains;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Save" of the Domain settings dialog of a service (Livewire Project\Service\Domains::updateDomain() and
 * Sections\ServiceDomainsSection::update()): changes one domain, its search indexing, and the www redirect of its
 * service application. For a service application with several endpoints, the port of the selected endpoint is set on
 * the domain. Needs the user like AddServiceDomain.
 */
class UpdateServiceDomain
{
    use AsAction;

    /**
     * @param  int|null  $index  the edited row of $domains->domainRows
     * @param  array{domain: string, parts: array<string, mixed>, partsChanged: bool, serviceApplicationId: ?int, indexing: string, redirect: string, originalRedirect: string, wasRegenerated: bool, generatedHost: ?string, endpoint?: ?string}  $edit
     */
    public function handle(ServiceDomains $domains, ?int $index, array $edit, DomainResult $result): void
    {
        try {
            Gate::authorize('update', $domains->service);

            if ($index === null || ! isset($domains->domainRows[$index])) {
                return;
            }

            $editingDomainParts = DomainUrls::parts($edit['parts']);
            $editingRow = $domains->domainRows[$index];
            if (
                ! ($editingRow['has_port_override'] ?? false)
                && (string) ($editingDomainParts['port'] ?? '') === (string) ($editingRow['internal_port'] ?? '')
            ) {
                $editingDomainParts['port'] = '';
            }
            $app = $domains->findServiceApp($edit['serviceApplicationId']);
            $selectedEndpoint = $app ? $domains->selectedEndpoint($app, $edit['endpoint'] ?? null) : null;
            if ($selectedEndpoint) {
                $editingDomainParts['port'] = (string) $selectedEndpoint->port;
            }
            $editingDomain = DomainUrls::formValue($edit['domain'], $editingDomainParts, $edit['partsChanged']);
            $result->data['editingDomain'] = $editingDomain;
            DomainUrls::validate('editingDomain', $editingDomain, $result);
            DomainUrls::validate('editingIndexing', $edit['indexing'], $result);
            DomainUrls::validate('editingRedirect', $edit['redirect'], $result);

            if (! $app) {
                return;
            }

            $normalized = ValidationPatterns::normalizeApplicationDomains($editingDomain);
            if (blank($normalized) || count(DomainUrls::split($normalized)) !== 1) {
                $result->fieldError('editingDomain', 'Please enter a single valid domain URL.');

                return;
            }

            $newUrl = DomainUrls::split($normalized)[0];
            $oldUrl = $editingRow['url'];
            $current = collect(DomainUrls::split($app->fqdn));
            if (blank(DomainUrlParts::split($newUrl)['port'] ?? null)) {
                $portOverrides = $app->domain_port_overrides ?? [];
                unset($portOverrides[DomainPortOverrides::withoutPort($oldUrl)]);
                unset($portOverrides[DomainPortOverrides::withoutPort($newUrl)]);
                $app->domain_port_overrides = $portOverrides ?: null;
            }

            $otherCanonicalDomains = $current
                ->reject(fn (string $url): bool => $url === $oldUrl)
                ->map(fn (string $url): string => DomainPortOverrides::withoutPort($url));
            if ($otherCanonicalDomains->contains(DomainPortOverrides::withoutPort($newUrl))) {
                $result->fieldError('editingDomain', "Domain {$newUrl} is already configured for this service.");

                return;
            }

            $replacements = [$oldUrl => $newUrl];
            if ($edit['wasRegenerated'] && filled($edit['generatedHost']) && in_array($edit['redirect'], ['www', 'non-www'], true)) {
                $oldCounterpartHost = parse_url((string) DomainUrls::wwwCounterpartUrl($oldUrl, true), PHP_URL_HOST);
                $oldCounterpart = $current->first(fn (string $url): bool => parse_url($url, PHP_URL_HOST) === $oldCounterpartHost);
                if (is_string($oldCounterpart)) {
                    $parts = DomainUrlParts::split($oldCounterpart);
                    $port = ($app->domain_port_overrides ?? [])[DomainPortOverrides::withoutPort($oldCounterpart)] ?? null;
                    $parts['port'] = filled($port) ? (string) $port : $parts['port'];
                    $parts['host'] = DomainUrls::regeneratedHost($parts['host'], $edit['generatedHost']);
                    $replacements[$oldCounterpart] = DomainUrlParts::compose(...$parts);
                }
            }
            $updated = $current->map(fn (string $url) => $replacements[$url] ?? $url)->unique()->values();
            if ($edit['redirect'] !== $edit['originalRedirect'] && in_array($edit['redirect'], ['www', 'non-www'], true)) {
                foreach ($updated->all() as $url) {
                    $counterpart = DomainUrls::wwwCounterpartUrl($url, true);
                    $host = is_string($counterpart) ? parse_url($counterpart, PHP_URL_HOST) : null;
                    if (filled($counterpart) && ! $updated->contains(fn (string $candidate): bool => parse_url($candidate, PHP_URL_HOST) === $host)) {
                        $updated->push($counterpart);
                    }
                }
            }
            $urlsToCheck = $updated
                ->reject(fn (string $url): bool => $current->contains(
                    fn (string $existingUrl): bool => ! DomainUrlParts::hasDnsRelevantChange($existingUrl, $url)
                ))
                ->map(fn (string $url): string => DomainPortOverrides::withoutPort($url))
                ->unique()
                ->values()
                ->all();
            $noindexDomains = $app->noindexDomains();
            foreach ($replacements as $previousUrl => $replacementUrl) {
                $isNoindexed = $previousUrl === $oldUrl ? $edit['indexing'] === 'noindex' : $app->isDomainNoindexed($previousUrl);
                $noindexDomains = $noindexDomains->reject(fn (string $domain): bool => $domain === $previousUrl);
                if ($isNoindexed) {
                    $noindexDomains->push($replacementUrl);
                }
            }
            $result->pending('update');
            $previousDnsHostnames = ReleaseManagedDns::hostnamesOf($app);

            if (! $domains->saveDomainListForApp($result, $app, $updated, noindexDomains: $noindexDomains, redirect: $edit['redirect'])) {
                return;
            }

            ReleaseManagedDns::afterEdit($app, $previousDnsHostnames, $domains->dnsTeamId(), $result);

            $result->data['saved'] = true;
            $result->event('edit-domain-saved');
            $domains->forceSaveDomains = false;
            $domains->forceRemovePort = false;
            $result->pending(null);
            $result->toast('success', 'Domain updated.');
            $domains->refresh();
            $urlsToCheck = ConfigureDnsForNewDomains::afterEdit($domains, $urlsToCheck, $previousDnsHostnames, $result);
            if ($urlsToCheck !== []) {
                $domains->queueUrlsDns($urlsToCheck, $app, $result);
            }
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }
}
