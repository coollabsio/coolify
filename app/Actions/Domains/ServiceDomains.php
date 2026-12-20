<?php

namespace App\Actions\Domains;

use App\Jobs\CheckDomainDnsJob;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Services\Dns\ServerDnsAddresses;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ServiceEndpoint;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;

/**
 * The domain state of one service, which the service domain actions (app/Actions/Domains/Service) read and
 * change: the domain rows of its service applications with their DNS status, the redirect settings per service
 * application, and the server address that DNS must point at.
 *
 * The Livewire component Project\Service\Domains keeps these values in its properties and passes them in; the
 * Svelte section loads them from the database for each request (load()).
 */
final class ServiceDomains implements DomainDnsTarget
{
    /** @var array<int, array{id: int, name: string, image: ?string, required_port: ?int, endpoints: list<array{value: string, label: string}>}> */
    public array $serviceApps = [];

    /** @var array<int|string, string> Per service-application www/non-www redirect direction. */
    public array $serviceRedirects = [];

    /** @var array<int|string, bool> */
    public array $forceHttpsRedirects = [];

    /** @var array<int|string, bool> */
    public array $permanentRedirects = [];

    public bool $dnsValidationEnabled = true;

    public ?string $serverIp = null;

    public ?string $serverIpConfigured = null;

    /** @var array<int, array<string, mixed>> */
    public array $domainRows = [];

    /** The user confirmed the domain conflicts: the next save skips the conflict check. */
    public bool $forceSaveDomains = false;

    /** The user confirmed a port that the service does not require. */
    public bool $forceRemovePort = false;

    /** Whether the state was reloaded (the Livewire component then takes all of it). */
    public bool $refreshed = false;

    public function __construct(public Service $service) {}

    /**
     * The state of the service from the database (Livewire loadDomainState()).
     */
    public static function load(Service $service): self
    {
        $domains = new self($service);
        $domains->loadState();

        return $domains;
    }

    /**
     * Reloads the service and its applications and rebuilds the state (Livewire refreshDomains()).
     */
    public function refresh(): void
    {
        $this->service->refresh();
        $this->service->load(['applications', 'server']);
        $this->loadState();
    }

    public function loadState(): void
    {
        $this->refreshed = true;
        $this->service->loadMissing(['applications', 'server']);

        $settings = instanceSettings();
        $this->dnsValidationEnabled = (bool) data_get($settings, 'is_dns_validation_enabled', true);

        $addresses = ServerDnsAddresses::forServer($this->service->server);
        $this->serverIpConfigured = $addresses->configured;
        // Prefer the real IP so users know what DNS record to set when the server address is a hostname.
        $this->serverIp = $addresses->address;

        $this->forceHttpsRedirects = $this->service->applications
            ->mapWithKeys(fn (ServiceApplication $app) => [$app->id => $app->isForceHttpsEnabled()])
            ->all();

        $this->permanentRedirects = $this->service->applications
            ->mapWithKeys(fn (ServiceApplication $app) => [$app->id => $app->isPermanentRedirectEnabled()])
            ->all();

        $this->serviceApps = $this->service->applications
            ->sortBy(fn (ServiceApplication $app) => strtolower($app->human_name ?: $app->name))
            ->values()
            ->map(fn (ServiceApplication $app) => [
                'id' => $app->id,
                'name' => $app->human_name ?: $app->name,
                'image' => $app->image,
                'required_port' => $app->getRequiredPort(),
                'endpoints' => array_map(fn (ServiceEndpoint $endpoint): array => [
                    'value' => $endpoint->key,
                    'label' => "{$endpoint->label} (port {$endpoint->port})",
                ], $app->serviceEndpoints()),
            ])
            ->all();

        $this->serviceRedirects = [];
        foreach ($this->service->applications as $app) {
            $this->serviceRedirects[$app->id] = DomainUrls::normalizeRedirect($app->redirect);
        }

        // Do not auto-promote www/non-www pairs here: load/refresh also runs after
        // removeDomain, and re-adding counterparts would undo intentional deletes.
        // Pairs are still ensured on setServiceRedirect, addDomain, etc.

        $this->domainRows = $this->buildDomainRows();
    }

    public function serviceRedirectFor(?int $serviceApplicationId): string
    {
        if (! $serviceApplicationId) {
            return 'both';
        }

        return DomainUrls::normalizeRedirect($this->serviceRedirects[$serviceApplicationId] ?? null);
    }

    /**
     * The key of a domain row for the browser (remove and edit find the row by it).
     *
     * @param  array{url: string, service_application_id: int|string}  $row
     */
    public static function rowKey(array $row): string
    {
        return hash('sha256', $row['url'].'|'.$row['service_application_id']);
    }

    public function rowIndexByKey(string $domainKey): ?int
    {
        $index = collect($this->domainRows)->search(
            fn (array $row): bool => ! ($row['is_suggested'] ?? false) && hash_equals($domainKey, self::rowKey($row))
        );

        return $index === false ? null : (int) $index;
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    public function buildDomainRows(): array
    {
        $rows = [];

        foreach ($this->service->applications->sortBy(fn (ServiceApplication $app) => strtolower($app->human_name ?: $app->name)) as $app) {
            $stored = is_array($app->domain_dns_statuses) ? $app->domain_dns_statuses : [];
            foreach (DomainUrls::split($app->fqdn) as $url) {
                $rows[] = $this->domainRowFromStored($url, $app, $stored);
            }
        }

        return collect($rows)
            ->sortBy(fn (array $row): int => ($row['dns_status'] ?? null) === 'failed' ? 0 : 1)
            ->values()
            ->all();
    }

    /**
     * @param  array<string, mixed>  $stored
     * @return array<string, mixed>
     */
    private function domainRowFromStored(string $url, ServiceApplication $app, array $stored): array
    {
        $entry = $stored[$url] ?? null;
        $port = $this->effectiveDomainInternalPort($url, $app);
        $endpoint = $app->endpointForUrl($url);

        $row = [
            'service_application_id' => $app->id,
            'service_name' => $app->human_name ?: $app->name,
            'service_image' => $app->image,
            'url' => $url,
            'internal_port' => $port['internal_port'],
            'has_port_override' => $port['has_port_override'],
            'endpoint_key' => $endpoint?->key,
            'endpoint_label' => $endpoint?->label,
            'dns_status' => 'pending',
            'dns_message' => 'Not checked yet.',
            'expected_ip' => $this->serverIp,
            'checked_at' => null,
            'check_id' => null,
            'is_suggested' => false,
            'suggested_for' => null,
            'suggestion_label' => null,
            'needs_force_add' => false,
        ];

        if (is_array($entry) && filled(data_get($entry, 'status'))) {
            $row['dns_status'] = (string) data_get($entry, 'status', 'pending');
            $row['dns_message'] = (string) data_get($entry, 'message', 'Not checked yet.');
            $row['expected_ip'] = data_get($entry, 'expected_ip') ?: $this->serverIp;
            $row['checked_at'] = data_get($entry, 'checked_at');
            $row['check_id'] = data_get($entry, 'check_id');
        }

        return $row;
    }

    /**
     * @return array{internal_port: ?int, has_port_override: bool}
     */
    public function effectiveDomainInternalPort(string $url, ServiceApplication $app): array
    {
        $canonical = DomainPortOverrides::withoutPort($url);
        $overrides = $app->domain_port_overrides ?? [];
        $legacyPortPart = DomainUrlParts::split($url)['port'] ?? '';
        $legacyPort = $legacyPortPart !== '' ? (int) $legacyPortPart : null;

        if (array_key_exists($canonical, $overrides)) {
            return ['internal_port' => (int) $overrides[$canonical], 'has_port_override' => true];
        }

        if ($legacyPort !== null && $legacyPort > 0) {
            return ['internal_port' => $legacyPort, 'has_port_override' => true];
        }

        $requiredPort = $app->getRequiredPort();

        return [
            'internal_port' => ($requiredPort !== null && $requiredPort > 0) ? $requiredPort : null,
            'has_port_override' => false,
        ];
    }

    /**
     * Persist the DNS results of the rows per service application, and drop statuses of removed domains.
     *
     * @param  array<int, string>  $startingCheckKeys  Status keys whose check is being started by this call.
     *                                                 They are allowed to replace a stored completed result.
     */
    public function persistDomainDnsStatuses(array $startingCheckKeys = []): void
    {
        $byApp = [];

        foreach ($this->domainRows as $row) {
            $appId = (int) ($row['service_application_id'] ?? 0);
            $url = $row['url'] ?? null;
            if ($appId === 0 || ! is_string($url) || $url === '') {
                continue;
            }

            $status = $row['dns_status'] ?? 'pending';
            if ($status === 'pending') {
                $app = $this->service->applications->firstWhere('id', $appId);
                $existing = is_array($app?->domain_dns_statuses) ? ($app->domain_dns_statuses[$url] ?? null) : null;
                if (is_array($existing) && filled(data_get($existing, 'status'))) {
                    $byApp[$appId][$url] = $existing;
                }

                continue;
            }

            $byApp[$appId][$url] = [
                'status' => $status,
                'message' => (string) ($row['dns_message'] ?? ''),
                'expected_ip' => $row['expected_ip'] ?? $this->serverIp,
                'checked_at' => $row['checked_at'] ?? now()->toIso8601String(),
                'check_id' => $row['check_id'] ?? null,
            ];
        }

        foreach ($this->service->applications as $app) {
            $statuses = $byApp[$app->id] ?? [];
            // Keep only URLs that still exist (configured or suggested currently shown)
            $currentUrls = collect($this->domainRows)
                ->where('service_application_id', $app->id)
                ->pluck('url')
                ->all();
            $statuses = array_intersect_key($statuses, array_flip($currentUrls));

            DB::transaction(function () use ($app, &$statuses, $startingCheckKeys): void {
                $application = ServiceApplication::query()->lockForUpdate()->findOrFail($app->id);
                $storedStatuses = $application->domain_dns_statuses ?? [];

                foreach ($statuses as $key => $status) {
                    if (in_array($key, $startingCheckKeys, true)) {
                        continue;
                    }

                    $localCheckId = $status['check_id'] ?? null;
                    $storedCheckId = $storedStatuses[$key]['check_id'] ?? null;

                    if ($storedCheckId !== null && $localCheckId !== $storedCheckId) {
                        $statuses[$key] = $storedStatuses[$key];

                        continue;
                    }

                    if ($status['status'] === 'checking' && isset($storedStatuses[$key]) && $storedStatuses[$key]['status'] !== 'checking') {
                        $statuses[$key] = $storedStatuses[$key];
                    }
                }

                $application->domain_dns_statuses = $statuses === [] ? null : $statuses;
                $application->save();
            });

            $app->domain_dns_statuses = $statuses === [] ? null : $statuses;
        }

        $this->service->load('applications');
    }

    public function pruneDomainDnsStatusesToCurrentDomains(): void
    {
        $this->refresh();
        $this->persistDomainDnsStatuses();
    }

    /**
     * @param  array<int, string>  $urls
     */
    public function markUrlsAsChecking(array $urls, int $serviceApplicationId, ?string $checkId = null): void
    {
        foreach ($this->domainRows as $index => $row) {
            if (! in_array($row['url'], $urls, true) || (int) ($row['service_application_id'] ?? 0) !== $serviceApplicationId) {
                continue;
            }

            $this->domainRows[$index]['dns_status'] = 'checking';
            $this->domainRows[$index]['dns_message'] = 'Checking DNS...';
            $this->domainRows[$index]['check_id'] = $checkId;
        }
    }

    /**
     * @param  array<int, string>  $urls
     */
    public function markUrlsDnsCheckUnavailable(array $urls, int $serviceApplicationId, ?string $checkId = null): void
    {
        $this->markUrlsAsChecking($urls, $serviceApplicationId, $checkId);

        foreach ($this->domainRows as $index => $row) {
            if (! in_array($row['url'], $urls, true) || (int) ($row['service_application_id'] ?? 0) !== $serviceApplicationId) {
                continue;
            }

            $this->domainRows[$index]['dns_status'] = 'skipped';
            $this->domainRows[$index]['dns_message'] = 'DNS check could not be started.';
            $this->domainRows[$index]['checked_at'] = now()->toIso8601String();
        }
    }

    /**
     * Queues a DNS check job for each URL; the rows show "Checking DNS..." until the job stores its result.
     *
     * @param  array<int, string>  $urls
     */
    public function queueUrlsDns(array $urls, ServiceApplication $application, DomainResult $result): void
    {
        foreach (array_unique($urls) as $url) {
            $checkId = new_public_id();
            $this->markUrlsAsChecking([$url], (int) $application->id, $checkId);
            $this->persistDomainDnsStatuses([$url]);

            try {
                $this->dispatchDnsCheck($application, $url, $checkId);
            } catch (\Throwable) {
                $this->markUrlsDnsCheckUnavailable([$url], (int) $application->id, $checkId);
                $this->persistDomainDnsStatuses();
                $result->toast('error', 'The DNS check could not be started. Try again from the Domains page.');
            }
        }
    }

    public function dispatchDnsCheck(ServiceApplication $application, string $url, string $checkId): void
    {
        CheckDomainDnsJob::dispatch($application, $url, $url, $this->service->server, $this->serverIp, $checkId);
    }

    /**
     * Saves the domains of a service application and updates the compose file. Returns false when an error toast
     * was sent, or the save needs a confirmation: a conflict with other resources ($result->conflicts) or a port
     * that the service does not require ($result->portRequirement). The model is reverted then.
     *
     * @param  Collection<int, string>  $domains
     */
    public function saveDomainListForApp(
        DomainResult $result,
        ServiceApplication $app,
        Collection $domains,
        bool $checkConflicts = true,
        bool $checkPorts = true,
        ?Collection $noindexDomains = null,
        ?string $redirect = null,
    ): bool {
        $domainString = $domains->filter()->unique()->implode(',');
        $domainString = $domainString === '' ? null : ValidationPatterns::normalizeApplicationDomains($domainString);

        if ($domainString) {
            $errors = ValidationPatterns::validateApplicationDomains($domainString);
            if ($errors !== []) {
                $result->toast('error', $errors[0]);

                return false;
            }
        }

        $app->fqdn = $domainString;
        if ($noindexDomains !== null) {
            $app->setNoindexDomains($noindexDomains);
        }
        if ($redirect !== null) {
            $app->redirect = $redirect;
        }

        if ($checkConflicts && ! $this->forceSaveDomains) {
            $usage = checkDomainUsage(resource: $app);
            if ($usage['hasConflicts']) {
                $result->conflicts = $usage['conflicts'];
                $app->refresh();

                return false;
            }
        }

        if ($checkPorts && ! $this->forceRemovePort && $app->serviceEndpoints() === []) {
            $requiredPort = $app->getRequiredPort();
            if ($requiredPort !== null && $domainString) {
                foreach (DomainUrls::split($domainString) as $fqdn) {
                    if ($app->portRequiresConfirmation($fqdn, $requiredPort)) {
                        $result->portRequirement = ['required' => $requiredPort, 'requested' => ServiceApplication::extractPortFromUrl($fqdn)];
                        $app->refresh();

                        return false;
                    }
                }
            }
        }

        if (sslipDomainWarning($domainString ?? '')) {
            $result->toast('warning', __('warning.sslipdomain'));
        }

        $changedFields = [];
        DB::transaction(function () use ($app, &$changedFields): void {
            $changedFields = auditChangedFields($app);
            $app->save();
            updateCompose($app);
            $this->service->parse();
        });
        $this->auditServiceApplicationUpdate($app, $changedFields);

        if (str($app->fqdn)->contains(',')) {
            $result->toast('warning', 'Some services do not support multiple domains, which can lead to problems and is NOT RECOMMENDED.<br><br>Only use multiple domains if you know what you are doing.');
        }

        $result->event('configurationChanged');

        return true;
    }

    /**
     * Persist missing www/non-www counterparts as normal domains (not suggestions).
     *
     * @return bool false when save was blocked (e.g. domain conflict modal shown)
     */
    public function ensureWwwNonWwwPairsConfigured(DomainResult $result, ServiceApplication $app): bool
    {
        $current = collect(DomainUrls::split($app->fqdn));
        $knownHosts = [];

        foreach ($current as $url) {
            $host = DomainUrls::host($url);
            if ($host !== null) {
                $knownHosts[strtolower($host)] = true;
            }
        }

        $toAdd = collect();
        $portOverrides = $app->domain_port_overrides ?? [];
        foreach ($current as $url) {
            $counterpart = DomainUrls::wwwCounterpartUrl($url, forRedirectPairing: true);
            if ($counterpart === null) {
                continue;
            }

            $counterpartHost = DomainUrls::host($counterpart);
            if ($counterpartHost === null) {
                continue;
            }

            $hostKey = strtolower($counterpartHost);
            if (isset($knownHosts[$hostKey])) {
                continue;
            }

            $port = $this->effectiveDomainInternalPort($url, $app);
            if ($port['has_port_override']) {
                $portOverrides[DomainPortOverrides::withoutPort($counterpart)] = $port['internal_port'];
            }

            $knownHosts[$hostKey] = true;
            $toAdd->push($counterpart);
        }

        if ($toAdd->isEmpty()) {
            return true;
        }

        $app->domain_port_overrides = $portOverrides ?: null;
        $merged = $current->merge($toAdd)->unique()->values();
        $result->pending('redirect', $app->id);

        // Counterparts inherit an existing port, so only domain conflicts need confirmation.
        if (! $this->saveDomainListForApp($result, $app, $merged, checkPorts: false)) {
            return false;
        }

        $result->pending(null);

        return true;
    }

    /**
     * Records `ui.service_application.updated`; nothing is recorded when no attribute changed.
     *
     * @param  array<int, string>  $changedFields
     */
    public function auditServiceApplicationUpdate(ServiceApplication $application, array $changedFields): void
    {
        if ($changedFields === []) {
            return;
        }

        auditLog('ui.service_application.updated', [
            'team_id' => $this->service->team()?->id,
            'service_uuid' => $this->service->uuid,
            'service_name' => $this->service->name,
            'service_application_uuid' => $application->uuid,
            'service_application_name' => $application->name,
            'changed_fields' => $changedFields,
        ]);
    }

    /**
     * The endpoint of a service application with several endpoints (Garage, MinIO, Logto) that a new or edited domain
     * routes to: the selected one, or the first. Null for a service application without endpoints.
     */
    public function selectedEndpoint(ServiceApplication $app, ?string $key): ?ServiceEndpoint
    {
        $endpoints = collect($app->serviceEndpoints());

        return $endpoints->firstWhere('key', $key) ?? $endpoints->first();
    }

    /**
     * The key of the first endpoint of a service application in $serviceApps, the default of the endpoint select.
     */
    public function defaultEndpointKey(?int $serviceApplicationId): ?string
    {
        return collect($this->serviceApps)->firstWhere('id', $serviceApplicationId)['endpoints'][0]['value'] ?? null;
    }

    public function findServiceApp(?int $id): ?ServiceApplication
    {
        if (! $id) {
            return null;
        }

        return $this->service->applications->firstWhere('id', $id)
            ?? ServiceApplication::query()->where('service_id', $this->service->id)->find($id);
    }

    public function missingRedirectDomainMessage(string $redirect, Collection $domains): ?string
    {
        return DomainUrls::missingRedirectDomainMessage($redirect, $domains, $this->serverIp, $this->serverIpConfigured);
    }

    public function dnsResource(): Model
    {
        return $this->service;
    }

    public function dnsTeamId(): int
    {
        return $this->service->team()?->id ?? throw new \RuntimeException('The resource has no team.');
    }

    public function dnsTargetServer(): ?Server
    {
        return $this->service->server;
    }

    public function serverDnsAddresses(): ServerDnsAddresses
    {
        return new ServerDnsAddresses($this->serverIp, $this->serverIpConfigured, ...ServerDnsAddresses::ipsByFamily($this->dnsTargetServer()));
    }

    public function serverIp(): ?string
    {
        return $this->serverIp;
    }

    public function domainRows(): array
    {
        return $this->domainRows;
    }

    public function dnsResourceForHostname(string $hostname): ?Model
    {
        foreach ($this->domainRows as $row) {
            $rowHostname = parse_url((string) ($row['url'] ?? ''), PHP_URL_HOST);
            if (is_string($rowHostname) && strtolower($rowHostname) === strtolower($hostname)) {
                return $this->findServiceApp((int) $row['service_application_id']);
            }
        }

        return null;
    }

    public function otherDnsResourcesForHostname(string $hostname): array
    {
        $cleanup = app(ManagedDnsRecordCleanup::class);

        return $this->service->applications()->get()
            ->filter(fn (Model $application): bool => in_array(strtolower($hostname), $cleanup->hostnamesOf($application), true))
            ->values()
            ->all();
    }

    public function markDnsStatus(array $hostnames, string $status, string $message): void
    {
        foreach ($this->domainRows as $index => $row) {
            $hostname = parse_url((string) ($row['url'] ?? ''), PHP_URL_HOST);
            if (is_string($hostname) && in_array(strtolower($hostname), $hostnames, true)) {
                $this->domainRows[$index]['dns_status'] = $status;
                $this->domainRows[$index]['dns_message'] = $message;
                $this->domainRows[$index]['checked_at'] = now()->toIso8601String();
            }
        }
        $this->persistDomainDnsStatuses();
    }
}
