<?php

namespace App\Actions\Domains\Application;

use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The www redirect of an application (Livewire Project\Application\Domains::setRedirect()) or of one compose service
 * (::setServiceRedirect()). A www or non-www redirect adds the missing counterpart domains first; that save can
 * need the user like AddApplicationDomain ($result->conflicts).
 */
class SetApplicationDomainRedirect
{
    use AsAction;

    /** The redirect messages of the Livewire component. */
    public const MESSAGES = [
        'redirect.required' => 'The Redirect setting is required.',
        'redirect.string' => 'The Redirect setting must be a string.',
        'redirect.in' => 'The Redirect setting must be both, www, or non-www.',
        'serviceRedirects.*.in' => 'The Redirect setting must be both, www, or non-www.',
    ];

    public function handle(ApplicationDomains $domains, string $redirect, DomainResult $result): void
    {
        $application = $domains->application;

        try {
            Gate::authorize('update', $application);

            if ($domains->isCompose) {
                $result->toast('error', 'Set the redirect direction per compose service.');

                return;
            }

            DomainUrls::validate('redirect', $redirect, $result, self::MESSAGES);

            $application->redirect = $redirect;

            // www / non-www redirects need both hosts configured as real domains so the
            // proxy can serve the canonical host and redirect the other. Auto-add missing
            // counterparts instead of leaving them as optional suggestions.
            $addedDomains = [];
            if (in_array($redirect, ['www', 'non-www'], true)) {
                $domainsBeforePairing = $domains->currentDomainList();
                if (! $domains->ensureWwwNonWwwPairsConfigured($result, null)) {
                    return;
                }

                $application->refresh();
                $application->redirect = $redirect;
                $addedDomains = $domains->currentDomainList()->diff($domainsBeforePairing)->values()->all();
            }

            $message = $domains->missingRedirectDomainMessage($redirect, collect($application->fqdns));
            if ($message !== null) {
                $result->toast('error', $message);

                return;
            }

            $application->save();
            $result->pending(null);
            $domains->forceSaveDomains = false;
            $domains->resetDefaultLabels($result);
            $result->toast('success', 'Redirect updated.');
            $domains->refresh();
            $domains->queueUrlsDns($addedDomains, $result);
            $domains->pruneDomainDnsStatusesToCurrentDomains();
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }

    /**
     * The www redirect of one compose service. $value is the submitted direction of that service (null: none).
     */
    public static function forService(ApplicationDomains $domains, string $serviceName, mixed $value, DomainResult $result): void
    {
        $application = $domains->application;

        try {
            Gate::authorize('update', $application);

            if (! $domains->isCompose) {
                $result->toast('error', 'Per-service redirect is only available for Docker Compose applications.');

                return;
            }

            // modal-confirmation passes string args with surrounding quotes intact.
            $serviceName = trim($serviceName, " \t\n\r\0\x0B'\"");

            if (blank($serviceName)) {
                $result->toast('error', 'A service is required.');

                return;
            }

            $wireKey = ApplicationDomains::serviceRedirectWireKey($serviceName);
            $value = is_string($value) || is_numeric($value) ? DomainUrls::normalizeRedirect((string) $value) : 'both';
            DomainUrls::validate("serviceRedirects.{$wireKey}", $value, $result, self::MESSAGES);
            $redirect = DomainUrls::normalizeRedirect($value);
            $result->data['serviceRedirect'] = [$wireKey, $redirect];
            $result->data['pendingRedirectService'] = $serviceName;

            // Promote the optional www/non-www suggestion to a real domain for redirects.
            $addedDomains = [];
            if (in_array($redirect, ['www', 'non-www'], true)) {
                $domainsBeforePairing = $domains->currentDomainList($serviceName);
                if (! $domains->ensureWwwNonWwwPairsConfigured($result, $serviceName)) {
                    return;
                }
                // Ensure we re-read domains after pair save before writing redirect.
                $application->refresh();
                $addedDomains = $domains->currentDomainList($serviceName)->diff($domainsBeforePairing)->values()->all();
            }

            $allDomains = $application->docker_compose_domains
                ? json_decode($application->docker_compose_domains, true)
                : [];
            if (! is_array($allDomains)) {
                $allDomains = [];
            }

            $existing = is_array($allDomains[$serviceName] ?? null) ? $allDomains[$serviceName] : [];
            $allDomains[$serviceName] = array_merge($existing, ['redirect' => $redirect]);

            // Keep domain key present when only redirect is set.
            if (! array_key_exists('domain', $allDomains[$serviceName])) {
                $allDomains[$serviceName]['domain'] = null;
            }

            $application->docker_compose_domains = json_encode($allDomains);
            $application->save();

            $message = $domains->missingRedirectDomainMessage($redirect, $domains->currentDomainList($serviceName));
            if ($message !== null) {
                $result->toast('error', $message);

                return;
            }

            $result->pending(null);
            $domains->forceSaveDomains = false;
            $domains->resetDefaultLabels($result);
            $result->toast('success', "Redirect updated for {$serviceName}.");
            $domains->refresh();
            $domains->queueUrlsDns($addedDomains, $result, $serviceName);
            $domains->pruneDomainDnsStatusesToCurrentDomains();
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }
}
