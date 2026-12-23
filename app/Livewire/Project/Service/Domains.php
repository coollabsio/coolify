<?php

namespace App\Livewire\Project\Service;

use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\DomainUrls;
use App\Actions\Domains\Service\AddServiceDomain;
use App\Actions\Domains\Service\CheckServiceDomainDns;
use App\Actions\Domains\Service\GenerateServiceDomain;
use App\Actions\Domains\Service\RemoveServiceDomain;
use App\Actions\Domains\Service\SaveServiceDomainSetting;
use App\Actions\Domains\Service\SetServiceDomainRedirect;
use App\Actions\Domains\Service\UpdateServiceDomain;
use App\Actions\Domains\ServiceDomains;
use App\Livewire\Concerns\InteractsWithCloudflareDomainConnect;
use App\Livewire\Concerns\InteractsWithDnsProviders;
use App\Models\Service;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

/**
 * The Domains page of a service. The domain logic is in app/Actions/Domains (ServiceDomains and the actions in
 * Service/ and Dns/), which the Svelte section (Web\Resource\Sections\ServiceDomainsSection) uses too. This
 * component keeps the page state (forms, dialogs, the pending save after a confirmation).
 */
class Domains extends Component
{
    use AuthorizesRequests;
    use InteractsWithCloudflareDomainConnect;
    use InteractsWithDnsProviders;
    use ListensToTeamChannel;

    public Service $service;

    /** @var array<int, array{id: int, name: string, image: ?string, required_port: ?int, endpoints: list<array{value: string, label: string}>}> */
    public array $serviceApps = [];

    /**
     * Per service-application www/non-www redirect direction.
     *
     * @var array<int|string, string>
     */
    public array $serviceRedirects = [];

    /** @var array<int|string, bool> */
    public array $forceHttpsRedirects = [];

    /** @var array<int|string, bool> */
    public array $permanentRedirects = [];

    /** Service application id when a pending domain conflict belongs to setServiceRedirect. */
    public ?int $pendingRedirectServiceApplicationId = null;

    /** @var array<int, array<string, mixed>> */
    #[Locked]
    public array $domainRows = [];

    public ?int $newServiceApplicationId = null;

    public ?string $newEndpoint = null;

    public ?string $editingEndpoint = null;

    public string $newDomain = '';

    public array $newDomainParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public bool $newDomainPartsChanged = false;

    public ?int $editingIndex = null;

    public string $editingDomain = '';

    public array $editingDomainParts = ['scheme' => 'https', 'host' => '', 'port' => '', 'path' => ''];

    public bool $editingDomainPartsChanged = false;

    public ?int $editingServiceApplicationId = null;

    public string $editingIndexing = 'index';

    public string $editingRedirect = 'both';

    public string $editingOriginalRedirect = 'both';

    public bool $editingDomainWasRegenerated = false;

    public ?string $editingGeneratedHost = null;

    public bool $showEditDomainModal = false;

    public bool $forceSaveDomains = false;

    public ?int $forceAddSuggestedIndex = null;

    public array $domainConflicts = [];

    public bool $showDomainConflictModal = false;

    public bool $showPortWarningModal = false;

    public bool $forceRemovePort = false;

    public ?int $requiredPort = null;

    public ?int $requestedPort = null;

    public bool $isCheckingDns = false;

    #[Locked]
    public bool $dnsValidationEnabled = true;

    #[Locked]
    public ?string $serverIp = null;

    #[Locked]
    public ?string $serverIpConfigured = null;

    /** Pending save payload after conflict/port confirmation */
    public ?string $pendingAction = null;

    protected $listeners = [
        'refresh' => 'refreshDomains',
        'refreshServices' => 'refreshDomains',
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
            'newServiceApplicationId' => 'nullable|integer',
            'serviceRedirects' => 'array',
            'serviceRedirects.*' => 'string|in:both,www,non-www',
            'forceHttpsRedirects' => 'array',
            'forceHttpsRedirects.*' => 'boolean',
            'permanentRedirects' => 'array',
            'permanentRedirects.*' => 'boolean',
        ];
    }

    public function mount(): void
    {
        $this->authorize('view', $this->service);
        $this->loadDomainState();
    }

    public function refreshDomains(): void
    {
        $domains = $this->domainState();
        $domains->refresh();
        $this->takeDomainState($domains);
    }

    public function pollDnsChecks(): void
    {
        $this->authorize('view', $this->service);

        $checkingRows = collect($this->domainRows)
            ->where('dns_status', 'checking')
            ->values();

        $this->refreshDomains();

        foreach ($checkingRows as $checkingRow) {
            $row = collect($this->domainRows)->first(fn (array $row): bool => $row['url'] === $checkingRow['url']
                && (int) $row['service_application_id'] === (int) $checkingRow['service_application_id']);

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

    public function toggleNoindexDomain(int $serviceApplicationId, string $domain, string|bool $indexing): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        SaveServiceDomainSetting::indexing($domains, $serviceApplicationId, $domain, $indexing, $result);
        $this->finishDomainAction($domains, $result);
    }

    public function updateForceHttps(int $serviceApplicationId, bool $enabled): void
    {
        $this->saveSetting('forceHttpsRedirects', $serviceApplicationId, $enabled);
    }

    public function updatePermanentRedirect(int $serviceApplicationId, bool $enabled): void
    {
        $this->saveSetting('permanentRedirects', $serviceApplicationId, $enabled);
    }

    /**
     * @param  'forceHttpsRedirects'|'permanentRedirects'  $setting
     */
    private function saveSetting(string $setting, int $serviceApplicationId, bool $enabled): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        SaveServiceDomainSetting::run($domains, $setting, $serviceApplicationId, $enabled, $result);
        $this->{$setting}[$serviceApplicationId] = $enabled;
        $this->finishDomainAction($domains, $result);
    }

    public function loadDomainState(): void
    {
        $domains = $this->domainState();
        $domains->loadState();
        $this->takeDomainState($domains);
    }

    public function updatedServiceRedirects(string $redirect, int|string $serviceApplicationId): void
    {
        $this->updateServiceRedirect((int) $serviceApplicationId, $redirect);
    }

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
        CheckServiceDomainDns::run($domains, $index, $result);
        $this->finishDomainAction($domains, $result);
    }

    /**
     * @param  array<int, string>  $startingCheckKeys
     */
    protected function persistDomainDnsStatuses(array $startingCheckKeys = []): void
    {
        $this->domainState()->persistDomainDnsStatuses($startingCheckKeys);
    }

    public function updatedNewServiceApplicationId(): void
    {
        $this->newEndpoint = $this->domainState()->defaultEndpointKey($this->newServiceApplicationId);
    }

    public function updatedNewDomainParts(): void
    {
        $this->newDomainPartsChanged = true;
    }

    public function updatedEditingDomainParts(): void
    {
        $this->editingDomainPartsChanged = true;
    }

    public function confirmDomainUsage(): void
    {
        $this->forceSaveDomains = true;
        $this->showDomainConflictModal = false;

        if ($this->pendingAction === 'update') {
            $this->updateDomain();

            return;
        }

        if ($this->pendingAction === 'redirect' && $this->pendingRedirectServiceApplicationId) {
            $this->setServiceRedirect((int) $this->pendingRedirectServiceApplicationId);

            return;
        }

        $this->addDomain();
    }

    public function updateServiceRedirect(int $serviceApplicationId, string $redirect): void
    {
        $this->serviceRedirects[$serviceApplicationId] = $redirect;
        $this->setServiceRedirect($serviceApplicationId);
    }

    /**
     * @param  mixed  ...$modalArgs  Extra args from modal-confirmation (password, etc.)
     */
    public function setServiceRedirect(int $serviceApplicationId, mixed ...$modalArgs): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        SetServiceDomainRedirect::run($domains, $serviceApplicationId, $this->serviceRedirects[$serviceApplicationId] ?? null, $result);
        $this->finishDomainAction($domains, $result);
    }

    public function confirmRemovePort(): void
    {
        $this->forceRemovePort = true;
        $this->showPortWarningModal = false;

        if ($this->pendingAction === 'update') {
            $this->updateDomain();

            return;
        }

        if ($this->pendingAction === 'redirect' && $this->pendingRedirectServiceApplicationId) {
            $this->setServiceRedirect($this->pendingRedirectServiceApplicationId);

            return;
        }

        $this->addDomain();
    }

    public function cancelRemovePort(): void
    {
        $this->authorize('update', $this->service);

        if ($this->pendingAction === 'redirect' && $this->pendingRedirectServiceApplicationId) {
            $app = $this->domainState()->findServiceApp($this->pendingRedirectServiceApplicationId);
            $this->serviceRedirects[$this->pendingRedirectServiceApplicationId] = DomainUrls::normalizeRedirect($app?->redirect);
        }
        $this->pendingRedirectServiceApplicationId = null;
        $this->showPortWarningModal = false;
        $this->forceSaveDomains = false;
        $this->forceRemovePort = false;
        $this->pendingAction = null;
    }

    public function addDomain(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        AddServiceDomain::run($domains, $this->newDomain, $this->newDomainParts, $this->newDomainPartsChanged, $this->newServiceApplicationId, $result, $this->newEndpoint);
        if ($result->data['saved'] ?? false) {
            $this->newDomainParts = DomainUrlParts::empty();
            $this->newDomainPartsChanged = false;
            $this->newEndpoint = null;
            $result->data['newDomain'] = '';
        }
        $this->finishDomainAction($domains, $result);
    }

    public function startEdit(int $index): void
    {
        if (! isset($this->domainRows[$index]) || ($this->domainRows[$index]['is_suggested'] ?? false)) {
            return;
        }

        $this->editingIndex = $index;
        $this->editingDomain = $this->domainRows[$index]['url'];
        $this->editingDomainParts = DomainUrlParts::split($this->editingDomain);
        $internalPort = $this->domainRows[$index]['internal_port'] ?? null;
        if (filled($internalPort)) {
            $this->editingDomainParts['port'] = (string) $internalPort;
        }
        $this->editingDomainPartsChanged = false;
        $this->editingServiceApplicationId = (int) $this->domainRows[$index]['service_application_id'];
        $this->editingEndpoint = $this->domainRows[$index]['endpoint_key'] ?? null;
        $domains = $this->domainState();
        $app = $domains->findServiceApp($this->editingServiceApplicationId);
        $this->editingIndexing = $app?->isDomainNoindexed($this->editingDomain) ? 'noindex' : 'index';
        $this->editingRedirect = $domains->serviceRedirectFor($this->editingServiceApplicationId);
        $this->editingOriginalRedirect = $this->editingRedirect;
        $this->editingDomainWasRegenerated = false;
        $this->editingGeneratedHost = null;
        $this->resetErrorBag('editingDomain');
        $this->showEditDomainModal = true;
        $this->dispatch('open-edit-domain');
    }

    public function cancelEdit(): void
    {
        $this->showEditDomainModal = false;
        $this->editingIndex = null;
        $this->editingDomain = '';
        $this->editingDomainParts = DomainUrlParts::empty();
        $this->editingDomainPartsChanged = false;
        $this->editingServiceApplicationId = null;
        $this->editingEndpoint = null;
        $this->editingIndexing = 'index';
        $this->editingRedirect = 'both';
        $this->editingOriginalRedirect = 'both';
        $this->editingDomainWasRegenerated = false;
        $this->editingGeneratedHost = null;
        $this->resetErrorBag('editingDomain');
    }

    public function updateDomain(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        UpdateServiceDomain::run($domains, $this->editingIndex, [
            'domain' => $this->editingDomain,
            'parts' => $this->editingDomainParts,
            'partsChanged' => $this->editingDomainPartsChanged,
            'serviceApplicationId' => $this->editingServiceApplicationId,
            'indexing' => $this->editingIndexing,
            'redirect' => $this->editingRedirect,
            'originalRedirect' => $this->editingOriginalRedirect,
            'wasRegenerated' => $this->editingDomainWasRegenerated,
            'generatedHost' => $this->editingGeneratedHost,
            'endpoint' => $this->editingEndpoint,
        ], $result);
        if ($result->data['saved'] ?? false) {
            unset($result->data['editingDomain']);
            $this->cancelEdit();
        }
        $this->finishDomainAction($domains, $result);
    }

    public function removeDomain(int $index, string $password = '', array $selectedActions = []): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        RemoveServiceDomain::run($domains, $index, $selectedActions, $result);
        $this->finishDomainAction($domains, $result);
    }

    public function removeDomainByKey(string $domainKey, string $password = '', array $selectedActions = []): void
    {
        $index = $this->domainState()->rowIndexByKey($domainKey);
        if ($index === null) {
            return;
        }

        $this->removeDomain($index, $password, $selectedActions);
    }

    /**
     * Suggested www/non-www rows are not listed any more (the domain rows are configured domains only), so there is
     * no suggestion to add.
     */
    public function addSuggestedDomain(int $index): void
    {
        try {
            $this->authorize('update', $this->service);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function generateDomain(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        GenerateServiceDomain::run($domains, $this->newServiceApplicationId, $result);
        $this->finishDomainAction($domains, $result);

        if (isset($result->data['domain'])) {
            $this->newDomain = $result->data['domain'];
            $this->newDomainParts = DomainUrlParts::split($result->data['domain']);
            $this->newDomainPartsChanged = true;
        }
    }

    public function regenerateEditingDomain(): void
    {
        $domains = $this->domainState();
        $result = new DomainResult;
        GenerateServiceDomain::host($domains, $this->editingIndex, (string) ($this->editingDomainParts['host'] ?? ''), $result);

        if (isset($result->data['generatedHost'])) {
            $this->editingGeneratedHost = $result->data['generatedHost'];
            $this->editingDomainParts['host'] = $result->data['host'];
            $this->editingDomainPartsChanged = true;
            $this->editingDomainWasRegenerated = true;
        }
    }

    protected function wwwCounterpartUrl(string $url, bool $forRedirectPairing = false): ?string
    {
        return DomainUrls::wwwCounterpartUrl($url, $forRedirectPairing);
    }

    protected function domainDnsTarget(): DomainDnsTarget
    {
        return $this->domainState();
    }

    /**
     * The domain state of this component for the domain actions.
     */
    private function domainState(): ServiceDomains
    {
        $domains = new ServiceDomains($this->service);
        $domains->serviceApps = $this->serviceApps;
        $domains->serviceRedirects = $this->serviceRedirects;
        $domains->forceHttpsRedirects = $this->forceHttpsRedirects;
        $domains->permanentRedirects = $this->permanentRedirects;
        $domains->dnsValidationEnabled = $this->dnsValidationEnabled;
        $domains->serverIp = $this->serverIp;
        $domains->serverIpConfigured = $this->serverIpConfigured;
        $domains->domainRows = $this->domainRows;
        $domains->forceSaveDomains = $this->forceSaveDomains;
        $domains->forceRemovePort = $this->forceRemovePort;

        return $domains;
    }

    /**
     * Takes the state that the service loaded. A pending redirect keeps the direction that the user picked until it
     * is saved, and the edited row keeps its position.
     */
    private function takeDomainState(ServiceDomains $domains): void
    {
        $editingRow = $this->editingIndex !== null ? ($this->domainRows[$this->editingIndex] ?? null) : null;
        $pendingRedirect = $this->serviceRedirects[$this->pendingRedirectServiceApplicationId] ?? null;

        $this->dnsValidationEnabled = $domains->dnsValidationEnabled;
        $this->serverIpConfigured = $domains->serverIpConfigured;
        $this->serverIp = $domains->serverIp;
        $this->forceHttpsRedirects = $domains->forceHttpsRedirects;
        $this->permanentRedirects = $domains->permanentRedirects;
        $this->serviceApps = $domains->serviceApps;
        $this->serviceRedirects = $domains->serviceRedirects;
        if ($this->pendingAction === 'redirect' && array_key_exists((int) $this->pendingRedirectServiceApplicationId, $this->serviceRedirects)) {
            $this->serviceRedirects[(int) $this->pendingRedirectServiceApplicationId] = DomainUrls::normalizeRedirect($pendingRedirect);
        }
        if ($this->newServiceApplicationId === null && count($this->serviceApps) > 0) {
            $this->newServiceApplicationId = $this->serviceApps[0]['id'];
        }
        $this->newEndpoint ??= $domains->defaultEndpointKey($this->newServiceApplicationId);
        $this->domainRows = $domains->domainRows;

        if ($editingRow !== null) {
            $index = collect($this->domainRows)->search(fn (array $row): bool => $row['url'] === $editingRow['url']
                && (int) $row['service_application_id'] === (int) $editingRow['service_application_id']);
            $this->editingIndex = $index === false ? null : (int) $index;
        }
    }

    protected function finishDomainAction(DomainDnsTarget $target, DomainResult $result): void
    {
        /** @var ServiceDomains $target */
        $this->forceSaveDomains = $target->forceSaveDomains;
        $this->forceRemovePort = $target->forceRemovePort;

        if (array_key_exists('newDomain', $result->data)) {
            $this->newDomain = $result->data['newDomain'];
        }
        if (array_key_exists('editingDomain', $result->data)) {
            $this->editingDomain = $result->data['editingDomain'];
        }
        if (isset($result->data['serviceRedirect'])) {
            [$id, $redirect] = $result->data['serviceRedirect'];
            $this->serviceRedirects[$id] = $redirect;
        }
        if (array_key_exists('pendingRedirectServiceApplicationId', $result->data)) {
            $this->pendingRedirectServiceApplicationId = $result->data['pendingRedirectServiceApplicationId'];
        }
        if ($result->pendingChanged) {
            $this->pendingAction = $result->pendingAction;
            $this->pendingRedirectServiceApplicationId = $result->pendingRedirectTarget === null ? null : (int) $result->pendingRedirectTarget;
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
        if ($result->portRequirement !== null) {
            $this->requiredPort = $result->portRequirement['required'];
            $this->requestedPort = $result->portRequirement['requested'];
            $this->showPortWarningModal = true;
        }
        $this->applyDnsProviderResult($result);
        $result->replay($this);
    }

    public function render()
    {
        return view('livewire.project.service.domains');
    }
}
