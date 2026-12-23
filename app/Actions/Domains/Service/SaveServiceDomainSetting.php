<?php

namespace App\Actions\Domains\Service;

use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Actions\Domains\ServiceDomains;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The redirect settings and the search indexing of a service application (Livewire Project\Service\Domains::
 * updateForceHttps(), ::updatePermanentRedirect(), ::toggleNoindexDomain()).
 */
class SaveServiceDomainSetting
{
    use AsAction;

    /**
     * @param  'forceHttpsRedirects'|'permanentRedirects'  $setting
     */
    public function handle(ServiceDomains $domains, string $setting, int $serviceApplicationId, bool $enabled, DomainResult $result): void
    {
        $application = $domains->service->applications()->findOrFail($serviceApplicationId);
        Gate::authorize('update', $application);

        DomainUrls::validate("{$setting}.{$serviceApplicationId}", $enabled, $result);

        if ($setting === 'forceHttpsRedirects') {
            $application->is_force_https_enabled = $enabled;
        } else {
            $application->is_permanent_redirect_enabled = $enabled;
        }
        $changedFields = auditChangedFields($application);
        $application->save();
        $domains->auditServiceApplicationUpdate($application, $changedFields);
        $domains->service->parse();
        $domains->refresh();
        $result->refreshChecker();
        $result->toast('success', $setting === 'forceHttpsRedirects' ? 'HTTP to HTTPS redirect updated.' : 'Redirect type updated.');
    }

    public static function indexing(ServiceDomains $domains, int $serviceApplicationId, string $domain, string|bool $indexing, DomainResult $result): void
    {
        $application = $domains->service->applications()->findOrFail($serviceApplicationId);
        Gate::authorize('update', $application);

        $noindex = $indexing === true || $indexing === 'noindex';
        $noindexDomains = $application->noindexDomains();
        $noindexDomains = $noindex ? $noindexDomains->push($domain) : $noindexDomains->reject(fn (string $item) => $item === $domain);

        $application->setNoindexDomains($noindexDomains);
        $changedFields = auditChangedFields($application);
        $application->save();
        $domains->auditServiceApplicationUpdate($application, $changedFields);
        $domains->service->parse();
        $domains->refresh();
        $result->refreshChecker();
        $result->toast('success', 'Search engine indexing updated.');
    }
}
