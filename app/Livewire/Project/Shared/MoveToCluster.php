<?php

namespace App\Livewire\Project\Shared;

use App\Services\ClusterMove\ClusterMoveMapper;
use App\Support\MoveToClusterForm;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * The Move to cluster section of a v4 application or database (decision 0041): select the cluster,
 * the environment, and a server or automatic placement, check, and move. Shows the steps of a
 * running move, and Move back while the v4 resource is kept. The logic is MoveToClusterForm, also
 * for the Svelte UI (Sections\MoveToClusterController).
 */
class MoveToCluster extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public Model $resource;

    public ?string $clusterId = null;

    public ?string $environmentId = null;

    public ?string $nodeId = null;

    /** @var list<string>|null Null until the user runs the check. */
    public ?array $reasons = null;

    /** @var list<string> */
    public array $lostSettings = [];

    public function mount(Model $resource): void
    {
        if (! ClusterMoveMapper::supports($resource)) {
            abort(404);
        }
        $this->authorize('update', $resource);
        $this->resource = $resource;
        $this->environmentId = (string) $resource->environment_id;
        $firstCluster = $this->form()->clusters()->first();
        $this->clusterId = $firstCluster === null ? null : (string) $firstCluster->id;
    }

    public function updated(string $property): void
    {
        if (in_array($property, ['clusterId', 'environmentId', 'nodeId'], true)) {
            if ($property === 'clusterId') {
                $this->nodeId = null;
            }
            $this->reasons = null;
        }
    }

    /** Runs the checks of the move. Nothing changes. */
    public function check(): void
    {
        ['reasons' => $this->reasons, 'lostSettings' => $this->lostSettings] = $this->form()->check($this->clusterId, $this->environmentId, $this->nodeId);
    }

    public function move(): void
    {
        try {
            $this->form()->move($this->clusterId, $this->environmentId, $this->nodeId);
            $this->reasons = null;
            $this->dispatch('success', 'The move started.');
        } catch (ValidationException $exception) {
            $this->reasons = MoveToClusterForm::reasons($exception);
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function moveBack(): void
    {
        try {
            $this->form()->moveBack();
            $this->dispatch('success', 'The v4 resource starts again.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    /** Ends the forward from the v4 proxy before DNS or the 24-hour minimum ends it. */
    public function stopForwarding(): void
    {
        try {
            $this->form()->stopForwarding();
            $this->dispatch('success', 'The v4 proxy no longer forwards the domains.');
        } catch (Throwable $exception) {
            handleError($exception, $this);
        }
    }

    private function form(): MoveToClusterForm
    {
        return new MoveToClusterForm($this->resource, auth()->user());
    }

    public function render()
    {
        $form = $this->form();
        $move = $form->latestMove();
        $cluster = $form->clusters()->firstWhere('id', (int) $this->clusterId);

        return view('livewire.project.shared.move-to-cluster', [
            'move' => $move,
            'clusterOptions' => $form->clusterOptions(),
            'environmentOptions' => $form->environmentOptions(),
            'nodeOptions' => $form->nodeOptions($cluster),
            'dns' => $form->completedDns($move),
            ...$form->domainDns($this->reasons === [] ? $cluster : null),
        ]);
    }
}
