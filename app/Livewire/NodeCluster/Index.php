<?php

namespace App\Livewire\NodeCluster;

use App\Actions\Node\CreateNodeCluster;
use App\Actions\Node\LoadClusterGroups;
use App\Models\NodeCluster;
use DomainException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Component;

/**
 * Cluster groups on the Servers page: one group per cluster with its servers (Node models),
 * servers without a cluster, and cluster creation.
 */
class Index extends Component
{
    use AuthorizesRequests;

    public string $name = '';

    public string $description = '';

    public string $cidr = '';

    public function mount(): void
    {
        // Existing Nodes stay manageable while Nodes are off, so that owners can stop and delete them.
        abort_unless(nodesInUse(), 404);
        $this->authorize('viewAny', NodeCluster::class);
    }

    public function createCluster(): void
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorize('create', NodeCluster::class);
        $team = auth()->user()->currentTeam();
        $this->validate(CreateNodeCluster::rules($team));
        try {
            CreateNodeCluster::run($team, auth()->user(), $this->name, blank($this->description) ? null : $this->description, blank($this->cidr) ? null : $this->cidr);
        } catch (DomainException $exception) {
            $this->addError('cidr', $exception->getMessage());

            return;
        }
        $this->reset('name', 'description', 'cidr');
        $this->dispatch('closeModal');
        $this->dispatch('close-modal');
        $this->dispatch('success', 'Cluster created.');
    }

    public function render(): View
    {
        return view('livewire.node-cluster.index', LoadClusterGroups::run(currentTeam()->id));
    }
}
