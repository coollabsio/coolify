<?php

namespace App\Actions\Domains\Application;

use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Regenerate hostname" of the Domain settings dialog of an application (Livewire
 * Project\Application\Domains::regenerateEditingDomain()): a new host on the wildcard domain of the server, in
 * $result->data['generatedHost'] and, with the www prefix of the edited host, ['host']. Nothing is saved.
 */
class RegenerateApplicationDomainHost
{
    use AsAction;

    public function handle(ApplicationDomains $domains, ?int $index, string $currentHost, DomainResult $result): void
    {
        $application = $domains->application;
        Gate::authorize('update', $application);

        if ($domains->labelsAreWritable || $index === null || ! isset($domains->domainRows[$index])) {
            return;
        }

        $server = data_get($application, 'destination.server');
        if (! $server) {
            $result->toast('error', 'No server found for this application.');

            return;
        }

        $generatedHost = parse_url(generateUrl(server: $server, random: new_public_id()), PHP_URL_HOST);
        if (! is_string($generatedHost) || $generatedHost === '') {
            $result->toast('error', 'Could not generate a domain.');

            return;
        }

        $result->data['generatedHost'] = $generatedHost;
        $result->data['host'] = DomainUrls::regeneratedHost($currentHost, $generatedHost);
    }
}
