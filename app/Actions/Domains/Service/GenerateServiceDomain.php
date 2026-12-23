<?php

namespace App\Actions\Domains\Service;

use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Actions\Domains\ServiceDomains;
use App\Support\DomainUrlParts;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Generate domain" and "Regenerate hostname" of the service Domains page (Livewire Project\Service\Domains::
 * generateDomain() and ::regenerateEditingDomain()): a URL or host on the wildcard domain of the server for the form,
 * in $result->data. Nothing is saved.
 */
class GenerateServiceDomain
{
    use AsAction;

    /**
     * A URL for the add form ($result->data['domain']), with the port that the service application requires.
     */
    public function handle(ServiceDomains $domains, ?int $serviceApplicationId, DomainResult $result): void
    {
        try {
            Gate::authorize('update', $domains->service);

            $app = $domains->findServiceApp($serviceApplicationId);
            $server = $domains->service->server;
            if (! $app || ! $server) {
                $result->toast('error', 'Service application or server not found.');

                return;
            }

            $domain = generateUrl(server: $server, random: new_public_id());
            $requiredPort = $app->getRequiredPort();
            if ($requiredPort !== null) {
                $parts = DomainUrlParts::split($domain);
                if ($parts['port'] === '') {
                    $domain = DomainUrlParts::compose($parts['scheme'], $parts['host'], (string) $requiredPort, $parts['path']);
                }
            }

            $result->data['domain'] = $domain;
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }

    /**
     * A new host for the edited domain: $result->data['generatedHost'] and, with the www prefix of the edited host,
     * ['host'].
     */
    public static function host(ServiceDomains $domains, ?int $index, string $currentHost, DomainResult $result): void
    {
        Gate::authorize('update', $domains->service);
        if ($index === null || ! isset($domains->domainRows[$index]) || ! $domains->service->server) {
            return;
        }

        $host = parse_url(generateUrl(server: $domains->service->server, random: new_public_id()), PHP_URL_HOST);
        if (! is_string($host) || $host === '') {
            return;
        }

        $result->data['generatedHost'] = $host;
        $result->data['host'] = DomainUrls::regeneratedHost($currentHost, $host);
    }
}
