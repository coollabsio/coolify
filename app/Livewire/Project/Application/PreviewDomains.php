<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\Preview\PreviewDomainEditor;
use App\Models\ApplicationPreview;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

class PreviewDomains extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;

    public ApplicationPreview $preview;

    /** @var array<int, array<string, mixed>> */
    #[Locked]
    public array $domainRows = [];

    public array $newDomainParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public ?string $newDomainService = null;

    /**
     * Parsed once on mount and on save. Each parse queues a file sync job, so the
     * 2-second DNS poll must not parse the compose file on every render.
     *
     * @var array<int, string>
     */
    #[Locked]
    public array $composeServices = [];

    public array $editingDomainParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public ?int $editingIndex = null;

    public bool $showPortWarningModal = false;

    public bool $forceUseUnknownPort = false;

    public ?int $unrecognizedPort = null;

    public ?string $pendingPortAction = null;

    public function mount(): void
    {
        $this->authorize('view', $this->preview->application);
        $this->refreshDomains();
        if ($this->preview->application->build_pack === 'dockercompose') {
            $this->composeServices = $this->composeServices();
            $this->newDomainService = $this->composeServices[0] ?? null;
        }
    }

    public function getListeners(): array
    {
        return $this->teamChannelListeners(['DnsRecordConfigurationFinished' => 'dnsRecordConfigurationFinished']);
    }

    /**
     * The payload comes from the browser; members without update access also receive it and are ignored.
     */
    public function dnsRecordConfigurationFinished(array $event): void
    {
        if (! auth()->user()?->can('update', $this->preview->application)) {
            return;
        }

        $event = $this->teamChannelPayload($event);

        if (! is_string($event['hostname'] ?? null) || ! is_string($event['resourceType'] ?? null)
            || ! is_scalar($event['resourceId'] ?? null) || ! is_bool($event['successful'] ?? null)
            || ! is_string($event['credential'] ?? null) || ! is_string($event['message'] ?? null)
            || ! is_numeric($event['teamId'] ?? null)
            || (int) $event['teamId'] !== $this->preview->team()?->id
            || $event['resourceType'] !== $this->preview->getMorphClass()
            || (string) $event['resourceId'] !== (string) $this->preview->getKey()) {
            return;
        }

        $this->refreshDomains();
        if ($event['successful']) {
            $this->dispatch('success', $event['message']);

            return;
        }
        $this->dispatch('error', "DNS record could not be added for {$event['hostname']}: {$event['message']}");
    }

    public function render()
    {
        return view('livewire.project.application.preview-domains', [
            'isCompose' => $this->preview->application->build_pack === 'dockercompose',
        ]);
    }

    public function addDomain(): void
    {
        $this->authorize('update', $this->preview->application);
        if ($this->preview->application->build_pack === 'dockercompose'
            && ($this->newDomainService === null || ! in_array($this->newDomainService, $this->composeServices, true))) {
            $this->addError('newDomainService', 'Select a valid Compose service.');

            return;
        }
        $domain = $this->validatedDomain($this->newDomainParts, 'newDomainParts.host');
        if ($domain === null) {
            return;
        }
        $canonicalDomain = DomainPortOverrides::withoutPort($domain);
        if (collect($this->domainRows)->contains(
            fn (array $row): bool => DomainPortOverrides::withoutPort($row['url']) === $canonicalDomain
                && $row['service'] === $this->newDomainService
        )) {
            $this->addError('newDomainParts.host', 'This domain is already configured.');

            return;
        }
        if ($this->shouldConfirmPort($this->portFromParts($this->newDomainParts), serviceName: $this->newDomainService)) {
            $this->openPortWarning($this->portFromParts($this->newDomainParts), 'add');

            return;
        }
        $this->domainRows[] = $this->makeRow($domain, $this->newDomainService);
        $index = array_key_last($this->domainRows);
        $checkId = new_public_id();
        $this->domainRows[$index]['dns_status'] = 'checking';
        $this->domainRows[$index]['dns_message'] = 'Checking DNS...';
        $this->domainRows[$index]['check_id'] = $checkId;
        if (! $this->persistDomains(startingCheckIndex: $index)) {
            return;
        }
        $domain = $this->domainRows[$index]['url'] ?? DomainPortOverrides::withoutPort($domain);
        $this->newDomainParts = DomainUrlParts::empty();
        $this->newDomainService = $this->preview->application->build_pack === 'dockercompose'
            ? ($this->composeServices[0] ?? null)
            : null;
        $this->forceUseUnknownPort = false;
        $this->dispatch('close-preview-domain-add', previewId: $this->preview->id);

        try {
            $this->editor()->queueDnsCheck($domain, $this->domainRows[$index]['service'], $checkId);
            $this->dispatch('success', 'Domain added. DNS check started.');
        } catch (\Throwable) {
            $this->domainRows[$index]['dns_status'] = 'skipped';
            $this->domainRows[$index]['dns_message'] = 'DNS check could not be started.';
            $this->domainRows[$index]['check_id'] = null;
            $this->persistDnsStatuses([$this->statusKey($domain, $this->domainRows[$index]['service'])]);
            $this->dispatch('error', 'Domain added, but the DNS check could not be started. Try again from the preview domains list.');
        }
    }

    public function generateDomain(): void
    {
        $this->authorize('update', $this->preview->application);
        $this->preview->refresh();
        $dnsCleanup = app(ManagedDnsRecordCleanup::class);
        $previousDnsHostnames = $dnsCleanup->hostnamesOf($this->preview);
        if ($this->preview->application->build_pack === 'dockercompose') {
            if ($this->newDomainService === null && $this->domainRows === []) {
                $this->preview->generate_preview_fqdn_compose(generateWithoutApplicationDomain: true);
            } else {
                $service = $this->newDomainService ?? data_get($this->domainRows, '0.service');
                foreach ($this->generateComposeDomains((string) $service) as $domain) {
                    $alreadyExists = collect($this->domainRows)->contains(
                        fn (array $row): bool => DomainPortOverrides::withoutPort($row['url']) === DomainPortOverrides::withoutPort($domain)
                            && $row['service'] === $service
                    );
                    if (! $alreadyExists) {
                        $this->domainRows[] = $this->makeRow($domain, $service);
                    }
                }

                if (! $this->persistDomains()) {
                    return;
                }
            }
        } else {
            $this->preview->generate_preview_fqdn(generateWithoutApplicationDomain: true);
        }
        $dnsCleanup->queueReleaseOfRemovedHostnames($this->preview, $previousDnsHostnames, $this->preview->application->team()->id);
        $this->refreshDomains();
        $this->dispatch('success', 'Domain generated.');
    }

    public function startEdit(int $index): void
    {
        $this->authorize('update', $this->preview->application);
        if (! isset($this->domainRows[$index])) {
            return;
        }
        $this->editingIndex = $index;
        $this->editingDomainParts = DomainUrlParts::split($this->domainRows[$index]['url']);
        $canonical = DomainPortOverrides::withoutPort($this->domainRows[$index]['url']);
        $savedPort = ($this->preview->domain_port_overrides ?? [])[$canonical] ?? null;
        if (filled($savedPort)) {
            $this->editingDomainParts['port'] = (string) $savedPort;
        }
        $this->resetErrorBag('editingDomainParts.host');
        $this->dispatch('open-preview-domain-edit', previewId: $this->preview->id);
    }

    public function updateDomain(): void
    {
        $this->authorize('update', $this->preview->application);
        if ($this->editingIndex === null || ! isset($this->domainRows[$this->editingIndex])) {
            return;
        }
        $domain = $this->validatedDomain($this->editingDomainParts, 'editingDomainParts.host');
        if ($domain === null) {
            return;
        }
        $oldUrl = $this->domainRows[$this->editingIndex]['url'];
        $dnsRelevantChange = DomainUrlParts::hasDnsRelevantChange($oldUrl, $domain);
        if ($this->shouldConfirmPort($this->portFromParts($this->editingDomainParts), $this->currentRowPort($oldUrl), $this->domainRows[$this->editingIndex]['service'])) {
            $this->openPortWarning($this->portFromParts($this->editingDomainParts), 'update');

            return;
        }
        if (blank(DomainUrlParts::split($domain)['port'] ?? null)) {
            $portOverrides = $this->preview->domain_port_overrides ?? [];
            unset($portOverrides[DomainPortOverrides::withoutPort($oldUrl)]);
            unset($portOverrides[DomainPortOverrides::withoutPort($domain)]);
            $this->preview->domain_port_overrides = $portOverrides ?: null;
        }
        $this->domainRows[$this->editingIndex]['url'] = $domain;
        $checkId = $dnsRelevantChange ? new_public_id() : null;
        if ($dnsRelevantChange) {
            $this->domainRows[$this->editingIndex]['dns_status'] = 'checking';
            $this->domainRows[$this->editingIndex]['dns_message'] = 'Checking DNS...';
            $this->domainRows[$this->editingIndex]['check_id'] = $checkId;
        }
        $index = $this->editingIndex;
        $this->editingIndex = null;
        if (! $this->persistDomains(startingCheckIndex: $dnsRelevantChange ? $index : null)) {
            return;
        }
        $domain = $this->domainRows[$index]['url'];
        $this->forceUseUnknownPort = false;
        $this->dispatch('close-preview-domain-edit', previewId: $this->preview->id);

        if (! $dnsRelevantChange) {
            $this->dispatch('success', 'Domain updated.');

            return;
        }

        try {
            $this->editor()->queueDnsCheck($domain, $this->domainRows[$index]['service'], $checkId);
            $this->dispatch('success', 'Domain updated. DNS check started.');
        } catch (\Throwable) {
            $this->domainRows[$index]['dns_status'] = 'skipped';
            $this->domainRows[$index]['dns_message'] = 'DNS check could not be started.';
            $this->domainRows[$index]['check_id'] = null;
            $this->persistDnsStatuses([$this->statusKey($domain, $this->domainRows[$index]['service'])]);
            $this->dispatch('error', 'Domain updated, but the DNS check could not be started. Try again from the preview domains list.');
        }
    }

    public function regenerateEditingDomain(): void
    {
        $this->authorize('update', $this->preview->application);
        if ($this->editingIndex === null || ! isset($this->domainRows[$this->editingIndex])) {
            return;
        }

        $host = $this->editor()->regeneratedHost((string) $this->editingDomainParts['host']);
        if ($host === null) {
            $this->dispatch('error', 'No server found for this preview.');

            return;
        }
        if ($host === '') {
            return;
        }

        $this->editingDomainParts['host'] = $host;
    }

    public function cancelEdit(): void
    {
        $this->editingIndex = null;
        $this->editingDomainParts = DomainUrlParts::empty();
        $this->resetErrorBag('editingDomainParts.host');
    }

    public function confirmUseUnknownPort(): void
    {
        $this->authorize('update', $this->preview->application);
        $this->forceUseUnknownPort = true;
        $this->showPortWarningModal = false;
        $action = $this->pendingPortAction;
        $this->pendingPortAction = null;

        if ($action === 'update') {
            $this->updateDomain();

            return;
        }

        $this->addDomain();
    }

    public function cancelUseUnknownPort(): void
    {
        $this->showPortWarningModal = false;
        $this->forceUseUnknownPort = false;
        $this->unrecognizedPort = null;
        $this->pendingPortAction = null;
    }

    public function removeDomain(int $index): void
    {
        $this->authorize('update', $this->preview->application);
        if (! isset($this->domainRows[$index])) {
            return;
        }
        if ($this->editingIndex === $index) {
            $this->editingIndex = null;
            $this->dispatch('close-preview-domain-edit', previewId: $this->preview->id);
        } elseif ($this->editingIndex !== null && $this->editingIndex > $index) {
            $this->editingIndex--;
        }
        unset($this->domainRows[$index]);
        $this->domainRows = array_values($this->domainRows);
        if (! $this->persistDomains()) {
            return;
        }
        $this->dispatch('success', 'Domain removed.');
    }

    public function removeDomainByKey(string $domainKey): void
    {
        $index = collect($this->domainRows)->search(
            fn (array $row): bool => hash_equals($domainKey, $this->statusKey($row['url'], $row['service']))
        );

        if ($index === false) {
            return;
        }

        $this->removeDomain((int) $index);
    }

    public function checkAllDns(): void
    {
        $this->authorize('update', $this->preview->application);
        foreach (array_keys($this->domainRows) as $index) {
            $this->queueDnsCheck($index);
        }
    }

    public function checkDomainDns(int $index): void
    {
        $this->authorize('update', $this->preview->application);
        $this->queueDnsCheck($index);
    }

    private function queueDnsCheck(int $index): void
    {
        if (! isset($this->domainRows[$index])) {
            return;
        }

        $row = $this->domainRows[$index];
        $statusKey = $this->statusKey($row['url'], $row['service']);
        $checkId = new_public_id();
        $this->domainRows[$index]['dns_status'] = 'checking';
        $this->domainRows[$index]['dns_message'] = 'Checking DNS...';
        $this->domainRows[$index]['check_id'] = $checkId;
        $this->persistDnsStatuses([$statusKey]);

        try {
            $this->editor()->queueDnsCheck($row['url'], $row['service'], $checkId);
        } catch (\Throwable) {
            $this->domainRows[$index]['dns_status'] = 'skipped';
            $this->domainRows[$index]['dns_message'] = 'DNS check could not be started.';
            $this->domainRows[$index]['check_id'] = null;
            $this->persistDnsStatuses([$statusKey]);
        }
    }

    public function pollDnsChecks(): void
    {
        $this->authorize('view', $this->preview->application);
        $checkingRows = collect($this->domainRows)
            ->where('dns_status', 'checking')
            ->values();

        $this->refreshDomains();

        foreach ($checkingRows as $checkingRow) {
            $row = collect($this->domainRows)->first(fn (array $row): bool => $row['url'] === $checkingRow['url']
                && ($row['service'] ?? null) === ($checkingRow['service'] ?? null));

            if (! is_array($row) || $row['dns_status'] === 'checking') {
                continue;
            }

            $this->dispatchDnsCheckNotification($row['url'], $row['dns_status']);
        }
    }

    private function dispatchDnsCheckNotification(string $url, string $status): void
    {
        $host = parse_url($url, PHP_URL_HOST) ?: $url;

        match ($status) {
            'ok' => $this->dispatch('success', "DNS is configured correctly for {$host}."),
            'failed' => $this->dispatch('error', "DNS is not configured for {$host}. Review the required DNS record. If you changed it recently, DNS propagation can take some time, so please try again later."),
            default => $this->dispatch('info', "DNS check skipped for {$host}."),
        };
    }

    private function applyDnsCheck(int $index): void
    {
        if (! isset($this->domainRows[$index])) {
            return;
        }
        $result = $this->checkUrlDns($this->domainRows[$index]['url'], (string) $index);
        $this->domainRows[$index]['dns_status'] = $result['status'];
        $this->domainRows[$index]['dns_message'] = $result['message'];
    }

    private function editor(): PreviewDomainEditor
    {
        return new PreviewDomainEditor($this->preview);
    }

    private function checkUrlDns(string $url, string $key = 'domain'): array
    {
        return $this->editor()->checkUrlDns($url, $key);
    }

    private function refreshDomains(): void
    {
        $editingRow = $this->editingIndex !== null ? ($this->domainRows[$this->editingIndex] ?? null) : null;
        $this->domainRows = $this->editor()->rows();
        if ($editingRow !== null) {
            $index = collect($this->domainRows)->search(fn (array $row): bool => $row['url'] === $editingRow['url']
                && $row['service'] === $editingRow['service']);
            $this->editingIndex = $index === false ? null : (int) $index;
        }
    }

    /**
     * @param  int|null  $startingCheckIndex  Index of the row whose DNS check starts with this change.
     */
    private function persistDomains(?int $startingCheckIndex = null): bool
    {
        $editor = $this->editor();
        $rows = $editor->persist($this->domainRows, $startingCheckIndex);
        if ($rows === null) {
            $this->refreshDomains();
            $this->dispatch('error', 'Compose configuration could not be parsed. Preview domains were not changed.');

            return false;
        }
        if ($editor->lastComposeServices !== null) {
            $this->composeServices = $editor->lastComposeServices;
        }
        $this->domainRows = $rows;
        $this->refreshDomains();
        $this->dispatch('update_links');
        $this->dispatch('previewDomainsChanged');

        return true;
    }

    /**
     * The rows of an open page can be older than the results that DNS jobs stored meanwhile,
     * so a stored result is replaced only for the keys that the caller changes.
     *
     * @param  array<int, string>  $changedKeys  Status keys that this call changes.
     */
    private function persistDnsStatuses(array $changedKeys = []): void
    {
        $this->editor()->persistDnsStatuses($this->domainRows, $changedKeys);
    }

    private function validatedDomain(array $parts, string $errorKey): ?string
    {
        [$domain, $error] = $this->editor()->validatedDomain($parts);
        if ($error !== null) {
            $this->addError($errorKey, $error);

            return null;
        }

        return $domain;
    }

    private function makeRow(string $url, ?string $service, array $statuses = []): array
    {
        return $this->editor()->makeRow($url, $service, $statuses);
    }

    /**
     * @param  array{scheme: string, host: string, port: string, path: string}  $parts
     */
    private function portFromParts(array $parts): ?int
    {
        return $this->editor()->portFromParts($parts);
    }

    private function currentRowPort(string $url): ?int
    {
        return $this->editor()->currentRowPort($url);
    }

    private function shouldConfirmPort(?int $port, ?int $currentPort = null, ?string $serviceName = null): bool
    {
        if ($this->forceUseUnknownPort) {
            return false;
        }

        return $this->editor()->portNeedsConfirmation($port, $currentPort, $serviceName);
    }

    private function openPortWarning(?int $port, string $action): void
    {
        $this->unrecognizedPort = $port;
        $this->pendingPortAction = $action;
        $this->showPortWarningModal = true;
    }

    private function statusKey(string $url, ?string $service): string
    {
        return $this->editor()->statusKey($url, $service);
    }

    private function generateComposeDomains(string $service): array
    {
        return $this->editor()->generateComposeDomains($service);
    }

    private function composeServices(bool $failOnError = false): array
    {
        return $this->editor()->composeServices($failOnError);
    }
}
