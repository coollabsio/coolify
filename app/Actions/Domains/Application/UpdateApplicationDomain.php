<?php

namespace App\Actions\Domains\Application;

use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\Dns\ConfigureDnsForNewDomains;
use App\Actions\Domains\Dns\ReleaseManagedDns;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Save" of the Domain settings dialog of an application (Livewire Project\Application\Domains::updateDomain() and
 * Sections\DomainsSection::update()): changes one domain, its search indexing, and the www redirect of the
 * application or compose service. A regenerated hostname also moves the www/non-www counterpart.
 *
 * Needs the user like AddApplicationDomain.
 */
class UpdateApplicationDomain
{
    use AsAction;

    /**
     * @param  int  $index  the edited row of $domains->domainRows
     * @param  array{domain: string, parts: array<string, mixed>, partsChanged: bool, service: ?string, indexing: string, redirect: string, originalRedirect: string, wasRegenerated: bool, generatedHost: ?string}  $edit
     */
    public function handle(ApplicationDomains $domains, ?int $index, array $edit, DomainResult $result): void
    {
        $application = $domains->application;

        try {
            Gate::authorize('update', $application);

            if ($domains->labelsAreWritable) {
                $result->toast('error', 'Domains cannot be edited while container labels are writable.');

                return;
            }

            if ($index === null || ! isset($domains->domainRows[$index])) {
                return;
            }

            $editingDomain = DomainUrls::formValue($edit['domain'], $edit['parts'], $edit['partsChanged']);
            $result->data['editingDomain'] = $editingDomain;
            DomainUrls::validate('editingDomain', $editingDomain, $result);
            DomainUrls::validate('editingIndexing', $edit['indexing'], $result);
            DomainUrls::validate('editingRedirect', $edit['redirect'], $result);

            $normalized = ValidationPatterns::normalizeApplicationDomains($editingDomain);
            if (blank($normalized) || count(DomainUrls::split($normalized)) !== 1) {
                $result->fieldError('editingDomain', 'Please enter a single valid domain URL.');

                return;
            }

            $newUrl = DomainUrls::split($normalized)[0];
            $oldUrl = $domains->domainRows[$index]['url'];
            $service = $edit['service'];
            if (blank(DomainUrlParts::split($newUrl)['port'] ?? null)) {
                $portOverrides = $application->domain_port_overrides ?? [];
                unset($portOverrides[DomainPortOverrides::withoutPort($oldUrl)]);
                unset($portOverrides[DomainPortOverrides::withoutPort($newUrl)]);
                $application->domain_port_overrides = $portOverrides ?: null;
            }

            $current = $domains->currentDomainList($service);
            $otherCanonicalDomains = $current
                ->reject(fn (string $url): bool => $url === $oldUrl)
                ->map(fn (string $url): string => DomainPortOverrides::withoutPort($url));
            if ($otherCanonicalDomains->contains(DomainPortOverrides::withoutPort($newUrl))) {
                $result->fieldError('editingDomain', "Domain {$newUrl} is already configured.");

                return;
            }

            $port = DomainUrls::portFromParts(DomainUrls::parts($edit['parts']));
            if ($domains->shouldConfirmPort($port, $domains->currentRowPort($oldUrl), $service)) {
                $result->unrecognizedPort = $port;

                return;
            }

            $replacements = [$oldUrl => $newUrl];
            if ($edit['wasRegenerated'] && filled($edit['generatedHost']) && in_array($edit['redirect'], ['www', 'non-www'], true)) {
                $oldCounterpartHost = parse_url((string) DomainUrls::wwwCounterpartUrl($oldUrl, true), PHP_URL_HOST);
                $oldCounterpart = $current->first(fn (string $url): bool => parse_url($url, PHP_URL_HOST) === $oldCounterpartHost);
                if (is_string($oldCounterpart)) {
                    $counterpartParts = DomainUrlParts::split($oldCounterpart);
                    $counterpartPort = $domains->currentRowPort($oldCounterpart);
                    if ($counterpartPort !== null) {
                        $counterpartParts['port'] = (string) $counterpartPort;
                    }
                    $counterpartParts['host'] = DomainUrls::regeneratedHost($counterpartParts['host'], $edit['generatedHost']);
                    $replacements[$oldCounterpart] = DomainUrlParts::compose(...$counterpartParts);
                }
            }

            $updated = $current->map(fn (string $url) => $replacements[$url] ?? $url)->unique()->values();
            if ($edit['redirect'] !== $edit['originalRedirect'] && in_array($edit['redirect'], ['www', 'non-www'], true)) {
                foreach ($updated->all() as $url) {
                    $counterpart = DomainUrls::wwwCounterpartUrl($url, true);
                    $counterpartHost = is_string($counterpart) ? parse_url($counterpart, PHP_URL_HOST) : null;
                    $hasCounterpart = filled($counterpartHost) && $updated->contains(
                        fn (string $candidate): bool => parse_url($candidate, PHP_URL_HOST) === $counterpartHost
                    );
                    if (filled($counterpart) && ! $hasCounterpart) {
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

            $noindexDomains = $application->noindexDomains();
            foreach ($replacements as $previousUrl => $replacementUrl) {
                $wasNoindexed = $previousUrl === $oldUrl
                    ? $edit['indexing'] === 'noindex'
                    : $application->isDomainNoindexed($previousUrl);
                $noindexDomains = $noindexDomains->reject(fn (string $domain): bool => $domain === $previousUrl);
                if ($wasNoindexed) {
                    $noindexDomains->push($replacementUrl);
                }
            }
            if ($domains->isCompose) {
                $allDomains = json_decode($application->docker_compose_domains ?: '[]', true);
                $existing = is_array($allDomains[$service] ?? null) ? $allDomains[$service] : [];
                $allDomains[$service] = array_merge($existing, ['redirect' => $edit['redirect']]);
                $application->docker_compose_domains = json_encode($allDomains);
            } else {
                $application->redirect = $edit['redirect'];
            }

            $result->pending('update');
            $previousDnsHostnames = ReleaseManagedDns::hostnamesOf($application);
            if (! $domains->saveDomainList($result, $updated, $service, noindexDomains: $noindexDomains)) {
                return;
            }

            ReleaseManagedDns::afterEdit($application, $previousDnsHostnames, $domains->dnsTeamId(), $result);
            $domains->resetDefaultLabels($result);

            $domains->forceSaveDomains = false;
            $result->pending(null);
            $domains->forceUseUnknownPort = false;
            $result->data['saved'] = true;
            $result->event('edit-domain-saved');
            $result->toast('success', 'Domain updated.');
            $domains->refresh();
            $urlsToCheck = ConfigureDnsForNewDomains::afterEdit($domains, $urlsToCheck, $previousDnsHostnames, $result);
            if ($urlsToCheck !== []) {
                $domains->queueUrlsDns($urlsToCheck, $result, $service);
            }
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }
}
