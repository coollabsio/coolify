<?php

namespace App\Actions\Project\NewResource;

use Carbon\CarbonImmutable;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The resources of the "New resource" page: the Git and Docker application types, the databases, and the one-click
 * service templates with their categories. Livewire\Project\New\Select::loadServices() and its Svelte version
 * (Web\Project\ResourceCreateController) use this action.
 */
class LoadResourceCatalog
{
    use AsAction;

    /**
     * @return array{serviceTemplatesLastUpdated: ?string, services: array<string, array<string, mixed>>, categories: list<string>, gitBasedApplications: list<array<string, mixed>>, dockerBasedApplications: list<array<string, mixed>>, databases: list<array<string, mixed>>}
     */
    public function handle(): array
    {
        $services = get_service_templates();
        $templateLastUpdatedMap = $this->serviceTemplateLastUpdatedMap($services);

        $services = collect($services)->map(function ($service, $key) use ($templateLastUpdatedMap) {
            $serviceKey = (string) $key;

            return [
                'id' => $serviceKey,
                'name' => str($serviceKey)->headline(),
                'docsSlug' => str($serviceKey)->lower()->value(),
                'templateLastUpdated' => $templateLastUpdatedMap[$serviceKey] ?? null,
                'website' => $this->serviceWebsiteUrl(data_get($service, 'documentation')),
            ] + service_logo_urls(data_get($service, 'logo')) + (array) $service;
        })->all();

        // Extract unique categories from services
        $categories = collect($services)
            ->pluck('category')
            ->filter()
            ->unique()
            ->map(function ($category) {
                // Handle multiple categories separated by comma
                if (str_contains($category, ',')) {
                    return collect(explode(',', $category))->map(fn ($cat) => trim($cat));
                }

                return [$category];
            })
            ->flatten()
            ->unique()
            ->map(function ($category) {
                // Format common acronyms to uppercase
                $acronyms = ['ai', 'api', 'ci', 'cd', 'cms', 'crm', 'erp', 'iot', 'vpn', 'vps', 'dns', 'ssl', 'tls', 'ssh', 'ftp', 'http', 'https', 'smtp', 'imap', 'pop3', 'sql', 'nosql', 'json', 'xml', 'yaml', 'csv', 'pdf', 'sms', 'mfa', '2fa', 'oauth', 'saml', 'jwt', 'rest', 'soap', 'grpc', 'graphql', 'websocket', 'webrtc', 'p2p', 'b2b', 'b2c', 'seo', 'sem', 'ppc', 'roi', 'kpi', 'ui', 'ux', 'ide', 'sdk', 'api', 'cli', 'gui', 'cdn', 'ddos', 'dos', 'xss', 'csrf', 'sqli', 'rce', 'lfi', 'rfi', 'ssrf', 'xxe', 'idor', 'owasp', 'gdpr', 'hipaa', 'pci', 'dss', 'iso', 'nist', 'cve', 'cwe', 'cvss'];
                $lower = strtolower($category);

                if (in_array($lower, $acronyms)) {
                    return strtoupper($category);
                }

                return $category;
            })
            ->sort(SORT_NATURAL | SORT_FLAG_CASE)
            ->values()
            ->all();
        $gitBasedApplications = [
            [
                'id' => 'public',
                'name' => 'Public Git Repository',
                'description' => 'Deploy any public Git repository. Coolify builds it from source, no credentials required.',
                'documentation' => 'https://coolify.io/docs/applications/ci-cd',
                'logo' => resource_logo_url('public-repo'),
            ],
            [
                'id' => 'private-deploy-key',
                'name' => 'Private Git Repository (with Deploy Key)',
                'description' => 'Deploy a private repository over SSH with a repository-scoped deploy key. Set the URL and branch manually, no automatic deploys.',
                'documentation' => 'https://coolify.io/docs/applications/ci-cd/github/deploy-key',
                'logo' => resource_logo_url('deploy-key'),
            ],
            [
                'id' => 'private-gh-app',
                'name' => 'Git Repository (with GitHub App)',
                'description' => 'Deploy public or private GitHub repositories through a GitHub App, with automatic webhooks and pull request previews.',
                'documentation' => 'https://coolify.io/docs/applications/ci-cd/github/setup-app',
                'logo' => resource_logo_url('github-app'),
                'logoDark' => resource_logo_url('github-app-dark'),
            ],
            [
                'id' => 'private-gitlab-app',
                'name' => 'Git Repository (with GitLab App)',
                'description' => 'Deploy public or private GitLab projects through a GitLab App, with automatic webhooks and merge request previews.',
                'logo' => resource_logo_url('gitlab-app'),
            ],
            [
                'id' => 'private-gitea-app',
                'name' => 'Git Repository (with Gitea / Forgejo App)',
                'description' => 'Deploy public or private Gitea, Forgejo, or Codeberg repositories through a Gitea / Forgejo App, with automatic webhooks and pull request previews.',
                'logo' => asset('svgs/gitea.svg'),
            ],
        ];
        $dockerBasedApplications = [
            [
                'id' => 'dockerfile',
                'name' => 'Dockerfile',
                'description' => 'Deploy an application using a Dockerfile, without a Git repository.',
                'documentation' => 'https://coolify.io/docs/applications/build-packs/dockerfile',
                'logo' => resource_logo_url('dockerfile'),
            ],
            [
                'id' => 'docker-compose-empty',
                'name' => 'Docker Compose',
                'description' => 'Deploy a multi-container application using a Docker Compose file, without a Git repository.',
                'documentation' => 'https://coolify.io/docs/applications/build-packs/docker-compose',
                'logo' => resource_logo_url('docker-compose'),
            ],
            [
                'id' => 'docker-image',
                'name' => 'Docker Image',
                'description' => 'Deploy an application using a prebuilt image from any Docker registry, without a Git repository.',
                'documentation' => 'https://coolify.io/docs/applications',
                'logo' => resource_logo_url('docker-image'),
            ],
            [
                'id' => 'static-archive',
                'name' => 'Static Site (Upload)',
                'description' => 'Deploy a static site from an uploaded .tar, .tar.gz, or .tgz archive, without a Git repository.',
                'logo' => resource_logo_url('static-archive'),
            ],
        ];
        $databases = [
            [
                'id' => 'postgresql',
                'name' => 'PostgreSQL',
                'description' => 'An extensible relational database with strong SQL support.',
                'logo' => resource_logo_url('postgres'),
            ],
            [
                'id' => 'mysql',
                'name' => 'MySQL',
                'description' => 'A relational database for web and general-purpose applications.',
                'logo' => resource_logo_url('mysql'),

            ],
            [
                'id' => 'mariadb',
                'name' => 'MariaDB',
                'description' => 'A relational database and drop-in replacement for MySQL.',
                'logo' => resource_logo_url('mariadb'),
            ],
            [
                'id' => 'redis',
                'name' => 'Redis / Valkey',
                'description' => 'An in-memory key-value store for caching, queues, and sessions.',
                'logo' => resource_logo_url('redis-valkey'),
                'logoDark' => resource_logo_url('redis-valkey-dark'),
            ],
            [
                'id' => 'keydb',
                'name' => 'KeyDB',
                'description' => 'A multithreaded, Redis-compatible in-memory store.',
                'logo' => resource_logo_url('keydb'),
                'logoDark' => resource_logo_url('keydb-dark'),
            ],
            [
                'id' => 'dragonfly',
                'name' => 'Dragonfly',
                'description' => 'An in-memory datastore compatible with Redis and Memcached.',
                'logo' => resource_logo_url('dragonfly'),
                'logoDark' => resource_logo_url('dragonfly-dark'),
            ],
            [
                'id' => 'mongodb',
                'name' => 'MongoDB',
                'description' => 'A NoSQL database that stores JSON-like documents.',
                'logo' => resource_logo_url('mongodb'),
            ],
            [
                'id' => 'clickhouse',
                'name' => 'ClickHouse',
                'description' => 'A column-oriented database for real-time analytics.',
                'logo' => resource_logo_url('clickhouse'),
                'logoDark' => resource_logo_url('clickhouse-dark'),
            ],
            [
                'id' => 'influxdb',
                'name' => 'InfluxDB',
                'description' => 'A time series database for metrics, events, and real-time analytics.',
                'logo' => resource_logo_url('influxdb'),
            ],
            [
                'id' => 'sqlite',
                'name' => 'SQLite',
                'description' => 'A lightweight relational database stored in a single file.',
                'logo' => resource_logo_url('sqlite'),
                'logoDark' => resource_logo_url('sqlite-dark'),
                'experimental' => true,
            ],

        ];

        return [
            'serviceTemplatesLastUpdated' => $this->serviceTemplatesLastUpdated(),
            'services' => $services,
            'categories' => $categories,
            'gitBasedApplications' => $gitBasedApplications,
            'dockerBasedApplications' => $dockerBasedApplications,
            'databases' => $databases,
        ];
    }

    /**
     * Derive a website link from the documentation URL. Shared hosts keep the
     * path that identifies the project, so the link does not open the host root. The ref tells the site that the
     * visitor came from Coolify.
     */
    private function serviceWebsiteUrl(?string $documentation): ?string
    {
        $url = parse_url((string) $documentation);
        if (! in_array($url['scheme'] ?? null, ['http', 'https'], true) || blank($url['host'] ?? null)) {
            return null;
        }

        $host = str($url['host'])->lower()->chopStart('www.')->value();
        $projectPathSegments = str_ends_with($host, '.github.io') ? PHP_INT_MAX : ([
            'github.com' => 2,
            'gitlab.com' => 2,
            'codeberg.org' => 2,
            'hub.docker.com' => 3,
            'docs.linuxserver.io' => 2,
            'crazymax.dev' => 1,
            'maplibre.org' => 1,
        ][$host] ?? 0);

        $projectPath = str($url['path'] ?? '')->explode('/')->filter()->take($projectPathSegments)->implode('/');

        return rtrim("{$url['scheme']}://{$url['host']}/{$projectPath}", '/').'?ref=coolify.io';
    }

    private function serviceTemplatesLastUpdated(): ?string
    {
        $fetchedAt = get_service_templates_fetched_at();
        if ($fetchedAt instanceof CarbonImmutable) {
            return $fetchedAt
                ->timezone(config('app.timezone'))
                ->format('M j, Y H:i');
        }

        return $this->formatLastModified($this->serviceTemplatesPath());
    }

    private function serviceTemplateLastUpdatedMap(Collection $services): array
    {
        return $services
            ->mapWithKeys(fn ($service, $serviceName) => [
                (string) $serviceName => $this->serviceTemplateLastUpdatedFromPayload($service)
                    ?? $this->serviceTemplateLastUpdated((string) $serviceName),
            ])
            ->all();
    }

    private function serviceTemplateLastUpdatedFromPayload(mixed $service): ?string
    {
        $timestamp = data_get($service, 'template_last_updated_at');

        if (! is_string($timestamp) || $timestamp === '') {
            return null;
        }

        try {
            return CarbonImmutable::parse($timestamp)
                ->timezone(config('app.timezone'))
                ->format('M j, Y H:i');
        } catch (\Throwable) {
            return null;
        }
    }

    private function serviceTemplateLastUpdated(string $serviceName): ?string
    {
        foreach (['yaml', 'yml'] as $extension) {
            $templatePath = base_path("templates/compose/{$serviceName}.{$extension}");

            if (file_exists($templatePath)) {
                return $this->formatLastModified($templatePath);
            }
        }

        return null;
    }

    private function serviceTemplatesPath(): string
    {
        return base_path('templates/'.config('constants.services.file_name'));
    }

    private function formatLastModified(string $path): ?string
    {
        if (! file_exists($path)) {
            return null;
        }

        return CarbonImmutable::createFromTimestamp(filemtime($path))
            ->timezone(config('app.timezone'))
            ->format('M j, Y H:i');
    }
}
