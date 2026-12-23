<?php

namespace App\Services\Access;

use App\Enums\AccessLevel;
use App\Enums\AccessScope;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Scopes\VisibleThroughAccessGrants;
use Illuminate\Support\Str;

final class MemberAccess
{
    /**
     * The grants of a preset, or null for an unknown preset. The developer preset needs a project UUID.
     *
     * @return list<Grant>|null
     */
    public static function presetGrants(string $preset, ?string $projectUuid = null): ?array
    {
        return match ($preset) {
            'viewer' => [Grant::team([AccessLevel::Read])],
            'developer' => filled($projectUuid) ? [new Grant(AccessScope::Project, $projectUuid, [AccessLevel::Write, AccessLevel::Deploy])] : null,
            'operator' => [Grant::team([AccessLevel::Write, AccessLevel::Deploy, AccessLevel::Delete])],
            'full' => [Grant::team([AccessLevel::Root])],
            default => null,
        };
    }

    /**
     * Grant targets (`team` or `<scope>:<uuid>`) that exist in a team.
     *
     * @return list<string>
     */
    public static function validTargets(int $teamId): array
    {
        return collect(self::scopeOptionsFor($teamId))->reject(fn (array $option) => $option['header'] ?? false)->pluck('value')->all();
    }

    /**
     * @return list<array{value: string, label: string, header?: bool}>
     */
    public static function scopeOptionsFor(int $teamId): array
    {
        $projects = Project::withoutGlobalScope(VisibleThroughAccessGrants::class)
            ->where('team_id', $teamId)
            ->orderBy('name')
            ->get(['id', 'uuid', 'name']);
        $environments = Environment::withoutGlobalScope(VisibleThroughAccessGrants::class)
            ->whereIn('project_id', $projects->pluck('id'))
            ->get(['id', 'uuid', 'name', 'project_id']);
        $projectNames = $projects->pluck('name', 'id');
        $environmentPaths = $environments->mapWithKeys(fn (Environment $environment) => [
            $environment->id => $projectNames[$environment->project_id].' / '.$environment->name,
        ]);

        $resources = collect(AccessResolver::RESOURCE_MODELS)
            ->flatMap(fn (string $model) => $model::withoutGlobalScope(VisibleThroughAccessGrants::class)
                ->whereIn('environment_id', $environments->pluck('id'))
                ->get(['uuid', 'name', 'environment_id']))
            ->map(fn ($resource) => ['value' => "resource:{$resource->uuid}", 'label' => $environmentPaths[$resource->environment_id].' / '.$resource->name])
            ->sortBy('label', SORT_NATURAL | SORT_FLAG_CASE)
            ->values();

        return [
            ['value' => '__team', 'label' => 'Team', 'header' => true],
            ['value' => 'team', 'label' => 'Whole team'],
            ...($projects->isEmpty() ? [] : [['value' => '__projects', 'label' => 'Projects', 'header' => true]]),
            ...$projects->map(fn (Project $project) => ['value' => "project:{$project->uuid}", 'label' => $project->name])->all(),
            ...($environments->isEmpty() ? [] : [['value' => '__environments', 'label' => 'Environments', 'header' => true]]),
            ...$environments->map(fn (Environment $environment) => ['value' => "environment:{$environment->uuid}", 'label' => $environmentPaths[$environment->id]])
                ->sortBy('label', SORT_NATURAL | SORT_FLAG_CASE)->values()->all(),
            ...($resources->isEmpty() ? [] : [['value' => '__resources', 'label' => 'Resources', 'header' => true]]),
            ...$resources->all(),
        ];
    }

    /**
     * Short description of a member's access for the members list.
     */
    public static function summary(mixed $storedAccess): string
    {
        if ($storedAccess === null) {
            return 'Team-wide read (default)';
        }

        $grants = array_filter(Grant::listFrom($storedAccess), fn (Grant $grant) => $grant->levels !== []);
        if ($grants === []) {
            return 'No access';
        }

        $parts = [];
        foreach ($grants as $grant) {
            if ($grant->scope === AccessScope::Team) {
                $parts[] = 'Team: '.implode(', ', array_map(fn (AccessLevel $level) => Str::lower($level->label()), $grant->levels));
            }
        }
        $counts = array_count_values(array_map(fn (Grant $grant) => $grant->scope->value, $grants));
        foreach ([AccessScope::Project, AccessScope::Environment, AccessScope::Resource] as $scope) {
            if (isset($counts[$scope->value])) {
                $parts[] = $counts[$scope->value].' '.Str::plural($scope->value, $counts[$scope->value]);
            }
        }

        return implode(' + ', $parts);
    }

    /**
     * Editor rows for stored grants. Grants with the same levels share one row.
     *
     * @param  list<Grant>  $grants
     * @return list<array{key: string, targets: list<string>, levels: array<string, bool>}>
     */
    public static function rowsFrom(array $grants): array
    {
        return collect($grants)
            ->groupBy(fn (Grant $grant) => implode(',', array_map(fn (AccessLevel $level) => $level->name, $grant->levels)))
            ->map(fn ($group) => self::row(
                $group->map(fn (Grant $grant) => $grant->scope === AccessScope::Team ? 'team' : "{$grant->scope->value}:{$grant->uuid}")->unique()->values()->all(),
                $group->first()->levels,
            ))
            ->values()
            ->all();
    }

    /**
     * @param  list<string>  $targets
     * @param  list<AccessLevel>  $levels
     * @return array{key: string, targets: list<string>, levels: array<string, bool>}
     */
    private static function row(array $targets, array $levels): array
    {
        return [
            'key' => Str::random(10),
            'targets' => $targets,
            'levels' => collect(AccessLevel::cases())->mapWithKeys(fn (AccessLevel $level) => [$level->name => in_array($level, $levels, true)])->all(),
        ];
    }
}
