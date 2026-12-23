<?php

namespace App\Livewire\Concerns;

use App\Actions\Domains\Dns\DomainConnect;
use App\Actions\Domains\Dns\DomainHostnames;
use App\Actions\Domains\DomainResult;
use App\Support\DnsRecordHints;
use Illuminate\Support\Js;

/**
 * Cloudflare Domain Connect and the DNS entries dialog of the Domains components (the logic is in
 * app/Actions/Domains/Dns). Needs InteractsWithDnsProviders.
 */
trait InteractsWithCloudflareDomainConnect
{
    public bool $showCloudflareAutoconfigureModal = false;

    public bool $showDnsRecordsModal = false;

    public function domainConnectAvailable(): bool
    {
        return DomainConnect::available();
    }

    public function openCloudflareAutoconfigureModal(): void
    {
        $result = new DomainResult;
        if (DomainConnect::run($this->domainDnsTarget(), $result, $this->domainFormInputs())) {
            $this->showCloudflareAutoconfigureModal = true;
        }
        $result->replay($this);
    }

    public function closeCloudflareAutoconfigureModal(): void
    {
        $this->showCloudflareAutoconfigureModal = false;
    }

    public function applyCloudflareAutoconfigure(): void
    {
        $result = new DomainResult;
        if (! DomainConnect::apply($this->domainDnsTarget(), $result, $this->domainFormInputs())) {
            $this->showCloudflareAutoconfigureModal = false;
        }
        $result->replay($this);

        if ($result->openUrls !== []) {
            $this->js(collect($result->openUrls)
                ->map(fn (string $url) => 'window.open('.Js::from($url).', "_blank", "noopener,noreferrer");')
                ->implode("\n"));
        }
    }

    public function openDnsRecordsModal(): void
    {
        $this->authorize('update', $this->domainDnsTarget()->dnsResource());
        $this->showDnsRecordsModal = true;
    }

    public function closeDnsRecordsModal(): void
    {
        $this->showDnsRecordsModal = false;
    }

    public function recheckDnsRecordsInModal(): void
    {
        $this->authorize('update', $this->domainDnsTarget()->dnsResource());
        $this->checkAllDns();
    }

    /**
     * DNS records for hosts that still need attention (not already resolving correctly).
     *
     * @return array<int, array{type: string, name: string, value: string}>
     */
    public function dnsRecordHints(): array
    {
        return DomainHostnames::recordHints($this->domainDnsTarget(), $this->domainFormInputs());
    }

    public function dnsRecordsCopyText(): string
    {
        return DnsRecordHints::toCopyText($this->dnsRecordHints());
    }

    /**
     * Unique hostnames from domain rows and the domain forms.
     *
     * @param  bool  $onlyNeedingDns  When true, skip hosts whose DNS status is already ok.
     * @return array<int, string>
     */
    protected function allDomainHostnames(bool $onlyNeedingDns = false): array
    {
        return DomainHostnames::all($this->domainDnsTarget(), $onlyNeedingDns, $this->domainFormInputs());
    }

    protected function publicServerIpForDomainConnect(): ?string
    {
        return DomainConnect::publicIp($this->domainDnsTarget());
    }

    /**
     * The domains typed into the add form and the open edit dialog, which the DNS dialogs include.
     *
     * @return array<int, string>
     */
    protected function domainFormInputs(): array
    {
        $inputs = [];
        if (filled($this->newDomain ?? null)) {
            $inputs[] = (string) $this->newDomain;
        }
        if (filled($this->editingDomain ?? null) && ($this->showEditDomainModal ?? false)) {
            $inputs[] = (string) $this->editingDomain;
        }

        return $inputs;
    }
}
