<?php

namespace App\Livewire\Concerns;

use App\Actions\Domains\Dns\ApplyDnsRecordConfigurationFinished;
use App\Actions\Domains\Dns\CreateManagedDnsRecord;
use App\Actions\Domains\Dns\LoadDnsProviderProposals;
use App\Actions\Domains\Dns\ReplaceManagedDnsRecord;
use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use Livewire\Attributes\Locked;

/**
 * The connected DNS providers of the Domains components (the logic is in app/Actions/Domains/Dns).
 */
trait InteractsWithDnsProviders
{
    public bool $showDnsProviderModal = false;

    #[Locked]
    public array $dnsProviderProposals = [];

    #[Locked]
    public array $dnsProviderConflicts = [];

    public bool $deleteManagedDns = true;

    public function openDnsProviderModal(): void
    {
        $target = $this->domainDnsTarget();
        $this->authorize('update', $target->dnsResource());
        $this->dnsProviderProposals = LoadDnsProviderProposals::run($target);
        if ($this->dnsProviderProposals === []) {
            $this->dispatch('error', 'No connected DNS provider can manage the configured domains.');

            return;
        }
        $this->showDnsProviderModal = true;
    }

    public function closeDnsProviderModal(): void
    {
        $this->showDnsProviderModal = false;
    }

    public function createManagedDnsRecord(string $hostname, int $zoneId, ?string $content = null): void
    {
        $target = $this->domainDnsTarget();
        $result = new DomainResult;
        CreateManagedDnsRecord::run($target, $hostname, $zoneId, $content, $result);
        $this->finishDomainAction($target, $result);
    }

    public function openManualDnsRecords(): void
    {
        $target = $this->domainDnsTarget();
        $this->authorize('update', $target->dnsResource());
        $this->dnsProviderProposals = LoadDnsProviderProposals::run($target);
        $this->dispatch('open-dns-records-modal');
    }

    public function replaceManagedDnsRecord(string $hostname, int $zoneId, string $password = ''): void
    {
        $target = $this->domainDnsTarget();
        $result = new DomainResult;
        ReplaceManagedDnsRecord::run($target, $hostname, $zoneId, $this->dnsProviderConflicts[strtolower($hostname).'|'.$zoneId] ?? null, $result);
        $this->finishDomainAction($target, $result);
    }

    /**
     * The payload comes from the browser; members without update access also receive it and are ignored.
     */
    public function dnsRecordConfigurationFinished(array $event): void
    {
        $target = $this->domainDnsTarget();
        if (! auth()->user()?->can('update', $target->dnsResource())) {
            return;
        }

        $result = new DomainResult;
        ApplyDnsRecordConfigurationFinished::run($target, $event, $result);
        $this->finishDomainAction($target, $result);
    }

    /**
     * Applies the DNS provider part of a domain action result: proposals, the dialog, and conflicts.
     */
    protected function applyDnsProviderResult(DomainResult $result): void
    {
        if ($result->dnsProviderProposals !== null) {
            $this->dnsProviderProposals = $result->dnsProviderProposals;
        }
        if ($result->showDnsProviderModal !== null) {
            $this->showDnsProviderModal = $result->showDnsProviderModal;
        }
        foreach ($result->dnsConflicts as $key => $conflict) {
            $this->dnsProviderConflicts[$key] = $conflict;
        }
        foreach ($result->resolvedDnsConflicts as $key) {
            unset($this->dnsProviderConflicts[$key]);
        }
    }

    /** The domain state of the component, for the domain actions. */
    abstract protected function domainDnsTarget(): DomainDnsTarget;

    /** Takes the state that a domain action changed back into the component and sends the result. */
    abstract protected function finishDomainAction(DomainDnsTarget $target, DomainResult $result): void;
}
