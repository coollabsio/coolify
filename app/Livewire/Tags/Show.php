<?php

namespace App\Livewire\Tags;

use App\Actions\Tag\ListTags;
use App\Actions\Tag\LoadTagDeployments;
use App\Actions\Tag\RedeployTagResources;
use App\Actions\Tag\ToggleTagOnResource;
use App\Livewire\Concerns\CreatesTags;
use App\Models\Tag;
use App\Support\RemembersCanvasView;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Title;
use Livewire\Component;

#[Title('Tags | Coolify')]
class Show extends Component
{
    use AuthorizesRequests;
    use CreatesTags;
    use RemembersCanvasView;

    #[Locked]
    public ?string $tagName = null;

    #[Locked]
    public ?Collection $tags = null;

    #[Locked]
    public ?Tag $tag = null;

    #[Locked]
    public ?Collection $applications = null;

    #[Locked]
    public ?Collection $services = null;

    /** Cluster applications and databases (NodeWorkload), shown and counted only while Nodes are on. */
    #[Locked]
    public ?Collection $clusterApplications = null;

    #[Locked]
    public ?Collection $clusterStacks = null;

    #[Locked]
    public ?string $webhook = null;

    #[Locked]
    public ?array $deploymentsPerTagPerServer = null;

    /** Sort of the active deployments table, such as `resource-asc`; null keeps them grouped by server. */
    #[Locked]
    public ?string $deploymentSort = null;

    /** The "Connect to resources" modal on small screens, where the tags canvas is not shown. */
    public bool $connectResourcesOpen = false;

    public function mount()
    {
        if (str($this->tagName)->isEmpty() && $this->prefersCanvasView('tags')) {
            return $this->redirectRoute('tags.canvas', navigate: true);
        }

        try {
            $this->tags = ListTags::run(currentTeam()->id);

            if (str($this->tagName)->isNotEmpty()) {
                $tag = $this->tags->where('name', $this->tagName)->first();
                if (! $tag) {
                    return redirect()->route('tags.show');
                }

                $this->webhook = generateTagDeployWebhook($tag->name);
                $this->applications = $tag->applications()->get();
                $this->services = $tag->services()->get();
                $this->tag = $tag;
                $this->loadClusterResources();
                $this->getDeployments();
            } else {
                $this->deploymentsPerTagPerServer = [];
            }
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    private function loadClusterResources(): void
    {
        [$this->clusterApplications, $this->clusterStacks] = ListTags::clusterResources($this->tag);
    }

    /**
     * Livewire restores the tags from the snapshot on every request after the page load, without a team check.
     * A page that is still open must stop working for a user who is no longer in the team of the tags.
     */
    public function hydrate(): void
    {
        foreach ($this->tags ?? [] as $tag) {
            $this->authorize('view', $tag);
        }
    }

    public function getDeployments()
    {
        try {
            if (! $this->applications) {
                $this->deploymentsPerTagPerServer = [];

                return;
            }

            $this->deploymentsPerTagPerServer = LoadTagDeployments::run($this->applications->pluck('id'), $this->clusterApplications ?? collect(), $this->clusterStacks ?? collect());
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function setDeploymentSort(string $sort): void
    {
        if (! in_array($sort, LoadTagDeployments::SORTS, true)) {
            return;
        }

        $this->deploymentSort = $sort;
    }

    /**
     * The active deployments as one list, in the order of the chosen table sort.
     *
     * @return Collection<int, array<string, mixed>>
     */
    private function activeDeployments(): Collection
    {
        return LoadTagDeployments::sorted($this->deploymentsPerTagPerServer, $this->deploymentSort);
    }

    public function redeployAll()
    {
        try {
            $result = RedeployTagResources::run($this->applications, $this->services, $this->clusterApplications ?? collect(), $this->clusterStacks ?? collect());
            if ($result['started']) {
                $this->dispatch('success', 'Mass deployment started.');
            }
            if ($result['refused'] !== []) {
                $this->dispatch('error', 'Some applications were not deployed.', implode('<br>', $result['refused']));
            }
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function openConnectResources(): void
    {
        $this->connectResourcesOpen = true;
    }

    /**
     * Adds the tag to a resource of the tag's team, or removes it when the resource already has it.
     */
    public function toggleResource(string $uuid): void
    {
        try {
            if (! ToggleTagOnResource::run($this->tag, $uuid)) {
                $this->dispatch('error', 'Resource not found.');

                return;
            }

            $this->applications = $this->tag->applications()->get();
            $this->services = $this->tag->services()->get();
            $this->loadClusterResources();
            $this->getDeployments();
        } catch (\Exception $e) {
            handleError($e, $this);
        }
    }

    /**
     * Deletes the tag and removes it from every resource.
     */
    public function deleteTag()
    {
        try {
            $this->authorize('delete', $this->tag);
            // taggables rows cascade-delete via FK on tag_id
            $this->tag->delete();

            return $this->redirectRoute('tags.show', navigate: true);
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.tags.show', [
            'tagsJs' => ($this->tags ?? collect())->map(fn (Tag $tag): array => ListTags::item($tag))->values()->toArray(),
            'connectableResources' => $this->connectableResources(),
            'activeDeployments' => $this->activeDeployments(),
        ]);
    }

    /**
     * Resources of the tag's team for the "Connect to resources" modal, by "Project / Environment".
     * Loaded only while the modal is open.
     *
     * @return Collection<string, Collection<int, array{uuid: string, name: string, tagged: bool, can_update: bool}>>
     */
    private function connectableResources(): Collection
    {
        if (! $this->connectResourcesOpen || ! $this->tag) {
            return collect();
        }

        return ListTags::connectableResources($this->tag);
    }
}
