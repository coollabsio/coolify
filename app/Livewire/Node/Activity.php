<?php

namespace App\Livewire\Node;

use App\Models\Node;
use App\Support\NodeActivityList;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Activity extends Component
{
    use AuthorizesRequests;

    public Node $node;

    #[Locked]
    public int $page = 1;

    /** @var list<string> */
    #[Locked]
    public array $statusFilters = [];

    /** @var list<string> */
    #[Locked]
    public array $applicationFilters = [];

    public function mount(string $node_uuid): void
    {
        abort_unless(nodesEnabled(), 404);
        $this->node = Node::query()
            ->where('uuid', $node_uuid)
            ->where('team_id', currentTeam()->id)
            ->firstOrFail();
        $this->authorize('view', $this->node);
    }

    public function refreshActivity(): void
    {
        $this->authorize('view', $this->node);
        $this->dispatch('info', 'Activity refreshed.');
    }

    public function toggleStatusFilter(string $status): void
    {
        if (! array_key_exists($status, NodeActivityList::STATUS_FILTERS)) {
            return;
        }
        $this->statusFilters = $this->toggle($this->statusFilters, $status);
        $this->page = 1;
    }

    public function toggleApplicationFilter(string $workloadUuid): void
    {
        if (! $this->activity()->applicationOptionsQuery()->where('uuid', $workloadUuid)->exists()) {
            return;
        }
        $this->applicationFilters = $this->toggle($this->applicationFilters, $workloadUuid);
        $this->page = 1;
    }

    public function clearFilters(): void
    {
        $this->statusFilters = [];
        $this->applicationFilters = [];
        $this->page = 1;
    }

    public function goToPage(int $page): void
    {
        $this->page = max(1, $page);
    }

    public function previousPage(): void
    {
        $this->goToPage($this->page - 1);
    }

    public function nextPage(): void
    {
        $this->goToPage($this->page + 1);
    }

    /**
     * Sends an operation whose result is uncertain to Sentinel again with the same identity.
     */
    public function retryOperation(string $operationUuid): void
    {
        try {
            $this->activity()->retry($operationUuid, auth()->user());
            $this->dispatch('success', 'Operation recovery queued.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render(): View
    {
        $this->authorize('view', $this->node);
        $activity = $this->activity()->page($this->page);
        $this->page = $activity['pagination']['currentPage'];

        return view('livewire.node.activity', $activity);
    }

    private function activity(): NodeActivityList
    {
        return new NodeActivityList($this->node, $this->statusFilters, $this->applicationFilters);
    }

    /**
     * @param  list<string>  $values
     * @return list<string>
     */
    private function toggle(array $values, string $value): array
    {
        return in_array($value, $values, true)
            ? array_values(array_diff($values, [$value]))
            : [...$values, $value];
    }
}
