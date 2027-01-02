<?php

namespace App\Http\Controllers\Api\Concerns;

use App\Http\Controllers\Api\TagsController;
use App\Models\Tag;
use App\Models\Team;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;

trait HandlesTagsApi
{
    /**
     * Find the taggable resource by UUID within the team.
     */
    abstract protected function findTaggableResource(string $uuid, int|string $teamId): mixed;

    /**
     * Get the 404 message for the taggable resource.
     */
    abstract protected function tagResourceNotFoundMessage(): string;

    public function listTags(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $resource = $this->findTaggableResource($request->route('uuid'), $teamId);
        if (! $resource) {
            return response()->json(['message' => $this->tagResourceNotFoundMessage()], 404);
        }

        $this->authorize('view', $resource);

        return response()->json($resource->tags->map(TagsController::serializeTag(...)));
    }

    public function createTag(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $return = validateIncomingRequest($request);
        if ($return instanceof JsonResponse) {
            return $return;
        }

        $resource = $this->findTaggableResource($request->route('uuid'), $teamId);
        if (! $resource) {
            return response()->json(['message' => $this->tagResourceNotFoundMessage()], 404);
        }

        $this->authorize('update', $resource);

        if ($request->has('tag_name') && $request->has('tag_names')) {
            return response()->json([
                'message' => 'Validation failed.',
                'errors' => ['tag_name' => ['Provide either tag_name or tag_names, not both.']],
            ], 422);
        }

        $validator = Validator::make($request->all(), [
            'tag_name' => 'required_without:tag_names|string',
            'tag_names' => 'required_without:tag_name|array|min:1',
            'tag_names.*' => 'string',
        ]);

        $extraFields = array_diff(array_keys($request->all()), ['tag_name', 'tag_names']);
        if ($validator->fails() || ! empty($extraFields)) {
            $errors = $validator->errors();
            if (! empty($extraFields)) {
                foreach ($extraFields as $field) {
                    $errors->add($field, 'This field is not allowed.');
                }
            }

            return response()->json([
                'message' => 'Validation failed.',
                'errors' => $errors,
            ], 422);
        }

        $tags = $this->resolveTags($request->input('tag_names', [$request->tag_name]), $teamId, 'tag_name');
        if ($tags instanceof JsonResponse) {
            return $tags;
        }
        $this->attachTagsToResource($resource, $tags, $teamId);

        return response()->json($resource->refresh()->tags->map(TagsController::serializeTag(...)))->setStatusCode(201);
    }

    public function deleteTag(Request $request): JsonResponse
    {
        $teamId = getTeamIdFromToken();
        if (is_null($teamId)) {
            return invalidTokenResponse();
        }

        $resource = $this->findTaggableResource($request->route('uuid'), $teamId);
        if (! $resource) {
            return response()->json(['message' => $this->tagResourceNotFoundMessage()], 404);
        }

        $this->authorize('update', $resource);

        $tag = Tag::where('team_id', $teamId)->where('uuid', $request->route('tag_uuid'))->first();
        if (! $tag) {
            return response()->json(['message' => 'Tag not found.'], 404);
        }

        if (! $resource->tags()->whereKey($tag->id)->exists()) {
            return response()->json(['message' => 'Tag not found on resource.'], 404);
        }

        // The tag stays, also without resources.
        $resource->tags()->detach($tag->id);

        return response()->json(['message' => 'Tag removed.']);
    }

    /** @param array<string, int|null> $tags Visible tag IDs by name, or null for authorized new names. */
    protected function attachTagsToResource($resource, array $tags, int|string $teamId): void
    {
        foreach ($tags as $name => $id) {
            $id ??= Tag::query()->createOrFirst(['team_id' => $teamId, 'name' => (string) $name])->id;
            DB::table('taggables')->insertOrIgnore([
                'tag_id' => $id,
                'taggable_id' => $resource->getKey(),
                'taggable_type' => $resource->getMorphClass(),
            ]);
        }
    }

    private function resolveTags(array $names, int|string $teamId, string $field): array|JsonResponse
    {
        $names = $this->normalizeTagNames($names);
        if ($names === []) {
            return [];
        }

        $visible = Tag::visibleInTeam(auth()->user(), $teamId)->whereIn('name', $names)->pluck('id', 'name')->all();
        $new = array_diff($names, array_keys($visible));
        foreach ($names as $name) {
            // Attach has always required two characters, even for an existing tag.
            if (isset($visible[$name]) && ($field === 'tags' || mb_strlen($name) >= 2)) {
                continue;
            }
            if ($error = TagsController::invalidTagName($name)) {
                return response()->json(['message' => 'Validation failed.', 'errors' => [$field => [$error]]], 422);
            }
        }
        if ($new !== []) {
            $this->authorize('create', [Tag::class, Team::findOrFail($teamId)]);
        }

        return array_replace(array_fill_keys($names, null), $visible);
    }

    protected function normalizeTagNames(array $tagNames): array
    {
        return collect($tagNames)
            ->map(fn ($tagName): string => strtolower(trim(strip_tags((string) $tagName))))
            ->uniqueStrict()
            ->values()
            ->all();
    }
}
