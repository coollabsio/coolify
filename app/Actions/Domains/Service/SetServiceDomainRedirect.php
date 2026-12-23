<?php

namespace App\Actions\Domains\Service;

use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Actions\Domains\ServiceDomains;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The www redirect of a service application (Livewire Project\Service\Domains::setServiceRedirect()). A www or
 * non-www redirect adds the missing counterpart domains first; that save can need the user ($result->conflicts).
 */
class SetServiceDomainRedirect
{
    use AsAction;

    /**
     * @param  mixed  $value  the submitted direction of the service application
     */
    public function handle(ServiceDomains $domains, int $serviceApplicationId, mixed $value, DomainResult $result): void
    {
        try {
            Gate::authorize('update', $domains->service);

            $app = $domains->findServiceApp($serviceApplicationId);
            if (! $app) {
                $result->toast('error', 'Service application not found.');

                return;
            }

            DomainUrls::validate("serviceRedirects.{$serviceApplicationId}", $value, $result);
            $redirect = DomainUrls::normalizeRedirect(is_string($value) ? $value : null);
            $result->data['serviceRedirect'] = [$serviceApplicationId, $redirect];
            $result->data['pendingRedirectServiceApplicationId'] = $serviceApplicationId;

            $addedDomains = [];
            $changedFields = [];
            $saved = DB::transaction(function () use ($domains, $app, $redirect, &$addedDomains, &$changedFields, $result): bool {
                // Promote the optional www/non-www suggestion to a real domain for redirects.
                if (in_array($redirect, ['www', 'non-www'], true)) {
                    $domainsBeforePairing = collect(DomainUrls::split($app->fqdn));
                    if (! $domains->ensureWwwNonWwwPairsConfigured($result, $app)) {
                        return false;
                    }
                    $app->refresh();
                    $addedDomains = collect(DomainUrls::split($app->fqdn))->diff($domainsBeforePairing)->values()->all();
                }

                $message = $domains->missingRedirectDomainMessage($redirect, collect(DomainUrls::split($app->fqdn)));
                if ($message !== null) {
                    $result->toast('error', $message);

                    return false;
                }

                $app->redirect = $redirect;
                $changedFields = auditChangedFields($app);
                $app->save();
                updateCompose($app);
                $domains->service->parse();

                return true;
            });

            if (! $saved) {
                return;
            }
            $domains->auditServiceApplicationUpdate($app, $changedFields);

            $result->pending(null);
            $domains->forceSaveDomains = false;
            $domains->forceRemovePort = false;
            $result->toast('success', 'Redirect updated.');
            $result->event('configurationChanged');
            $domains->pruneDomainDnsStatusesToCurrentDomains();
            $domains->refresh();
            $domains->queueUrlsDns($addedDomains, $app, $result);
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }
}
