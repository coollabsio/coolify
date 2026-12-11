<?php

namespace App\Livewire\Project\Application;

use App\Enums\ProxyTypes;
use App\Models\Application;
use App\Support\PostQuantum;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Component;

class PostQuantumReadiness extends Component
{
    use AuthorizesRequests;

    public Application $application;

    /** @var array<string, list<array<string, mixed>>|null>|null */
    public ?array $domains = null;

    public function checkDomains(): void
    {
        $this->authorize('view', $this->application);
        $urls = $this->application->maintenanceDomains()->pluck('url');
        $proxyAddress = $this->application->destination?->server?->ip;
        $this->domains = $urls->map(fn (string $url) => (string) parse_url($url, PHP_URL_HOST))
            ->filter()
            ->unique()
            ->take(10)
            ->mapWithKeys(fn (string $domain) => [$domain => $urls->contains(fn (string $url) => parse_url($url, PHP_URL_SCHEME) === 'https' && parse_url($url, PHP_URL_HOST) === $domain)
                ? PostQuantum::checkDomain($domain, $proxyAddress)
                : null])
            ->all();
    }

    public function render(): View
    {
        $server = $this->application->destination?->server;
        $traefikVersion = ltrim((string) $server?->traefikVersion(), 'v');

        return view('livewire.project.application.post-quantum-readiness', [
            'server' => $server,
            'steps' => collect($this->domains ?? [])->filter()->collapse()
                ->filter(fn (array $hop): bool => $hop['old_tls'] !== null || $hop['rsa_key_exchange'])
                ->groupBy('to')
                ->map(fn (Collection $hops, string $host): string => match ($host) {
                    'Proxy' => 'Proxy: update it on the Proxy page, or remove the custom TLS options from its configuration.',
                    'Cloudflare' => 'Cloudflare: under SSL/TLS > Edge Certificates, '.collect([
                        $hops->whereNotNull('old_tls')->isNotEmpty() ? 'set Minimum TLS Version to TLS 1.2' : null,
                        $hops->where('rsa_key_exchange', true)->isNotEmpty() ? 'choose the Modern or Compatible cipher suites' : null,
                    ])->filter()->join(' and ').'.',
                    default => "{$host}: change its TLS settings.",
                })
                ->values(),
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
