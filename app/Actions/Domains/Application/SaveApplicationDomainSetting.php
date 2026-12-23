<?php

namespace App\Actions\Domains\Application;

use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Traits\AuditsApplicationSettings;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The Redirects settings and the search indexing of the application Domains page (Livewire
 * Project\Application\Domains::updateForceHttps(), ::updatePermanentRedirect(), ::toggleNoindexDomain()).
 */
class SaveApplicationDomainSetting
{
    use AsAction;
    use AuditsApplicationSettings;

    /**
     * @param  'isForceHttpsEnabled'|'isPermanentRedirectEnabled'  $setting
     */
    public function handle(ApplicationDomains $domains, string $setting, bool $enabled, DomainResult $result): void
    {
        $application = $domains->application;
        Gate::authorize('update', $application);
        DomainUrls::validate($setting, $enabled, $result);

        if ($setting === 'isForceHttpsEnabled') {
            $application->settings->is_force_https_enabled = $enabled;
        } else {
            $application->settings->is_permanent_redirect_enabled = $enabled;
        }
        $this->saveApplicationSettingsWithAudit($application);
        $domains->resetDefaultLabels($result);
        $result->refreshChecker();
        $result->toast('success', $setting === 'isForceHttpsEnabled' ? 'HTTP to HTTPS redirect updated.' : 'Redirect type updated.');
    }

    public static function indexing(ApplicationDomains $domains, string $domain, string|bool $indexing, DomainResult $result): void
    {
        $application = $domains->application;
        Gate::authorize('update', $application);

        $noindex = $indexing === true || $indexing === 'noindex';
        $noindexDomains = $application->noindexDomains();
        $noindexDomains = $noindex ? $noindexDomains->push($domain) : $noindexDomains->reject(fn (string $item) => $item === $domain);

        $application->setNoindexDomains($noindexDomains);
        $application->save();
        $application->refresh();
        $domains->resetDefaultLabels($result);
        $result->refreshChecker();
        $result->toast('success', 'Search engine indexing updated.');
    }
}
