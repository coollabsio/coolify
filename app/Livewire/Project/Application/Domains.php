<?php

namespace App\Livewire\Project\Application;

use App\Actions\Domains\Application\AddApplicationDomain;
use App\Actions\Domains\Application\CheckApplicationDomainDns;
use App\Actions\Domains\Application\GenerateApplicationDomain;
use App\Actions\Domains\Application\RegenerateApplicationDomainHost;
use App\Actions\Domains\Application\RemoveApplicationDomain;
use App\Actions\Domains\Application\SaveApplicationDomainSetting;
use App\Actions\Domains\Application\SetApplicationDomainRedirect;
use App\Actions\Domains\Application\UpdateApplicationDomain;
use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Livewire\Concerns\InteractsWithCloudflareDomainConnect;
use App\Livewire\Concerns\InteractsWithDnsProviders;
use App\Models\Application;
use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

/**
 * The Domains page of an application. The domain logic is in app/Actions/Domains (ApplicationDomains and the
 * actions in Application/ and Dns/), which the Svelte section (Web\Resource\Sections\DomainsSection) uses too.
 * This component keeps the page state (forms, dialogs, the pending save after a confirmation).
 */
class Domains extends Component
{
    use AuthorizesRequests;
    use InteractsWithCloudflareDomainConnect;
    use InteractsWithDnsProviders;
    use ListensToTeamChannel;

    public Application $application;

    public string $redirect = 'both';

    public bool $isForceHttpsEnabled = true;

    public bool $isPermanentRedirectEnabled = false;

    /**
     * Per compose-service www/non-www redirect direction.
     * Keys are wire-safe (dots encoded) — use serviceRedirectWireKey().
     *
     * @var array<string, string>
     */
    public array $serviceRedirects = [];

    /** Compose service name when a pending domain conflict belongs to setServiceRedirect. */
    public ?string $pendingRedirectService = null;

    public string $newDomain = '';

    public array $newDomainParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public bool $newDomainPartsChanged = false;

    public ?string $newDomainService = null;

    public ?int $editingIndex = null;

    public string $editingDomain = '';

    public array $editingDomainParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public bool $editingDomainPartsChanged = false;

    public ?string $editingService = null;

    public string $editingIndexing = 'index';

    public string $editingRedirect = 'both';

    public string $editingOriginalRedirect = 'both';

    public bool $editingDomainWasRegenerated = false;

    public ?string $editingGeneratedHost = null;

    /** The internal port the edited domain uses when its Port field is empty. */
    public ?int $editingInheritedPort = null;

    /** @var array<int, array{url: string, service: ?string, dns_status: string, dns_message: string, expected_ip: ?string, checked_at?: ?string, is_suggested?: bool, suggested_for?: ?string, suggestion_label?: ?string, needs_force_add?: bool, internal_port?: ?int, has_port_override?: bool, inherited_port?: ?int}> */
    #[Locked]
    public array $domainRows = [];

    /** @var array<int, string> */
    public array $composeServices = [];

    public array $domainConflicts = [];

    public bool $showDomainConflictModal = false;

    public bool $showPortWarningModal = false;

    public bool $forceUseUnknownPort = false;

    public ?int $unrecognizedPort = null;

    public ?string $pendingPortAction = null;

    public bool $forceSaveDomains = false;

    public bool $showEditDomainModal = false;

    /** Pending save path after conflict confirmation: add | update | suggested | redirect */
    public ?string $pendingAction = null;

    public bool $isCompose = false;

    public bool $labelsAreWritable = false;

    public bool $isCheckingDns = false;

    #[Locked]
    public bool $dnsValidationEnabled = true;

    /** Resolved or literal IP users should point DNS at. */
    #[Locked]
    public ?string $serverIp = null;

    /** Raw server IP/hostname as configured (may be a hostname). */
    #[Locked]
    public ?string $serverIpConfigured = null;

    protected $listeners = [
        'configurationChanged' => 'refreshDomains',
        'confirmDomainUsage',
    ];

    public function getListeners(): array
    {
        return array_merge($this->listeners, $this->teamChannelListeners(['DnsRecordConfigurationFinished' => 'dnsRecordConfigurationFinished']));
    }

    protected function rules(): array
    {
        return [
            'newDomain' => ValidationPatterns::applicationDomainRules(),
            'editingDomain' => ValidationPatterns::applicationDomainRules(),
            'editingIndexing' => 'string|required|in:index,noindex',
            'editingRedirect' => 'string|required|in:both,www,non-www',
            'redirect' => 'string|required|in:both,www,non-www',
            'isForceHttpsEnabled' => 'boolean',
            'isPermanentRedirectEnabled' => 'boolean',
            'serviceRedirects' => 'array',
            'serviceRedirects.*' => 'string|in:both,www,non-www',
        ];
    }

    protected function messages(): array
    {
        return array_merge(ValidationPatterns::combinedMessages(), SetApplicationDomainRedirect::MESSAGES);
    }

    public function mount(): void
    {
        $this->authorize('view', $this->application);
        $this->loadDomainState();
    }

    public function refreshDomains(bool $parseCompose = true): void
    {
        $this->loadDomainState($parseCompose);
    }

    public function pollDnsChecks(): void
    {
        $this->authorize('view', $this->application);

        $checkingRows = collect($this->domainRows)
            ->where('dns_status', 'checking')
            ->values();

        // The poll only refreshes DNS results. Parsing the compose file here would
        // queue file sync jobs on every tick and starve the DNS check jobs.
        $this->refreshDomains(parseCompose: false);

        foreach ($checkingRows as $checkingRow) {
            $row = collect($this->domainRows)->first(fn (array $row): bool => $row['url'] === $checkingRow['url']
                && ($row['service'] ?? null) === ($checkingRow['service'] ?? null));

            if (! is_array($row) || $row['dns_status'] === 'checking') {
                continue;
            }

            $this->dispatchDnsCheckNotification($row['url'], $row['dns_status']);
        }
    }

    protected function dispatchDnsCheckNotification(string $url, string $status): void
    {
        [$type, $message] = DomainResult::dnsCheckNotification($url, $status);
        $this->dispatch($type, $message);
    }

    public function toggleNoindexDomain(string $domain, string|bool $indexing): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        SaveApplicationDomainSetting::indexing($domains, $domain, $indexing, $result);
        $this->finishDomainAction($domains, $result);
    }

    public function updateRedirect(string $redirect): void
    {
        $this->redirect = $redirect;
        $this->setRedirect();
    }

    public function updateForceHttps(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        SaveApplicationDomainSetting::run($domains, 'isForceHttpsEnabled', $this->isForceHttpsEnabled, $result);
        $this->finishDomainAction($domains, $result);
    }

    public function updatePermanentRedirect(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        SaveApplicationDomainSetting::run($domains, 'isPermanentRedirectEnabled', $this->isPermanentRedirectEnabled, $result);
        $this->finishDomainAction($domains, $result);
    }

    public function loadDomainState(bool $parseCompose = true): void
    {
        $domains = $this->domainState();
        $domains->refresh($parseCompose);
        $this->takeDomainState($domains);
    }

    /**
     * Livewire wire:model treats dots as nesting (serviceRedirects.api.test).
     * Encode them so compose service names like "api.test" stay flat string values.
     */
    public function serviceRedirectWireKey(string $serviceName): string
    {
        return ApplicationDomains::serviceRedirectWireKey($serviceName);
    }

    protected function wwwCounterpartUrl(string $url, bool $forRedirectPairing = false): ?string
    {
        return DomainUrls::wwwCounterpartUrl($url, $forRedirectPairing);
    }

    /**
     * Persist current domain row DNS results and drop statuses for removed domains.
     *
     * @param  array<int, string>  $startingCheckKeys
     */
    protected function persistDomainDnsStatuses(array $startingCheckKeys = []): void
    {
        $this->domainState()->persistDomainDnsStatuses($startingCheckKeys);
    }

    /**
     * Human-readable DNS target: real IP, with configured hostname when it differs.
     */
    public function dnsTargetLabel(): ?string
    {
        return DomainUrls::dnsTargetLabel($this->serverIp, $this->serverIpConfigured);
    }

    public function checkAllDns(): void
    {
        $this->checkDns(null);
    }

    public function checkDomainDns(int $index): void
    {
        $this->checkDns($index);
    }

    private function checkDns(?int $index): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        CheckApplicationDomainDns::run($domains, $index, $result);
        $this->finishDomainAction($domains, $result);
    }

    public function updatedNewDomainParts(): void
    {
        $this->newDomainPartsChanged = true;
    }

    public function resetAddDomainForm(): void
    {
        $this->newDomain = '';
        $this->newDomainParts = DomainUrlParts::empty();
        $this->newDomainPartsChanged = false;
        $this->resetErrorBag('newDomain');
    }

    public function confirmDomainUsage(): void
    {
        $this->forceSaveDomains = true;
        $this->showDomainConflictModal = false;

        if ($this->pendingAction === 'update') {
            $this->updateDomain();

            return;
        }

        if ($this->pendingAction === 'redirect') {
            if ($this->isCompose && filled($this->pendingRedirectService)) {
                $this->setServiceRedirect($this->pendingRedirectService);

                return;
            }

            $this->setRedirect();

            return;
        }

        $this->addDomain();
    }

    public function confirmUseUnknownPort(): void
    {
        $this->authorize('update', $this->application);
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

    /**
     * Clear pending conflict state when the modal is dismissed without confirmation.
     * confirmDomainUsage sets forceSaveDomains before closing the modal.
     */
    public function updatedShowDomainConflictModal(bool $value): void
    {
        if ($value || $this->forceSaveDomains) {
            return;
        }

        $this->authorize('update', $this->application);
        $wasRedirect = $this->pendingAction === 'redirect';
        $this->pendingAction = null;
        $this->pendingRedirectService = null;
        if ($wasRedirect) {
            $this->refreshDomains();
        }
    }

    public function addDomain(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        AddApplicationDomain::run($domains, $this->newDomain, $this->newDomainParts, $this->newDomainPartsChanged, $this->newDomainService, $result);
        $this->finishDomainAction($domains, $result, portAction: 'add');
        if ($result->data['saved'] ?? false) {
            $this->resetAddDomainForm();
        }
    }

    public function updatedEditingDomainParts(): void
    {
        $this->editingDomainPartsChanged = true;
    }

    public function startEdit(int $index): void
    {
        if (! isset($this->domainRows[$index]) || ($this->domainRows[$index]['is_suggested'] ?? false)) {
            return;
        }

        $this->editingIndex = $index;
        $this->editingDomain = $this->domainRows[$index]['url'];
        $this->editingDomainParts = DomainUrlParts::split($this->editingDomain);
        $canonical = DomainPortOverrides::withoutPort($this->editingDomain);
        $savedPort = ($this->application->domain_port_overrides ?? [])[$canonical] ?? null;
        if (filled($savedPort)) {
            $this->editingDomainParts['port'] = (string) $savedPort;
        }
        $this->editingDomainPartsChanged = false;
        $this->editingService = $this->domainRows[$index]['service'];
        $this->editingIndexing = $this->application->isDomainNoindexed($this->editingDomain) ? 'noindex' : 'index';
        $this->editingRedirect = $this->domainState()->serviceRedirectFor($this->editingService);
        $this->editingOriginalRedirect = $this->editingRedirect;
        $this->editingDomainWasRegenerated = false;
        $this->editingGeneratedHost = null;
        $this->editingInheritedPort = $this->domainRows[$index]['inherited_port'] ?? null;
        $this->resetErrorBag('editingDomain');
        $this->showEditDomainModal = true;
        $this->dispatch('open-edit-domain');
    }

    /**
     * Suggested www/non-www rows are not listed any more (the domain rows are configured domains only), so there is
     * no suggestion to add.
     */
    public function addSuggestedDomain(int $index): void
    {
        try {
            $this->authorize('update', $this->application);

            if ($this->labelsAreWritable) {
                $this->dispatch('error', 'Domains cannot be edited while container labels are writable.');
            }
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function cancelEdit(): void
    {
        $this->showEditDomainModal = false;
        $this->editingIndex = null;
        $this->editingDomain = '';
        $this->editingDomainParts = DomainUrlParts::empty();
        $this->editingDomainPartsChanged = false;
        $this->editingService = null;
        $this->editingIndexing = 'index';
        $this->editingRedirect = 'both';
        $this->editingOriginalRedirect = 'both';
        $this->editingDomainWasRegenerated = false;
        $this->editingGeneratedHost = null;
        $this->editingInheritedPort = null;
        $this->resetErrorBag('editingDomain');
        if ($this->pendingAction === 'update') {
            $this->pendingAction = null;
            $this->forceSaveDomains = false;
            $this->showDomainConflictModal = false;
        }
    }

    public function regenerateEditingDomain(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        RegenerateApplicationDomainHost::run($domains, $this->editingIndex, (string) ($this->editingDomainParts['host'] ?? ''), $result);
        $this->finishDomainAction($domains, $result);

        if (isset($result->data['generatedHost'])) {
            $this->editingGeneratedHost = $result->data['generatedHost'];
            $this->editingDomainParts['host'] = $result->data['host'];
            $this->editingDomainPartsChanged = true;
            $this->editingDomainWasRegenerated = true;
            $this->resetErrorBag('editingDomain');
        }
    }

    public function updateDomain(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        UpdateApplicationDomain::run($domains, $this->editingIndex, [
            'domain' => $this->editingDomain,
            'parts' => $this->editingDomainParts,
            'partsChanged' => $this->editingDomainPartsChanged,
            'service' => $this->editingService,
            'indexing' => $this->editingIndexing,
            'redirect' => $this->editingRedirect,
            'originalRedirect' => $this->editingOriginalRedirect,
            'wasRegenerated' => $this->editingDomainWasRegenerated,
            'generatedHost' => $this->editingGeneratedHost,
        ], $result);
        $this->finishDomainAction($domains, $result, portAction: 'update');
        if ($result->data['saved'] ?? false) {
            $this->cancelEdit();
        }
    }

    public function removeDomain(int $index, string $password = '', array $selectedActions = []): void
    {
        $wasEditing = $this->editingIndex === $index;
        $domains = $this->domainState();
        $result = new DomainResult;
        RemoveApplicationDomain::run($domains, $index, $selectedActions, $result);
        $this->finishDomainAction($domains, $result);
        if (($result->data['saved'] ?? false) && $wasEditing) {
            $this->cancelEdit();
        }
    }

    public function removeDomainByKey(string $domainKey, string $password = '', array $selectedActions = []): void
    {
        $index = $this->domainState()->rowIndexByKey($domainKey);
        if ($index === null) {
            return;
        }

        $this->removeDomain($index, $password, $selectedActions);
    }

    public function generateDomain(?string $serviceName = null): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        GenerateApplicationDomain::run($domains, $serviceName, $this->newDomainService, $result);
        $this->finishDomainAction($domains, $result);
        if ($result->data['saved'] ?? false) {
            $this->resetAddDomainForm();
        }
    }

    public function setRedirect(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        SetApplicationDomainRedirect::run($domains, $this->redirect, $result);
        $this->finishDomainAction($domains, $result);
    }

    public function updateServiceRedirect(string $serviceName, string $redirect): void
    {
        $this->serviceRedirects[$this->serviceRedirectWireKey($serviceName)] = $redirect;
        $this->setServiceRedirect($serviceName);
    }

    /**
     * @param  mixed  ...$modalArgs  Extra args from modal-confirmation (password, etc.)
     */
    public function setServiceRedirect(string $serviceName, mixed ...$modalArgs): void
    {
        // Drop any nested arrays left from broken wire:model paths (e.g. service names with dots).
        $normalized = collect($this->serviceRedirects)
            ->filter(fn ($value) => is_string($value) || is_numeric($value))
            ->map(fn ($value) => DomainUrls::normalizeRedirect(is_string($value) ? $value : (string) $value))
            ->all();

        $domains = $this->domainState();
        $result = new DomainResult;
        $value = $normalized[$this->serviceRedirectWireKey(trim($serviceName, " \t\n\r\0\x0B'\""))] ?? null;
        SetApplicationDomainRedirect::forService($domains, $serviceName, $value, $result);
        if (isset($result->data['serviceRedirect'])) {
            $this->serviceRedirects = $normalized;
        }
        $this->finishDomainAction($domains, $result);
    }

    protected function domainDnsTarget(): DomainDnsTarget
    {
        return $this->domainState();
    }

    /**
     * The domain state of this component for the domain actions.
     */
    private function domainState(): ApplicationDomains
    {
        $domains = new ApplicationDomains($this->application);
        $domains->isCompose = $this->isCompose;
        $domains->labelsAreWritable = $this->labelsAreWritable;
        $domains->composeServices = $this->composeServices;
        $domains->redirect = $this->redirect;
        $domains->serviceRedirects = $this->serviceRedirects;
        $domains->dnsValidationEnabled = $this->dnsValidationEnabled;
        $domains->serverIp = $this->serverIp;
        $domains->serverIpConfigured = $this->serverIpConfigured;
        $domains->domainRows = $this->domainRows;
        $domains->forceSaveDomains = $this->forceSaveDomains;
        $domains->forceUseUnknownPort = $this->forceUseUnknownPort;

        return $domains;
    }

    /**
     * Takes the state that loadDomainState() loaded. A pending redirect keeps the direction that the user picked
     * until it is saved, and the edited row keeps its position.
     */
    private function takeDomainState(ApplicationDomains $domains): void
    {
        $editingRow = $this->editingIndex !== null ? ($this->domainRows[$this->editingIndex] ?? null) : null;
        $pendingRedirect = $this->pendingRedirectService !== null
            ? ($this->serviceRedirects[$this->serviceRedirectWireKey($this->pendingRedirectService)] ?? null)
            : null;

        $this->isCompose = $domains->isCompose;
        $this->labelsAreWritable = $domains->labelsAreWritable;
        if ($this->pendingAction !== 'redirect' || $this->isCompose) {
            $this->redirect = $domains->redirect;
        }
        $this->isForceHttpsEnabled = $this->application->isForceHttpsEnabled();
        $this->isPermanentRedirectEnabled = $this->application->isPermanentRedirectEnabled();
        $this->dnsValidationEnabled = $domains->dnsValidationEnabled;
        $this->serverIpConfigured = $domains->serverIpConfigured;
        $this->serverIp = $domains->serverIp;
        $this->composeServices = $domains->composeServices;
        $this->serviceRedirects = $domains->serviceRedirects;
        if ($this->pendingAction === 'redirect' && $this->pendingRedirectService !== null) {
            $key = $this->serviceRedirectWireKey($this->pendingRedirectService);
            if (array_key_exists($key, $this->serviceRedirects)) {
                $this->serviceRedirects[$key] = DomainUrls::normalizeRedirect($pendingRedirect);
            }
        }
        if ($this->isCompose && $this->newDomainService === null && count($this->composeServices) > 0) {
            $this->newDomainService = $this->composeServices[0];
        }
        $this->domainRows = $domains->domainRows;

        if ($editingRow !== null) {
            $index = collect($this->domainRows)->search(fn (array $row): bool => $row['url'] === $editingRow['url']
                && ($row['service'] ?? null) === ($editingRow['service'] ?? null));
            $this->editingIndex = $index === false ? null : (int) $index;
        }
    }

    protected function finishDomainAction(DomainDnsTarget $target, DomainResult $result, ?string $portAction = null): void
    {
        /** @var ApplicationDomains $target */
        $this->forceSaveDomains = $target->forceSaveDomains;
        $this->forceUseUnknownPort = $target->forceUseUnknownPort;

        if (array_key_exists('newDomain', $result->data)) {
            $this->newDomain = $result->data['newDomain'];
        }
        if (array_key_exists('editingDomain', $result->data)) {
            $this->editingDomain = $result->data['editingDomain'];
        }
        if (isset($result->data['serviceRedirect'])) {
            [$key, $redirect] = $result->data['serviceRedirect'];
            $this->serviceRedirects[$key] = $redirect;
        }
        if (array_key_exists('pendingRedirectService', $result->data)) {
            $this->pendingRedirectService = $result->data['pendingRedirectService'];
        }
        if ($result->pendingChanged) {
            $this->pendingAction = $result->pendingAction;
            $this->pendingRedirectService = $result->pendingRedirectTarget === null ? null : (string) $result->pendingRedirectTarget;
        }

        if ($target->refreshed) {
            $this->takeDomainState($target);
        } else {
            $this->domainRows = $target->domainRows;
        }

        foreach ($result->validatedFields as $field) {
            $this->resetErrorBag($field);
        }
        foreach ($result->fieldErrors as $field => $message) {
            $this->addError($field, $message);
        }
        if ($result->conflicts !== null) {
            $this->domainConflicts = $result->conflicts;
            $this->showDomainConflictModal = true;
        }
        if ($result->unrecognizedPort !== null) {
            $this->unrecognizedPort = $result->unrecognizedPort;
            $this->pendingPortAction = $portAction;
            $this->showPortWarningModal = true;
        }
        $this->applyDnsProviderResult($result);
        $result->replay($this);
    }

    public function render()
    {
        return view('livewire.project.application.domains');
    }
}
