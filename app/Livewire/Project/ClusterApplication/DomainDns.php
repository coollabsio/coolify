<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Models\NodeWorkload;
use App\Support\ClusterDomainDns;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\On;
use Livewire\Component;

/**
 * The managed DNS records of the domains of a cluster application (decision 0019), on its Domains page:
 * the DNS status, the zone, the records, and their owner for each hostname. Zones, tokens, and records come from the
 * workload's team.
 */
class DomainDns extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        $this->workload = $workload;
    }

    #[On('clusterDomainsChanged')]
    public function refreshDomains(): void
    {
        $this->workload->refresh();
    }

    /** Creates the missing records of one hostname in one of the zones that manage it. */
    public function createRecords(string $hostname, int $zoneId): void
    {
        $this->authorize('update', $this->workload);
        $result = ClusterDomainDns::createRecords($this->workload, $hostname, $zoneId);
        $this->dispatch($result['type'], $result['message']);
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.domain-dns', ClusterDomainDns::data($this->workload));
    }
}
