<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Shared\AddResourceTags;
use App\Models\Tag;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

// Refactored ✅
class Tags extends Component
{
    use AuthorizesRequests;

    public $resource = null;

    #[Validate('required|string|min:2')]
    public string $newTags;

    public $tags = [];

    public $filteredTags = [];

    public function mount()
    {
        $this->loadTags();
    }

    public function loadTags()
    {
        $this->tags = $this->resourceTags()->get();
        $this->filteredTags = $this->tags->filter(function ($tag) {
            return ! $this->resource->tags->contains($tag);
        });
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->resource);
            $this->validate();
            foreach (AddResourceTags::run($this->resource, auth()->user(), $this->newTags) as [$type, $title, $description]) {
                $this->dispatch($type, $title, $description);
            }
            $this->refresh();
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function addTag(string $id)
    {
        try {
            $this->authorize('update', $this->resource);
            $tag = $this->resourceTags()->findOrFail($id);
            if ($this->resource->tags()->whereKey($tag->id)->exists()) {
                $this->dispatch('error', 'Duplicate tags.', 'Tag <span class=\'dark:text-warning\'>'.e($tag->name).'</span> already added.');

                return;
            }
            $this->resource->tags()->attach($tag->id);
            $this->refresh();
            $this->dispatch('success', 'Tag added.');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function deleteTag(string $id)
    {
        try {
            $this->authorize('update', $this->resource);
            // The tag stays, also without resources. Delete it on the Tags page.
            $this->resource->tags()->detach($id);
            $this->refresh();
            $this->dispatch('success', 'Tag removed.');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function canCreateTags(): bool
    {
        return AddResourceTags::canCreateTags($this->resource, auth()->user());
    }

    private function resourceTags(): Builder
    {
        return Tag::query()->where('team_id', AddResourceTags::resourceTeamId($this->resource))->orderBy('name');
    }

    public function refresh()
    {
        $this->resource->refresh(); // Remove this when legacy_model_binding is false
        $this->loadTags();
        $this->reset('newTags');
    }
}
