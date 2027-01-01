<?php

namespace App\Http\Controllers\Web\Deployments;

use App\Http\Controllers\Controller;
use App\Services\Dashboard\TeamDeployments;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Deployments page (Livewire\Deployments\Index). The access.team-wide middleware
 * of the route lets only members with access to the whole team in. The search, the filters, the page size, and the
 * page are query parameters; the page reloads its `deployments` with them, and on DeploymentQueueChanged.
 */
class DeploymentsController extends Controller
{
    public function index(Request $request): Response
    {
        $filters = [];
        foreach (TeamDeployments::FILTERS as $filter) {
            $value = $request->query($filter);
            $filters[$filter] = is_string($value) ? $value : ($filter === 'search' ? '' : 'all');
        }
        $perPage = TeamDeployments::clampPerPage($request->has('perPage') ? $request->integer('perPage') : 10);

        $teamDeployments = TeamDeployments::forCurrentTeam();
        $deployments = $teamDeployments->paginate($filters, $perPage);

        return Inertia::render('Deployments/Index', [
            'title' => 'Deployments | Coolify',
            'filters' => [...$filters, 'perPage' => $perPage],
            ...$teamDeployments->filterOptions(),
            'deployments' => [
                'data' => collect($deployments->items())->map(fn (array $deployment): array => $this->deploymentItem($deployment))->all(),
                'from' => $deployments->firstItem() ?? 0,
                'to' => $deployments->lastItem() ?? 0,
                'total' => $deployments->total(),
                'currentPage' => $deployments->currentPage(),
                'lastPage' => $deployments->lastPage(),
            ],
        ]);
    }

    /**
     * @param  array<string, mixed>  $deployment  a row of TeamDeployments::paginate()
     * @return array<string, mixed>
     */
    private function deploymentItem(array $deployment): array
    {
        return [
            'key' => $deployment['key'],
            'url' => $deployment['href'],
            'applicationName' => $deployment['name'],
            'detail' => $deployment['detail'],
            'environmentPath' => $deployment['environment'],
            'serverName' => $deployment['server'],
            'status' => $deployment['status'],
            'statusType' => $deployment['statusType'],
            'spinning' => $deployment['spinning'],
            'createdAtTitle' => $deployment['createdAt']?->toDayDateTimeString(),
            'createdAtHuman' => $deployment['createdAt']?->diffForHumans(),
        ];
    }
}
