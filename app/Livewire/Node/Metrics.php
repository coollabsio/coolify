<?php

namespace App\Livewire\Node;

use App\Actions\Server\LoadServerMetrics;
use App\Models\Node;
use App\Support\NodePageActions;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Validation\Rule;
use Illuminate\View\View;
use Livewire\Component;

class Metrics extends Component
{
    use AuthorizesRequests;

    public Node $node;

    public string $chartId = 'node';

    public int $interval = 5;

    public bool $live = true;

    public function mount(string $node_uuid): void
    {
        abort_unless(nodesEnabled(), 404);
        $this->node = Node::query()->where('team_id', currentTeam()->id)->where('uuid', $node_uuid)->firstOrFail();
        $this->authorize('view', $this->node);
    }

    public function toggleMetrics(): void
    {
        $this->authorize('update', $this->node);
        try {
            [$type, $message] = (new NodePageActions($this->node, auth()->user()))->toggleMetrics();
            $this->dispatch($type, $message);
            $this->redirect(route('node.metrics', ['node_uuid' => $this->node->uuid]), navigate: true);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function loadData()
    {
        $this->authorize('view', $this->node);
        $this->node->refresh();
        if (! $this->node->isMetricsEnabled()) {
            return;
        }
        $this->validate(['interval' => ['required', 'integer', Rule::in(LoadServerMetrics::INTERVALS)]]);
        try {
            $this->dispatch("refreshChartData-{$this->chartId}-metrics", LoadServerMetrics::run($this->node, $this->interval));
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function setInterval()
    {
        $this->loadData();
    }

    /**
     * Ranges up to one hour refresh live by default. Longer ranges load once, because each
     * refresh fetches the full range from Sentinel over SSH; the user can still turn live on.
     */
    public function updatedInterval(): void
    {
        $this->live = $this->interval <= 60;
    }

    public function updatedLive(): void
    {
        if ($this->live) {
            $this->pollData();
        }
    }

    /**
     * The poll target. The server decides the refresh rate, so a client cannot fetch faster
     * than the range allows or while live refresh is off.
     */
    public function pollData(): void
    {
        $seconds = $this->pollSeconds();
        if ($seconds === null) {
            return;
        }

        // One second of slack, so a poll that fires slightly early is not dropped.
        if (RateLimiter::attempt('metrics-poll:'.$this->getId(), 1, fn () => true, $seconds - 1) === false) {
            return;
        }

        $this->loadData();
    }

    /**
     * Seconds between live refreshes, or null when live refresh is off. Short ranges refresh
     * every 5 seconds; longer ranges change slowly, so they refresh every minute.
     */
    public function pollSeconds(): ?int
    {
        if (! $this->live || ! $this->node->isMetricsEnabled()) {
            return null;
        }

        return $this->interval <= 60 ? 5 : 60;
    }

    public function render(): View
    {
        return view('livewire.node.metrics');
    }
}
