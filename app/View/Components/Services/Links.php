<?php

namespace App\View\Components\Services;

use App\Models\Service;
use App\Support\ServiceEndpoints;
use Closure;
use Illuminate\Contracts\View\View;
use Illuminate\Support\Collection;
use Illuminate\View\Component;

class Links extends Component
{
    public Collection $links;

    public function __construct(public Service $service, public bool $fullWidth = false, public bool $compact = false)
    {
        $this->links = collect([]);
        $service->applications()->get()->map(function ($application) {
            if ($application->hasLegacyServiceSpecificRouting() || (ServiceEndpoints::for($application) !== [] && $application->serviceEndpoints() !== [] && $application->domain_endpoints === null)) {
                $links = generateServiceSpecificFqdns($application);
                $links = $links->map(function ($link) {
                    return getFqdnWithoutPort($link);
                });
                $this->links = $this->links->merge($links);
            } else {
                if ($application->fqdn) {
                    $fqdns = collect(str($application->fqdn)->explode(','));
                    $fqdns->map(function ($fqdn) {
                        $this->links->push(getFqdnWithoutPort($fqdn));
                    });
                }
                if ($application->ports) {
                    foreach (explode(',', $application->ports) as $port) {
                        $hostPort = $this->publishedPort($port);
                        if ($hostPort !== null) {
                            $this->links->push(base_url(withPort: false).":{$hostPort}");
                        }
                    }
                }
            }
        });
    }

    private function publishedPort(string $mapping): ?string
    {
        if (! str_starts_with($mapping, '${')) {
            return str($mapping)->before(':')->value();
        }

        // The colon in ${PORT:-8080} belongs to the default, not the port mapping.
        if (! preg_match('/^\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?-)(\d*))?\}:/', $mapping, $matches)) {
            return null;
        }

        $variable = $this->service->environment_variables->firstWhere('key', $matches[1]);
        if ($variable && ($variable->is_shown_once || ! auth()->user()?->can('viewSensitive', $this->service))) {
            return null;
        }

        $port = $variable?->displayRealValue();
        if (! $variable || (($matches[2] ?? '') === ':-' && blank($port))) {
            $port = $matches[3] ?? null;
        }

        return ctype_digit((string) $port) && $port >= 1 && $port <= 65535 ? $port : null;
    }

    /**
     * Get the view / contents that represent the component.
     */
    public function render(): View|Closure|string
    {
        return view('components.services.links');
    }
}
