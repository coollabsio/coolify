<?php

namespace App\Models\Scopes;

use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Services\Access\AccessResolver;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Scope;

/**
 * Hides projects, environments, and resources that the authenticated member or API token has no grant for.
 *
 * It filters only when the actor has no team-wide grant, so owners, admins, team-wide members and tokens,
 * queue workers, and console commands see the same rows as before. The rows of each team are filtered with
 * the grants in that team, also when the session is on another team.
 */
class VisibleThroughAccessGrants implements Scope
{
    public function apply(Builder $builder, Model $model): void
    {
        $resolver = app(AccessResolver::class);
        if ($resolver->isResolving()) {
            return;
        }

        foreach ($resolver->currentLayers() as $layer) {
            if ($layer->coversWholeTeam()) {
                continue;
            }

            if ($model instanceof Project) {
                $builder->whereIn($model->qualifyColumn('id'), $layer->visibleProjectIds());
            } elseif ($model instanceof Environment) {
                $builder->whereIn($model->qualifyColumn('id'), $layer->visibleEnvironmentIds());
            } elseif ($model instanceof NodeWorkload) {
                // A preview is visible with its parent, and a stack service with its stack.
                $uuids = $layer->resourceUuids();
                $builder->where(fn (Builder $query) => $query
                    ->whereIn($model->qualifyColumn('environment_id'), $layer->fullEnvironmentIds())
                    ->orWhereIn($model->qualifyColumn('uuid'), $uuids)
                    ->orWhereIn($model->qualifyColumn('preview_of_id'), NodeWorkload::withoutGlobalScope(self::class)->whereIn('uuid', $uuids)->select('id'))
                    ->orWhereIn($model->qualifyColumn('node_stack_id'), NodeStack::withoutGlobalScope(self::class)->whereIn('uuid', $uuids)->select('id')));
            } else {
                $builder->where(fn (Builder $query) => $query
                    ->whereIn($model->qualifyColumn('environment_id'), $layer->fullEnvironmentIds())
                    ->orWhereIn($model->qualifyColumn('uuid'), $layer->resourceUuids()));
            }
        }

        foreach ($resolver->otherTeamLayers() as $teamId => $layer) {
            $teamProjects = fn ($query) => $query->select('projects.id')->from('projects')->where('projects.team_id', $teamId);
            $teamEnvironments = fn ($query) => $query->select('environments.id')->from('environments')->whereIn('environments.project_id', $teamProjects);

            if ($model instanceof Project) {
                $builder->where(fn (Builder $query) => $query
                    ->where($model->qualifyColumn('team_id'), '!=', $teamId)
                    ->orWhereIn($model->qualifyColumn('id'), $layer->visibleProjectIds()));
            } elseif ($model instanceof Environment) {
                $builder->where(fn (Builder $query) => $query
                    ->whereNotIn($model->qualifyColumn('project_id'), $teamProjects)
                    ->orWhereIn($model->qualifyColumn('id'), $layer->visibleEnvironmentIds()));
            } else {
                // The instance database has no environment, so it is in none of these teams.
                $builder->where(fn (Builder $query) => $query
                    ->whereNull($model->qualifyColumn('environment_id'))
                    ->orWhereNotIn($model->qualifyColumn('environment_id'), $teamEnvironments)
                    ->orWhereIn($model->qualifyColumn('environment_id'), $layer->fullEnvironmentIds())
                    ->orWhereIn($model->qualifyColumn('uuid'), $layer->resourceUuids()));
            }
        }
    }
}
