<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\UpdateNodeWorkloadProxyOptions;
use App\Models\NodeWorkload;
use App\Support\ClusterProxyOptions;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

/**
 * The proxy options of the domains of a cluster application or stack service (decision 0031), on
 * its Domains page: basic auth, an IP allow list, request and response headers, compression, and
 * the path strip. ClusterProxyOptions saves them.
 */
class ProxyOptions extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public bool $basicAuthEnabled = false;

    public string $basicAuthUsername = '';

    public string $basicAuthPassword = '';

    public string $allowedIps = '';

    public string $requestHeaders = '';

    public string $responseHeaders = '';

    public bool $gzipEnabled = true;

    public bool $stripPrefixEnabled = true;

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        $this->workload = $workload;
        $this->loadOptions();
    }

    public function save(): void
    {
        $this->authorize('update', $this->workload);
        $this->resetErrorBag();
        // Livewire shows the messages of a ValidationException under the fields.
        $this->workload = ClusterProxyOptions::save($this->workload, [
            'basicAuthEnabled' => $this->basicAuthEnabled,
            'basicAuthUsername' => $this->basicAuthUsername,
            'basicAuthPassword' => $this->basicAuthPassword,
            'allowedIps' => $this->allowedIps,
            'requestHeaders' => $this->requestHeaders,
            'responseHeaders' => $this->responseHeaders,
            'gzipEnabled' => $this->gzipEnabled,
            'stripPrefixEnabled' => $this->stripPrefixEnabled,
        ], auth()->user());
        $this->loadOptions();
        $this->dispatch('success', ClusterProxyOptions::SAVED);
    }

    public function generatePassword(): void
    {
        $this->authorize('update', $this->workload);
        $this->basicAuthPassword = UpdateNodeWorkloadProxyOptions::generatePassword();
    }

    private function loadOptions(): void
    {
        $this->fill(ClusterProxyOptions::form($this->workload, auth()->user()));
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.proxy-options', [
            'supported' => ClusterProxyOptions::supported($this->workload),
        ]);
    }
}
