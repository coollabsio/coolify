<?php

namespace App\Models;

use App\Services\Access\AccessResolver;
use App\Traits\Auditable;
use App\Traits\HasSafeStringAttribute;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Relations\MorphToMany;
use Illuminate\Support\Facades\DB;
use OpenApi\Attributes as OA;

#[OA\Schema(
    description: 'Tag model',
    type: 'object',
    properties: [
        new OA\Property(property: 'uuid', type: 'string'),
        new OA\Property(property: 'name', type: 'string'),
        new OA\Property(property: 'created_at', type: 'string'),
        new OA\Property(property: 'updated_at', type: 'string'),
    ]
)]
class Tag extends BaseModel
{
    use Auditable, HasSafeStringAttribute;

    protected $fillable = [
        'name',
        'team_id',
    ];

    protected function customizeName($value)
    {
        return strtolower($value);
    }

    public static function ownedByCurrentTeam()
    {
        return Tag::whereTeamId(currentTeam()->id)->orderBy('name');
    }

    /**
     * The tags of the team that the user can see. A user whose access is limited by grants sees only the tags of the
     * resources that the grants cover.
     *
     * @return Builder<Tag>
     */
    public static function visibleInTeam(User $user, ?int $teamId): Builder
    {
        $tags = Tag::query()->where('team_id', $teamId)->orderBy('name');
        if ($teamId === null || app(AccessResolver::class)->coversWholeTeam($user, $teamId)) {
            return $tags;
        }

        return $tags->where(function (Builder $query) use ($teamId): void {
            foreach (AccessResolver::RESOURCE_MODELS as $model) {
                // VisibleThroughAccessGrants limits the resources to the grants of the user. The scopes of some models add
                // columns, so the id is selected after them.
                $resources = $model::query()->whereHas('environment.project', fn (Builder $project) => $project->where('team_id', $teamId))->toBase()->select('id');
                $query->orWhereIn('id', DB::table('taggables')->select('tag_id')->where('taggable_type', (new $model)->getMorphClass())->whereIn('taggable_id', $resources));
            }
        });
    }

    public function applications()
    {
        return $this->morphedByMany(Application::class, 'taggable');
    }

    public function services()
    {
        return $this->morphedByMany(Service::class, 'taggable');
    }

    /** Cluster applications, cluster databases, and stack services. */
    public function nodeWorkloads(): MorphToMany
    {
        return $this->morphedByMany(NodeWorkload::class, 'taggable');
    }

    public function nodeStacks(): MorphToMany
    {
        return $this->morphedByMany(NodeStack::class, 'taggable');
    }
}
