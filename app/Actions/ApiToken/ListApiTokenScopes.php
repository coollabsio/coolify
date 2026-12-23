<?php

namespace App\Actions\ApiToken;

use App\Enums\AccessLevel;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\Access\Grant;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;
use Laravel\Sanctum\PersonalAccessToken;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The scope picker of the API token forms (Livewire\Security\ApiTokens and Web\Security\ApiTokenController):
 * projects, environments, resources, and servers of the team that the user can see.
 */
class ListApiTokenScopes
{
    use AsAction;

    /**
     * Each option lists its "parents": the project and environment scopes that already include it.
     * A project or environment is an option only when the member has a grant on all of it, because a token
     * cannot have more access than its owner. Parents that a member sees only through a granted child are not options.
     *
     * @return list<array{value: string, label: string, header?: bool, parents?: list<string>}>
     */
    public function handle(User $user, int $teamId): array
    {
        $resolver = app(AccessResolver::class);
        $memberGrants = $resolver->memberGrants($user, $teamId);
        $memberLayer = $memberGrants === null ? null : $resolver->resolve($teamId, $memberGrants);

        $projects = Project::query()->where('team_id', $teamId)->orderBy('name')->get(['id', 'uuid', 'name']);
        $environments = Environment::query()->whereIn('project_id', $projects->pluck('id'))->get(['id', 'uuid', 'name', 'project_id']);
        $selectableProjects = $projects->filter(fn (Project $project) => $memberLayer?->allows(AccessLevel::Read, $project->id) ?? true);
        $selectableEnvironments = $environments->filter(fn (Environment $environment) => $memberLayer?->allows(AccessLevel::Read, $environment->project_id, $environment->id) ?? true);
        $projectNames = $projects->pluck('name', 'id');
        $projectUuids = $projects->pluck('uuid', 'id');
        $environmentParents = $environments->mapWithKeys(fn (Environment $environment) => [
            $environment->id => ["project:{$projectUuids[$environment->project_id]}", "environment:{$environment->uuid}"],
        ]);
        $environmentPaths = $environments->mapWithKeys(fn (Environment $environment) => [
            $environment->id => $projectNames[$environment->project_id].' / '.$environment->name,
        ]);

        $resources = collect(AccessResolver::RESOURCE_MODELS)
            ->flatMap(fn (string $model) => $model::query()->whereIn('environment_id', $environments->pluck('id'))->get(['uuid', 'name', 'environment_id']))
            ->map(fn ($resource) => [
                'value' => "resource:{$resource->uuid}",
                'label' => $environmentPaths[$resource->environment_id].' / '.$resource->name,
                'parents' => $environmentParents[$resource->environment_id],
            ])
            ->sortBy('label', SORT_NATURAL | SORT_FLAG_CASE)
            ->values();

        // Server grants cover team-level server endpoints, so only users with access to the whole team can pick them.
        $servers = $resolver->coversWholeTeam($user, $teamId)
            ? Server::query()->where('team_id', $teamId)->orderBy('name')->get(['id', 'uuid', 'name', 'server_metadata'])
                ->reject(fn (Server $server) => $server->isTransferredAway())
            : collect();

        return [
            ...($selectableProjects->isEmpty() ? [] : [['value' => '__projects', 'label' => 'Projects', 'header' => true]]),
            ...$selectableProjects->map(fn (Project $project) => ['value' => "project:{$project->uuid}", 'label' => $project->name])->values()->all(),
            ...($selectableEnvironments->isEmpty() ? [] : [['value' => '__environments', 'label' => 'Environments', 'header' => true]]),
            ...$selectableEnvironments->map(fn (Environment $environment) => [
                'value' => "environment:{$environment->uuid}",
                'label' => $environmentPaths[$environment->id],
                'parents' => ["project:{$projectUuids[$environment->project_id]}"],
            ])
                ->sortBy('label', SORT_NATURAL | SORT_FLAG_CASE)->values()->all(),
            ...($resources->isEmpty() ? [] : [['value' => '__resources', 'label' => 'Resources', 'header' => true]]),
            ...$resources->all(),
            ...($servers->isEmpty() ? [] : [['value' => '__servers', 'label' => 'Servers', 'header' => true]]),
            ...$servers->map(fn (Server $server) => ['value' => "server:{$server->uuid}", 'label' => $server->name])->values()->all(),
        ];
    }

    /**
     * The label of each scope option ("project:<uuid>" => "My project").
     *
     * @param  list<array{value: string, label: string, header?: bool, parents?: list<string>}>  $scopeOptions
     * @return Collection<string, string>
     */
    public static function labels(array $scopeOptions): Collection
    {
        return collect($scopeOptions)->reject(fn (array $option) => $option['header'] ?? false)->pluck('label', 'value');
    }

    /**
     * The selected scopes without those that a selected project or environment already covers.
     *
     * @param  list<array{value: string, label: string, header?: bool, parents?: list<string>}>  $scopeOptions
     * @param  list<string>  $selected
     * @return list<string>
     */
    public static function withoutCoveredScopes(array $scopeOptions, array $selected): array
    {
        $parents = collect($scopeOptions)->pluck('parents', 'value');

        return array_values(array_filter(
            array_unique($selected),
            fn (string $value) => array_intersect($parents[$value] ?? [], $selected) === [],
        ));
    }

    /**
     * The search text of each token: its name, abilities, and the labels of its scopes.
     *
     * @param  Collection<int, PersonalAccessToken>  $tokens
     * @param  Collection<string, string>  $scopeLabels
     * @return list<array{id: string, search: string}>
     */
    public static function searchIndex(Collection $tokens, Collection $scopeLabels): array
    {
        return $tokens->map(fn (PersonalAccessToken $token) => [
            'id' => (string) $token->id,
            'search' => Str::lower(collect([$token->name, ...($token->abilities ?? [])])
                ->merge($token->scopes === null
                    ? ['All resources in the team']
                    : collect(Grant::listFrom($token->scopes))->map(fn (Grant $scope) => $scopeLabels[$scope->scope->value.':'.$scope->uuid] ?? null)->filter())
                ->join(' ')),
        ])->values()->all();
    }
}
