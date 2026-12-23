<?php

namespace App\Actions\Domains;

use App\Actions\Shared\CheckDomainDns;
use App\Jobs\CheckDomainDnsJob;
use App\Models\Application;
use App\Models\Server;
use App\Services\Dns\ServerDnsAddresses;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;

/**
 * The domain state of one application, which the application domain actions (app/Actions/Domains/Application)
 * read and change: the domain rows with their DNS status, the compose services, the redirect directions, and the
 * server address that DNS must point at.
 *
 * The Livewire component Project\Application\Domains keeps these values in its properties and passes them in
 * (fromComponentState); the Svelte section loads them from the database for each request (load()).
 */
final class ApplicationDomains implements DomainDnsTarget
{
    public bool $isCompose = false;

    public bool $labelsAreWritable = false;

    /** @var array<int, string> */
    public array $composeServices = [];

    public string $redirect = 'both';

    /**
     * Per compose-service www/non-www redirect direction, by serviceRedirectWireKey().
     *
     * @var array<string, string>
     */
    public array $serviceRedirects = [];

    public bool $dnsValidationEnabled = true;

    /** Resolved or literal IP users should point DNS at. */
    public ?string $serverIp = null;

    /** Raw server IP/hostname as configured (may be a hostname). */
    public ?string $serverIpConfigured = null;

    /** @var array<int, array<string, mixed>> */
    public array $domainRows = [];

    /** The user confirmed the domain conflicts: the next save skips the conflict check. */
    public bool $forceSaveDomains = false;

    /** The user confirmed an unrecognized internal port. */
    public bool $forceUseUnknownPort = false;

    /** Whether refresh() reloaded the state (the Livewire component then takes all of it). */
    public bool $refreshed = false;

    public function __construct(public Application $application) {}

    /**
     * The state of the application from the database (Livewire loadDomainState()).
     */
    public static function load(Application $application, bool $parseCompose = true): self
    {
        $domains = new self($application);
        $domains->refresh($parseCompose);

        return $domains;
    }

    /**
     * Reloads the application and rebuilds the state. Without $parseCompose, the compose services stay as they are.
     */
    public function refresh(bool $parseCompose = true): void
    {
        $this->refreshed = true;
        $this->application->refresh();
        $this->application->loadMissing(['destination.server', 'settings', 'additional_servers']);

        $this->isCompose = $this->application->build_pack === 'dockercompose';
        $this->labelsAreWritable = $this->application->settings->is_container_label_readonly_enabled === false;
        $this->redirect = $this->application->redirect ?? 'both';

        $settings = instanceSettings();
        $this->dnsValidationEnabled = (bool) data_get($settings, 'is_dns_validation_enabled', true);

        $addresses = ServerDnsAddresses::forServer($this->application->destination?->server);
        $this->serverIpConfigured = $addresses->configured;
        // Prefer the real IP so users know what DNS record to set when the server address is a hostname.
        $this->serverIp = $addresses->address;

        $this->serviceRedirects = [];
        if (! $this->isCompose) {
            $this->composeServices = [];
        } elseif ($parseCompose) {
            $this->composeServices = [];
            foreach ($this->application->composeServicesWithoutParse() as $serviceName => $service) {
                if (! isDatabaseImage(data_get($service, 'image'))) {
                    $this->composeServices[] = (string) $serviceName;
                }
            }
        }
        if ($this->isCompose) {
            $domains = $this->composeDomains();
            foreach ($this->composeServiceNames($domains) as $serviceName) {
                // data_get treats dots as path separators; read the service entry by array key.
                $serviceEntry = $domains[$serviceName] ?? null;
                $storedRedirect = is_array($serviceEntry) ? ($serviceEntry['redirect'] ?? null) : null;
                $this->serviceRedirects[self::serviceRedirectWireKey($serviceName)] = DomainUrls::normalizeRedirect(
                    is_string($storedRedirect) ? $storedRedirect : null
                );
            }
        }

        // Do not auto-promote www/non-www pairs here: load/refresh also runs after
        // removeDomain, and re-adding counterparts would undo intentional deletes.
        // Pairs are still ensured on setRedirect, addDomain, and generateDomain.

        $this->domainRows = $this->buildDomainRows();
    }

    /**
     * Livewire wire:model treats dots as nesting (serviceRedirects.api.test).
     * Encode them so compose service names like "api.test" stay flat string values.
     */
    public static function serviceRedirectWireKey(string $serviceName): string
    {
        return str_replace('.', '__dot__', $serviceName);
    }

    /**
     * The key of a domain row for the browser (remove and edit find the row by it).
     *
     * @param  array{url: string, service?: ?string}  $row
     */
    public static function rowKey(array $row): string
    {
        return hash('sha256', $row['url'].'|'.($row['service'] ?? ''));
    }

    /**
     * The index of the configured row with the key, or null.
     */
    public function rowIndexByKey(string $domainKey): ?int
    {
        $index = collect($this->domainRows)->search(
            fn (array $row): bool => ! ($row['is_suggested'] ?? false) && hash_equals($domainKey, self::rowKey($row))
        );

        return $index === false ? null : (int) $index;
    }

    public function serviceRedirectFor(?string $serviceName): string
    {
        if ($serviceName === null) {
            return DomainUrls::normalizeRedirect($this->redirect);
        }

        return DomainUrls::normalizeRedirect($this->serviceRedirects[self::serviceRedirectWireKey($serviceName)] ?? null);
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    public function buildDomainRows(): array
    {
        $rows = [];
        $stored = $this->storedDomainDnsStatuses();

        if ($this->isCompose) {
            $domains = $this->composeDomains();
            foreach ($this->composeServiceNames($domains) as $serviceName) {
                // Array key access: data_get() would treat dots in service names as path separators.
                $domainString = is_array($domains[$serviceName] ?? null)
                    ? ($domains[$serviceName]['domain'] ?? null)
                    : null;
                foreach (DomainUrls::split(is_string($domainString) ? $domainString : null) as $url) {
                    $rows[] = $this->domainRowFromStored($url, $serviceName, $stored);
                }
            }

            return $this->sortDomainRowsByDnsStatus($rows);
        }

        foreach ($this->application->publicUrls() as $url) {
            $rows[] = $this->domainRowFromStored($url, null, $stored);
        }

        return $this->sortDomainRowsByDnsStatus($rows);
    }

    /**
     * @return array<string, mixed>
     */
    private function composeDomains(): array
    {
        $domains = $this->application->docker_compose_domains
            ? json_decode($this->application->docker_compose_domains, true)
            : [];

        return is_array($domains) ? $domains : [];
    }

    /**
     * The compose services of the file, then the services that only have stored domains.
     *
     * @param  array<string, mixed>  $domains
     * @return array<int, string>
     */
    private function composeServiceNames(array $domains): array
    {
        $serviceNames = $this->composeServices;
        foreach (array_keys($domains) as $serviceName) {
            if (! in_array($serviceName, $serviceNames, true)) {
                $serviceNames[] = $serviceName;
            }
        }

        return $serviceNames;
    }

    /**
     * @param  array<int, array<string, mixed>>  $rows
     * @return array<int, array<string, mixed>>
     */
    private function sortDomainRowsByDnsStatus(array $rows): array
    {
        return collect($rows)
            ->sortBy(fn (array $row): int => ($row['dns_status'] ?? null) === 'failed' ? 0 : 1)
            ->values()
            ->all();
    }

    /**
     * @param  array<string, array{status?: string, message?: string, expected_ip?: ?string, checked_at?: ?string}>  $stored
     * @return array<string, mixed>
     */
    private function domainRowFromStored(string $url, ?string $service, array $stored): array
    {
        $key = $this->domainDnsStatusKey($url, $service);
        $entry = $stored[$key] ?? null;
        $port = $this->effectiveDomainInternalPort($url, $service);

        $row = [
            'url' => $url,
            'service' => $service,
            'internal_port' => $port['internal_port'],
            'has_port_override' => $port['has_port_override'],
            'inherited_port' => $this->inheritedDomainInternalPort($service),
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
    private function effectiveDomainInternalPort(string $url, ?string $service = null): array
    {
        $canonical = DomainPortOverrides::withoutPort($url);
        $overrides = $this->application->domain_port_overrides ?? [];
        $legacyPortPart = DomainUrlParts::split($url)['port'] ?? '';
        $legacyPort = $legacyPortPart !== '' ? (int) $legacyPortPart : null;

        if (array_key_exists($canonical, $overrides)) {
            return ['internal_port' => (int) $overrides[$canonical], 'has_port_override' => true];
        }

        if ($legacyPort !== null) {
            return ['internal_port' => $legacyPort, 'has_port_override' => true];
        }

        return ['internal_port' => $this->inheritedDomainInternalPort($service), 'has_port_override' => false];
    }

    /**
     * The internal port a domain uses when it has no per-domain override.
     */
    private function inheritedDomainInternalPort(?string $service = null): ?int
    {
        $composePort = dockerComposeServicePort($this->application->docker_compose_raw, $service);
        if ($composePort !== null) {
            return $composePort;
        }

        if ($this->isCompose && $service !== null) {
            return null;
        }

        if ($this->application->settings?->is_static) {
            return 80;
        }

        $exposed = $this->application->ports_exposes_array;

        return isset($exposed[0]) && is_numeric($exposed[0]) && (int) $exposed[0] > 0
            ? (int) $exposed[0]
            : null;
    }

    public function currentRowPort(string $url): ?int
    {
        $canonical = DomainPortOverrides::withoutPort($url);
        $override = ($this->application->domain_port_overrides ?? [])[$canonical] ?? null;
        if (filled($override) && (int) $override > 0) {
            return (int) $override;
        }

        $legacy = DomainUrlParts::split($url)['port'] ?? '';

        return $legacy !== '' && ctype_digit($legacy) ? (int) $legacy : null;
    }

    public function shouldConfirmPort(?int $port, ?int $currentPort = null, ?string $serviceName = null): bool
    {
        if ($this->forceUseUnknownPort || $port === null) {
            return false;
        }
        if ($currentPort !== null && $port === $currentPort) {
            return false;
        }

        return $this->application->portRequiresConfirmation($port, $serviceName);
    }

    /**
     * @return array<string, array<string, mixed>>
     */
    private function storedDomainDnsStatuses(): array
    {
        $stored = $this->application->domain_dns_statuses;

        return is_array($stored) ? $stored : [];
    }

    private function domainDnsStatusKey(string $url, ?string $service = null): string
    {
        return $service ? "{$service}|{$url}" : $url;
    }

    /**
     * @param  array<int, string>  $urls
     * @return array<string, string>
     */
    public function dnsEntriesForUrls(array $urls, ?string $service = null): array
    {
        $entries = [];
        foreach ($urls as $url) {
            $entries[$this->domainDnsStatusKey($url, $service)] = $url;
        }

        return $entries;
    }

    /**
     * Persist current domain row DNS results and drop statuses for removed domains.
     *
     * @param  array<int, string>  $startingCheckKeys  Status keys whose check is being started by this call.
     *                                                 They are allowed to replace a stored completed result.
     */
    public function persistDomainDnsStatuses(array $startingCheckKeys = []): void
    {
        $statuses = [];

        foreach ($this->domainRows as $row) {
            $url = $row['url'] ?? null;
            if (! is_string($url) || $url === '') {
                continue;
            }

            $key = $this->domainDnsStatusKey($url, $row['service'] ?? null);
            $status = $row['dns_status'] ?? 'pending';
            if ($status === 'pending') {
                // Keep previously stored value for unchecked domains if present.
                $existing = data_get($this->storedDomainDnsStatuses(), $key);
                if (is_array($existing) && filled(data_get($existing, 'status'))) {
                    $statuses[$key] = $existing;
                }

                continue;
            }

            $statuses[$key] = [
                'status' => $status,
                'message' => (string) ($row['dns_message'] ?? ''),
                'expected_ip' => $row['expected_ip'] ?? $this->serverIp,
                'checked_at' => $row['checked_at'] ?? now()->toIso8601String(),
                'check_id' => $row['check_id'] ?? null,
            ];
        }

        DB::transaction(function () use (&$statuses, $startingCheckKeys): void {
            $application = Application::query()->lockForUpdate()->findOrFail($this->application->id);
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

        $this->application->domain_dns_statuses = $statuses === [] ? null : $statuses;
    }

    public function pruneDomainDnsStatusesToCurrentDomains(): void
    {
        $this->application->refresh();
        // Rebuild rows from current domain list, keep only matching stored keys.
        $this->domainRows = $this->buildDomainRows();
        $this->persistDomainDnsStatuses();
    }

    /**
     * @param  array<int, string>  $urls
     */
    public function markUrlsAsChecking(array $urls, ?string $service = null, ?string $checkId = null): void
    {
        foreach ($this->domainRows as $index => $row) {
            if (! in_array($row['url'], $urls, true)) {
                continue;
            }

            if ($service !== null && ($row['service'] ?? null) !== $service) {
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
    public function markUrlsDnsCheckUnavailable(array $urls, ?string $service = null, ?string $checkId = null): void
    {
        $this->markUrlsAsChecking($urls, $service, $checkId);

        foreach ($this->domainRows as $index => $row) {
            if (! in_array($row['url'], $urls, true)) {
                continue;
            }

            if ($service !== null && ($row['service'] ?? null) !== $service) {
                continue;
            }

            $this->domainRows[$index]['dns_status'] = 'skipped';
            $this->domainRows[$index]['dns_message'] = 'DNS check could not be started.';
            $this->domainRows[$index]['checked_at'] = now()->toIso8601String();
        }
    }

    /**
     * Run a first-time DNS check for newly added/updated domain URLs and persist results.
     *
     * @param  array<int, string>  $urls
     */
    public function checkUrlsDns(array $urls, ?string $service = null): void
    {
        if ($urls === []) {
            return;
        }

        $urlSet = array_fill_keys($urls, true);
        $server = $this->application->destination?->server;
        $skipDns = ! $this->dnsValidationEnabled
            || ! $server
            || $this->application->additional_servers->count() > 0;
        $indexesToCheck = [];

        foreach ($this->domainRows as $index => $row) {
            $url = $row['url'] ?? null;
            if (! is_string($url) || ! isset($urlSet[$url])) {
                continue;
            }

            if ($service !== null && ($row['service'] ?? null) !== $service) {
                continue;
            }

            if ($skipDns) {
                $reason = ! $this->dnsValidationEnabled
                    ? 'DNS validation is disabled in instance settings.'
                    : ($this->application->additional_servers->count() > 0
                        ? 'DNS check skipped for multi-server applications.'
                        : 'No server available for DNS validation.');

                $this->domainRows[$index]['dns_status'] = 'skipped';
                $this->domainRows[$index]['dns_message'] = $reason;
                $this->domainRows[$index]['checked_at'] = now()->toIso8601String();
                $this->domainRows[$index]['expected_ip'] = $this->serverIp;

                continue;
            }

            $indexesToCheck[] = $index;
        }

        if ($server && $indexesToCheck !== []) {
            $this->applyDnsStatuses($indexesToCheck, $server);
        }

        $this->persistDomainDnsStatuses();
    }

    /**
     * @param  array<int, int>  $indexes
     */
    private function applyDnsStatuses(array $indexes, Server $server): void
    {
        $entries = [];
        foreach ($indexes as $index) {
            $entries[(string) $index] = $this->domainRows[$index]['url'];
        }

        $results = CheckDomainDns::run($entries, $server, $this->serverIp);

        foreach ($results as $index => $result) {
            $index = (int) $index;
            $this->domainRows[$index]['dns_status'] = $result['status'];
            $this->domainRows[$index]['dns_message'] = $result['message'];
            $this->domainRows[$index]['expected_ip'] = $result['expected_ip'];
            $this->domainRows[$index]['checked_at'] = $result['checked_at'];
            $this->domainRows[$index]['check_id'] = null;
        }
    }

    /**
     * Queues a DNS check job for each URL; the rows show "Checking DNS..." until the job stores its result.
     *
     * @param  array<int, string>  $urls
     */
    public function queueUrlsDns(array $urls, DomainResult $result, ?string $service = null): void
    {
        foreach ($this->dnsEntriesForUrls($urls, $service) as $statusKey => $url) {
            $checkId = new_public_id();
            $this->markUrlsAsChecking([$url], $service, $checkId);
            $this->persistDomainDnsStatuses([$statusKey]);

            try {
                $this->dispatchDnsCheck($statusKey, $url, $checkId);
            } catch (\Throwable) {
                $this->markUrlsDnsCheckUnavailable([$url], $service, $checkId);
                $this->persistDomainDnsStatuses();
                $result->toast('error', 'The DNS check could not be started. Try again from the Domains page.');
            }
        }
    }

    public function dispatchDnsCheck(string $statusKey, string $url, string $checkId): void
    {
        CheckDomainDnsJob::dispatch(
            $this->application,
            $statusKey,
            $url,
            $this->application->destination?->server,
            $this->serverIp,
            $checkId,
            $this->application->additional_servers->count() > 0,
        );
    }

    /**
     * @return Collection<int, string>
     */
    public function currentDomainList(?string $serviceName = null): Collection
    {
        if ($this->isCompose) {
            $domains = $this->composeDomains();
            $domainString = is_array($domains[$serviceName] ?? null)
                ? ($domains[$serviceName]['domain'] ?? null)
                : null;

            return collect(DomainUrls::split(is_string($domainString) ? $domainString : null));
        }

        return collect(DomainUrls::split($this->application->fqdn));
    }

    /**
     * Saves the domain list of the application or of one compose service. Returns false when an error toast was
     * sent or the domains conflict with other resources ($result->conflicts; the model is reverted).
     *
     * @param  Collection<int, string>  $domains
     */
    public function saveDomainList(
        DomainResult $result,
        Collection $domains,
        ?string $serviceName = null,
        bool $checkConflicts = true,
        ?Collection $noindexDomains = null,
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

        $intendedComposeOverrides = null;

        if ($this->isCompose) {
            if (blank($serviceName)) {
                $result->toast('error', 'A service is required for compose domains.');

                return false;
            }

            $allDomains = $this->composeDomains();
            $previousServiceUrls = $this->currentDomainList($serviceName);
            $normalizedPorts = DomainPortOverrides::normalize($domainString, $this->application->domain_port_overrides);
            $domainString = $normalizedPorts['fqdn'];
            $intendedComposeOverrides = $this->mergeComposeDomainPortOverrides(
                $previousServiceUrls,
                $domainString,
                $normalizedPorts['overrides'] ?? null,
            );

            $existing = is_array($allDomains[$serviceName] ?? null) ? $allDomains[$serviceName] : [];
            // Preserve stored redirect only — pending Direction dropdown values must not
            // persist until setServiceRedirect() runs.
            $allDomains[$serviceName] = array_merge($existing, ['domain' => $domainString]);

            $this->application->docker_compose_domains = json_encode($allDomains);
            $this->application->domain_port_overrides = $intendedComposeOverrides;
            $this->application->fqdn = null;
        } else {
            $this->application->fqdn = $domainString;
        }

        if ($noindexDomains !== null) {
            $this->application->setNoindexDomains($noindexDomains);
        }

        if ($checkConflicts && ! $this->forceSaveDomains) {
            $usage = checkDomainUsage(resource: $this->application);
            if ($usage['hasConflicts']) {
                $result->conflicts = $usage['conflicts'];

                // Revert in-memory mutation so a cancelled conflict leaves model clean
                $this->application->refresh();

                return false;
            }
        } else {
            $this->forceSaveDomains = false;
        }

        if (sslipDomainWarning($domainString ?? '')) {
            $result->toast('warning', __('warning.sslipdomain'));
        }

        $this->application->save();

        if ($this->isCompose && ($this->application->domain_port_overrides ?? null) !== $intendedComposeOverrides) {
            $this->application->domain_port_overrides = $intendedComposeOverrides;
            $this->application->save();
        }

        $this->resetDefaultLabels($result);
        $result->event('configurationChanged');

        return true;
    }

    /**
     * @param  Collection<int, string>  $previousServiceUrls
     * @param  array<string, int>|null  $incomingOverrides
     * @return array<string, int>|null
     */
    private function mergeComposeDomainPortOverrides(Collection $previousServiceUrls, ?string $newDomainString, ?array $incomingOverrides): ?array
    {
        $merged = $this->application->domain_port_overrides ?? [];
        $newCanonical = collect(DomainUrls::split($newDomainString))
            ->map(fn (string $url): string => DomainPortOverrides::withoutPort($url))
            ->all();

        foreach ($previousServiceUrls as $url) {
            $canonical = DomainPortOverrides::withoutPort($url);
            if (! in_array($canonical, $newCanonical, true)) {
                unset($merged[$canonical]);
            }
        }

        foreach ($incomingOverrides ?? [] as $url => $port) {
            $merged[$url] = (int) $port;
        }

        return $merged ?: null;
    }

    /**
     * Regenerates the container labels when Coolify manages them (readonly labels).
     */
    public function resetDefaultLabels(DomainResult $result): void
    {
        try {
            if (! $this->application->settings->is_container_label_readonly_enabled) {
                return;
            }

            $customLabels = str(implode('|coolify|', generateLabelsApplication($this->application)))->replace('|coolify|', "\n");
            $this->application->custom_labels = base64_encode($customLabels);
            $this->application->save();
            $result->event('configurationChanged');
        } catch (\Throwable $e) {
            $result->handled($e);
        }
    }

    public function savedRedirectForService(?string $serviceName): string
    {
        if ($this->isCompose && filled($serviceName)) {
            $entry = $this->composeDomains()[$serviceName] ?? null;
            $stored = is_array($entry) ? ($entry['redirect'] ?? null) : null;

            return DomainUrls::normalizeRedirect(is_string($stored) ? $stored : null);
        }

        return DomainUrls::normalizeRedirect($this->application->redirect ?? null);
    }

    /**
     * Persist missing www/non-www counterparts as normal domains (not suggestions).
     *
     * @return bool false when save was blocked (e.g. domain conflict modal shown)
     */
    public function ensureWwwNonWwwPairsConfigured(DomainResult $result, ?string $serviceName = null): bool
    {
        $current = $this->currentDomainList($serviceName);
        $knownHosts = [];

        foreach ($current as $url) {
            $host = DomainUrls::host($url);
            if ($host !== null) {
                $knownHosts[strtolower($host)] = true;
            }
        }

        $toAdd = collect();
        foreach ($current as $url) {
            // Include sslip/nip so compose/dev hosts can still get redirect pairs.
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

            $knownHosts[$hostKey] = true;
            $toAdd->push($counterpart);
        }

        if ($toAdd->isEmpty()) {
            return true;
        }

        $merged = $current->merge($toAdd)->unique()->values();
        $result->pending('redirect', $serviceName);

        // Skip DNS: pairing for redirects must still be configured even when DNS is not ready.
        if (! $this->saveDomainList($result, $merged, $serviceName)) {
            return false;
        }

        $result->pending(null);

        return true;
    }

    /**
     * When saved redirect is www/non-www, ensure missing counterparts exist as real domains
     * (not suggestion rows the user must click Add domain for).
     *
     * @return array<int, string> newly added domain URLs
     */
    public function syncRedirectDomainPairs(DomainResult $result, ?string $serviceName = null): array
    {
        if ($this->labelsAreWritable) {
            return [];
        }

        $user = auth()->user();
        if ($user === null || ! $user->can('update', $this->application)) {
            return [];
        }

        if ($this->isCompose && $serviceName === null) {
            $added = [];
            foreach ($this->composeServiceNames($this->composeDomains()) as $name) {
                $added = array_merge($added, $this->syncRedirectDomainPairs($result, $name));
            }

            return array_values(array_unique($added));
        }

        $redirect = $this->savedRedirectForService($serviceName);
        if (! in_array($redirect, ['www', 'non-www'], true)) {
            return [];
        }

        $before = $this->currentDomainList($serviceName)->all();
        if (! $this->ensureWwwNonWwwPairsConfigured($result, $serviceName)) {
            return [];
        }

        $this->application->refresh();
        $after = $this->currentDomainList($serviceName);

        return $after->reject(fn (string $url) => in_array($url, $before, true))->values()->all();
    }

    public function missingRedirectDomainMessage(string $redirect, Collection $domains): ?string
    {
        return DomainUrls::missingRedirectDomainMessage($redirect, $domains, $this->serverIp, $this->serverIpConfigured);
    }

    public function dnsResource(): Model
    {
        return $this->application;
    }

    public function dnsTeamId(): int
    {
        return $this->application->team()?->id ?? throw new \RuntimeException('The resource has no team.');
    }

    public function dnsTargetServer(): ?Server
    {
        return $this->application->destination?->server;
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
        return $this->application;
    }

    public function otherDnsResourcesForHostname(string $hostname): array
    {
        return [];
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
