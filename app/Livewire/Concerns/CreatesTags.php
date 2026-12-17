<?php

namespace App\Livewire\Concerns;

use App\Actions\Tag\CreateTag;
use App\Models\Tag;
use Illuminate\Validation\ValidationException;

/**
 * "New tag" modal of the tags list and the tags canvas.
 */
trait CreatesTags
{
    public string $newTagName = '';

    public function createTag()
    {
        try {
            $this->authorize('create', Tag::class);
            $tag = CreateTag::run($this->newTagName, currentTeam()->id);

            return $this->redirectRoute('tags.show', ['tagName' => $tag->name], navigate: true);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }
}
