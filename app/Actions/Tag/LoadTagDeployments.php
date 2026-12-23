<?php

namespace App\Actions\Tag;

use App\Models\ApplicationDeploymentQueue;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The queued and running deployments of the applications of a tag (the "Active deployments" table of a tag page),
 * for Livewire\Tags\Show and Web\Tags\TagController.
 */
class LoadTagDeployments
{
    use AsAction;

    public const array SORTS = ['resource-asc', 'resource-desc', 'server-asc', 'server-desc', 'status-asc', 'status-desc'];

    /**
     * The deployments grouped by server name, in the order of their id.
     *
     * @param  Collection<int, int>  $applicationIds
     * @return array<string, list<array<string, mixed>>>
     */
    public function handle(Collection $applicationIds): array
    {
        return ApplicationDeploymentQueue::whereIn('status', ['in_progress', 'queued'])->whereIn('application_id', $applicationIds)->get([
            'id',
            'application_id',
            'application_name',
            'deployment_url',
            'pull_request_id',
            'server_name',
            'server_id',
            'status',
        ])->sortBy('id')->groupBy('server_name')->toArray();
    }

    /**
     * The grouped deployments as one list, in the order of a table sort such as `resource-asc` (null: grouped by server).
     *
     * @param  array<string, list<array<string, mixed>>>|null  $grouped
     * @return Collection<int, array<string, mixed>>
     */
    public static function sorted(?array $grouped, ?string $sort): Collection
    {
        $deployments = collect($grouped ?? [])->flatten(1);
        if ($sort === null) {
            return $deployments->values();
        }

        [$column, $direction] = explode('-', $sort, 2);
        $field = ['resource' => 'application_name', 'server' => 'server_name', 'status' => 'status'][$column];
        $order = $direction === 'desc' ? -1 : 1;

        return $deployments
            ->sort(fn (array $left, array $right): int => ($order * strcasecmp((string) $left[$field], (string) $right[$field]))
                ?: $left['id'] <=> $right['id'])
            ->values();
    }
}
