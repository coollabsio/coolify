<?php

namespace App\Livewire\Project\Application;

use App\Enums\ProxyTypes;
use App\Models\Application;
use App\Support\PostQuantum;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class PostQuantumReadiness extends Component
{
    use AuthorizesRequests;

    public Application $application;

    /** @var array<string, array{key_exchange: ?string, certificate: ?string}|null>|null */
    public ?array $domains = null;

    public function checkDomains(): void
    {
        $this->authorize('view', $this->application);
        $urls = $this->application->maintenanceDomains()->pluck('url');
        $this->domains = $urls->map(fn (string $url) => (string) parse_url($url, PHP_URL_HOST))
            ->filter()
            ->unique()
            ->take(10)
            ->mapWithKeys(fn (string $domain) => [$domain => $urls->contains(fn (string $url) => parse_url($url, PHP_URL_SCHEME) === 'https' && parse_url($url, PHP_URL_HOST) === $domain)
                ? PostQuantum::checkTls($domain)
                : null])
            ->all();
    }

    public function render(): View
    {
        $server = $this->application->destination?->server;
        $traefikVersion = ltrim((string) $server?->traefikVersion(), 'v');

        return view('livewire.project.application.post-quantum-readiness', [
            'server' => $server,
            'proxy' => match ($server?->proxyType()) {
                ProxyTypes::TRAEFIK->value => match ($traefikVersion) {
                    '' => 'Traefik',
                    'latest' => 'Traefik latest',
                    default => "Traefik v{$traefikVersion}",
                },
                ProxyTypes::CADDY->value => $server->configuredCaddyProxyImage() ?? 'Caddy',
                default => null,
            },
        ]);
    }
}
