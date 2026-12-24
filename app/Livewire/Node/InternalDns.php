<?php

namespace App\Livewire\Node;

use App\Models\Node;
use App\Support\NodeDnsRecords;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Component;

class InternalDns extends Component
{
    use AuthorizesRequests;

    public Node $node;

    /** @var array<int, array<string, mixed>> */
    public array $endpoints = [];

    /** @var array<string, string> */
    public array $nodeNamesByAddress = [];

    public ?string $loadError = null;

    public function mount(string $node_uuid): void
    {
        abort_unless(nodesEnabled(), 404);
        $this->node = Node::query()
            ->where('uuid', $node_uuid)
            ->where('team_id', currentTeam()->id)
            ->firstOrFail();
        $this->authorize('view', $this->node);
        $this->node->load('cluster.nodes');
        $this->nodeNamesByAddress = NodeDnsRecords::nodeNamesByAddress($this->node);
        $this->loadEndpoints();
    }

    public function refreshEndpoints(): void
    {
        $this->authorize('view', $this->node);
        $this->loadEndpoints();
        if ($this->loadError !== null) {
            $this->dispatch('error', $this->loadError);

            return;
        }
        $this->dispatch('success', 'Internal DNS records refreshed.');
    }

    public function render(): View
    {
        return view('livewire.node.internal-dns');
    }

    private function loadEndpoints(): void
    {
        ['endpoints' => $this->endpoints, 'loadError' => $this->loadError] = NodeDnsRecords::read($this->node);
    }
}
