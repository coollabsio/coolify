<?php

namespace App\Actions\Application\Preview;

use App\Actions\Shared\CheckDomainDns;
use App\Jobs\CheckDomainDnsJob;
use App\Models\ApplicationPreview;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\DB;

/**
 * The domain rows of a preview deployment and how they are saved: the domain list of Livewire
 * Project\Application\PreviewDomains and of the Svelte Preview deployments section (Sections\PreviewDeploymentsSection).
 *
 * A row is ['url', 'service', 'redirect', 'internal_port', 'has_port_override', 'dns_status', 'dns_message', 'check_id'].
 * The callers authorize `update` (or `view` for reads) on the application of the preview.
 */
class PreviewDomainEditor
{
    /** The Compose services that the last persist() saved domains for. */
    public ?array $lastComposeServices = null;

    public function __construct(public readonly ApplicationPreview $preview) {}

    /**
     * The rows of the saved domains, with the stored DNS check results. Refreshes the preview first.
     *
     * @return list<array<string, mixed>>
     */
    public function rows(): array
    {
        $this->preview->refresh();
        $statuses = $this->preview->domain_dns_statuses ?? [];
        $rows = [];
        if ($this->isCompose()) {
            foreach (json_decode($this->preview->docker_compose_domains ?: '[]', true) ?: [] as $service => $entry) {
                foreach ($this->splitDomains(composeDomainEntryString($entry)) as $url) {
                    $rows[] = $this->makeRow($url, (string) $service, $statuses);
                }
            }
        } else {
            foreach ($this->splitDomains($this->preview->fqdn) as $url) {
                $rows[] = $this->makeRow($url, null, $statuses);
            }
        }

        return $rows;
    }

    public function isCompose(): bool
    {
        return $this->preview->application->build_pack === 'dockercompose';
    }

    /**
     * Saves the domains of the rows (fqdn, or docker_compose_domains for Docker Compose), the port overrides, and the
     * DNS statuses, records `ui.application.preview_updated`, and releases managed DNS records of removed hostnames.
     *
     * @param  list<array<string, mixed>>  $rows
     * @return list<array<string, mixed>>|null The saved rows (URLs without the port), or null when the Compose file
     *                                         could not be parsed (nothing is saved then).
     */
    public function persist(array $rows): ?array
    {
        $dnsCleanup = app(ManagedDnsRecordCleanup::class);
        $previousDnsHostnames = $dnsCleanup->hostnamesOf($this->preview->fresh() ?? $this->preview);
        if ($this->isCompose()) {
            try {
                $composeServices = $this->composeServices(failOnError: true);
                $this->lastComposeServices = $composeServices;
            } catch (\Throwable) {
                return null;
            }
            $existingDomains = json_decode($this->preview->docker_compose_domains ?: '[]', true) ?: [];
            $domains = [];
            foreach ($composeServices as $service) {
                $domains[$service] = is_array($existingDomains[$service] ?? null) ? $existingDomains[$service] : [];
                $domains[$service]['domain'] = '';
            }
            $validRows = collect($rows)
                ->filter(fn (array $row): bool => in_array($row['service'] ?? null, $composeServices, true));
            foreach ($validRows->groupBy('service') as $service => $serviceRows) {
                $domains[$service]['domain'] = $serviceRows->pluck('url')->implode(',');
            }
            $this->preview->docker_compose_domains = json_encode($domains);
            $this->preview->fqdn = $validRows->pluck('url')->implode(',') ?: null;
        } else {
            $this->preview->fqdn = collect($rows)->pluck('url')->implode(',') ?: null;
        }
        $normalized = DomainPortOverrides::normalize($this->preview->fqdn, $this->preview->domain_port_overrides);
        $this->preview->fqdn = $normalized['fqdn'];
        $this->preview->domain_port_overrides = $normalized['overrides'];
        if ($this->isCompose() && is_array($domains ?? null)) {
            foreach ($domains as $service => $entry) {
                $serviceDomains = $this->splitDomains(composeDomainEntryString($entry));
                $domains[$service]['domain'] = collect($serviceDomains)
                    ->map(fn (string $url): string => DomainPortOverrides::withoutPort($url))
                    ->implode(',');
            }
            $this->preview->docker_compose_domains = json_encode($domains);
        }
        foreach ($rows as $index => $row) {
            $rows[$index]['url'] = DomainPortOverrides::withoutPort($row['url']);
        }
        $changedFields = array_values(array_intersect(
            auditChangedFields($this->preview),
            ['fqdn', 'docker_compose_domains', 'domain_port_overrides'],
        ));
        $this->preview->save();
        if ($changedFields !== []) {
            auditLog('ui.application.preview_updated', [
                'team_id' => $this->preview->application->team()?->id,
                'application_uuid' => $this->preview->application->uuid,
                'application_name' => $this->preview->application->name,
                'pull_request_id' => $this->preview->pull_request_id,
                'changed_fields' => $changedFields,
            ]);
        }
        $dnsCleanup->queueReleaseOfRemovedHostnames($this->preview, $previousDnsHostnames, $this->preview->application->team()->id);
        $this->persistDnsStatuses($rows);

        return $rows;
    }

    /**
     * Stores the DNS status of each row. A stored result of a newer check (another check id) wins over the row.
     *
     * @param  list<array<string, mixed>>  $rows
     * @param  array<int, string>  $startingCheckKeys  Status keys whose check is being started by this call.
     *                                                 They are allowed to replace a stored completed result.
     */
    public function persistDnsStatuses(array $rows, array $startingCheckKeys = []): void
    {
        $statuses = [];
        foreach ($rows as $row) {
            $statuses[$this->statusKey($row['url'], $row['service'])] = [
                'status' => $row['dns_status'],
                'message' => $row['dns_message'],
                'check_id' => $row['check_id'] ?? null,
            ];
        }

        DB::transaction(function () use (&$statuses, $startingCheckKeys): void {
            $preview = ApplicationPreview::query()->lockForUpdate()->findOrFail($this->preview->id);
            $storedStatuses = $preview->domain_dns_statuses ?? [];

            foreach ($statuses as $key => $status) {
                $storedStatus = $storedStatuses[$key] ?? null;
                if (! is_array($storedStatus) || in_array($key, $startingCheckKeys, true)) {
                    continue;
                }

                $localCheckId = $status['check_id'] ?? null;
                $storedCheckId = $storedStatus['check_id'] ?? null;

                if (($storedCheckId !== null && $localCheckId !== $storedCheckId)
                    || ($status['status'] === 'checking' && ($storedStatus['status'] ?? null) !== 'checking')) {
                    $statuses[$key] = $storedStatus;
                }
            }

            $preview->domain_dns_statuses = $statuses ?: null;
            $preview->save();
        });

        $this->preview->domain_dns_statuses = $statuses ?: null;
    }

    /**
     * Queues the DNS check of a domain (CheckDomainDnsJob). Throws when the job cannot be queued.
     */
    public function queueDnsCheck(string $url, ?string $service, string $checkId): void
    {
        $server = $this->preview->application->destination?->server;
        CheckDomainDnsJob::dispatch(
            $this->preview,
            $this->statusKey($url, $service),
            $url,
            $server,
            $server ? serverDnsTargetIp($server) ?? $server->ip : null,
            $checkId,
            $this->preview->application->additional_servers->count() > 0,
        );
    }

    /**
     * Checks the DNS of a domain now (CheckDomainDns).
     *
     * @return array{status: string, message: string}
     */
    public function checkUrlDns(string $url, string $key = 'domain'): array
    {
        $server = $this->preview->application->destination?->server;

        return CheckDomainDns::run(
            [$key => $url],
            $server,
            $server ? serverDnsTargetIp($server) ?? $server->ip : null,
            $this->preview->application->additional_servers->count() > 0,
        )[$key];
    }

    /**
     * The normalized domain of the parts, or the validation message.
     *
     * @param  array{scheme?: string, host?: string, port?: string, path?: string}  $parts
     * @return array{0: ?string, 1: ?string} [domain, error]
     */
    public function validatedDomain(array $parts): array
    {
        $domain = DomainUrlParts::compose(...$parts);
        $validator = validator(['domain' => $domain], ['domain' => ValidationPatterns::applicationDomainRules()]);
        if ($validator->fails()) {
            return [null, $validator->errors()->first('domain')];
        }

        return [ValidationPatterns::normalizeApplicationDomains($domain), null];
    }

    /**
     * @param  array<string, mixed>  $statuses  The stored DNS statuses by status key.
     * @return array<string, mixed>
     */
    public function makeRow(string $url, ?string $service, array $statuses = []): array
    {
        $status = $statuses[$this->statusKey($url, $service)] ?? [];
        $port = $this->effectiveDomainInternalPort($url, $service);
        $redirect = 'both';
        if ($this->isCompose() && $service !== null) {
            $usesPreviewRedirect = (int) $this->preview->application->compose_parsing_version >= 3;
            $domains = json_decode(($usesPreviewRedirect
                ? $this->preview->docker_compose_domains
                : $this->preview->application->docker_compose_domains) ?: '[]', true) ?: [];
            $storedRedirect = $usesPreviewRedirect
                ? ($domains[$service]['redirect'] ?? null)
                : data_get($domains, "$service.redirect");
            $redirect = in_array($storedRedirect, ['www', 'non-www', 'both'], true) ? $storedRedirect : 'both';
        }

        return [
            'url' => $url,
            'service' => $service,
            'redirect' => $redirect,
            'internal_port' => $port['internal_port'],
            'has_port_override' => $port['has_port_override'],
            'dns_status' => $status['status'] ?? 'pending',
            'dns_message' => $status['message'] ?? 'DNS has not been checked yet.',
            'check_id' => $status['check_id'] ?? null,
        ];
    }

    /**
     * @param  array{scheme?: string, host?: string, port?: string, path?: string}  $parts
     */
    public function portFromParts(array $parts): ?int
    {
        $port = trim((string) ($parts['port'] ?? ''));
        if ($port === '' || ! ctype_digit($port) || (int) $port <= 0) {
            return null;
        }

        return (int) $port;
    }

    public function currentRowPort(string $url): ?int
    {
        $canonical = DomainPortOverrides::withoutPort($url);
        $override = ($this->preview->domain_port_overrides ?? [])[$canonical] ?? null;
        if (filled($override) && (int) $override > 0) {
            return (int) $override;
        }

        $legacy = DomainUrlParts::split($url)['port'] ?? '';

        return $legacy !== '' && ctype_digit($legacy) ? (int) $legacy : null;
    }

    /**
     * Whether the port needs the "Use a different port?" confirmation: it is not an exposed or known port of the
     * application, and not the current port of the row.
     */
    public function portNeedsConfirmation(?int $port, ?int $currentPort = null, ?string $serviceName = null): bool
    {
        if ($port === null) {
            return false;
        }
        if ($currentPort !== null && $port === $currentPort) {
            return false;
        }

        return $this->preview->application->portRequiresConfirmation($port, $serviceName);
    }

    /**
     * @return array{internal_port: ?int, has_port_override: bool}
     */
    public function effectiveDomainInternalPort(string $url, ?string $service = null): array
    {
        $canonical = DomainPortOverrides::withoutPort($url);
        $overrides = $this->preview->domain_port_overrides ?? [];
        $legacyPortPart = DomainUrlParts::split($url)['port'] ?? '';
        $legacyPort = $legacyPortPart !== '' ? (int) $legacyPortPart : null;
        $hasMapEntry = array_key_exists($canonical, $overrides);

        if ($hasMapEntry) {
            return [
                'internal_port' => (int) $overrides[$canonical],
                'has_port_override' => true,
            ];
        }

        if ($legacyPort !== null) {
            return [
                'internal_port' => $legacyPort,
                'has_port_override' => true,
            ];
        }

        $composePort = dockerComposeServicePort($this->preview->application->docker_compose_raw, $service);
        if ($composePort !== null) {
            return [
                'internal_port' => $composePort,
                'has_port_override' => false,
            ];
        }

        if ($this->isCompose() && $service !== null) {
            return [
                'internal_port' => null,
                'has_port_override' => false,
            ];
        }

        if ($this->preview->application->settings?->is_static) {
            return [
                'internal_port' => 80,
                'has_port_override' => false,
            ];
        }

        $exposed = $this->preview->application->ports_exposes_array;
        $defaultPort = isset($exposed[0]) && is_numeric($exposed[0]) && (int) $exposed[0] > 0
            ? (int) $exposed[0]
            : null;

        return [
            'internal_port' => $defaultPort,
            'has_port_override' => false,
        ];
    }

    public function statusKey(string $url, ?string $service): string
    {
        return hash('sha256', $url.'|'.($service ?? ''));
    }

    /**
     * @return list<string>
     */
    public function splitDomains(?string $domains): array
    {
        return str($domains)->explode(',')->map(fn ($domain) => trim((string) $domain))->filter()->values()->all();
    }

    /**
     * The preview domains of a Compose service, made from its application domains (or a generated domain).
     * Records the port of each generated domain as a port override.
     *
     * @return list<string>
     */
    public function generateComposeDomains(string $service): array
    {
        $applicationDomains = json_decode($this->preview->application->docker_compose_domains ?: '[]', true) ?: [];
        $domainString = getComposeServiceDomainString($applicationDomains, $service);

        if (empty($domainString)) {
            $domainString = generateUrl(
                server: $this->preview->application->destination->server,
                random: str($service)->slug().'-'.$this->preview->application->uuid,
            );
        }

        return collect($this->splitDomains($domainString))->map(function (string $domain): string {
            $generated = $this->preview->generatedPreviewDomain($domain);
            if (filled($generated['port'])) {
                $overrides = $this->preview->domain_port_overrides ?? [];
                $overrides[$generated['url']] = $generated['port'];
                $this->preview->domain_port_overrides = $overrides;
            }

            return $generated['url'];
        })->all();
    }

    /**
     * The Compose services of the preview that can have a domain (not databases), without the preview suffix.
     * Each parse queues a file sync job, so call it once per request.
     *
     * @return list<string>
     */
    public function composeServices(bool $failOnError = false): array
    {
        try {
            $parsedCompose = $this->preview->application->parse(pull_request_id: $this->preview->pull_request_id);
            $services = data_get($parsedCompose, 'services', []);
            if (! is_iterable($services)) {
                return [];
            }

            $previewSuffix = '-pr-'.$this->preview->pull_request_id;
            $serviceNames = [];
            foreach ($services as $serviceName => $service) {
                if (isDatabaseImage(data_get($service, 'image'))) {
                    continue;
                }

                $serviceName = (string) $serviceName;
                if ($this->preview->application->renamesPreviewComposeServices() && str_ends_with($serviceName, $previewSuffix)) {
                    $serviceName = substr($serviceName, 0, -strlen($previewSuffix));
                }
                $serviceNames[] = $serviceName;
            }

            return array_values(array_unique($serviceNames));
        } catch (\Throwable $exception) {
            if ($failOnError) {
                throw $exception;
            }

            return [];
        }
    }

    /**
     * A new random host on the wildcard domain of the server (Regenerate hostname), keeping a leading www.
     */
    public function regeneratedHost(string $currentHost): ?string
    {
        $server = $this->preview->application->destination?->server;
        if (! $server) {
            return null;
        }

        $host = parse_url(generateUrl(server: $server, random: new_public_id()), PHP_URL_HOST);
        if (! is_string($host) || $host === '') {
            return '';
        }

        return str_starts_with(strtolower($currentHost), 'www.') ? 'www.'.$host : $host;
    }
}
