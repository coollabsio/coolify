<?php

namespace App\Http\Controllers\Web\Deployments;

use App\Actions\Dashboard\LoadDashboardDeployments;
use App\Http\Controllers\Controller;
use App\Models\ApplicationDeploymentQueue;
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
                'data' => collect($deployments->items())->map(fn (ApplicationDeploymentQueue $deployment): array => $this->deploymentItem($deployment))->all(),
                'from' => $deployments->firstItem() ?? 0,
                'to' => $deployments->lastItem() ?? 0,
                'total' => $deployments->total(),
                'currentPage' => $deployments->currentPage(),
                'lastPage' => $deployments->lastPage(),
            ],
        ]);
    }

    /**
     * @return array<string, mixed>
     */
    private function deploymentItem(ApplicationDeploymentQueue $deployment): array
    {
        [$status, $statusType] = LoadDashboardDeployments::statusMeta($deployment);
        $environment = $deployment->application?->environment;

        return [
            'uuid' => $deployment->deployment_uuid,
            'url' => $deployment->deployment_url,
            'applicationName' => $deployment->application_name,
            'pullRequestId' => $deployment->pull_request_id ?: null,
            'environmentPath' => collect([$environment?->project?->name, $environment?->name])->filter()->join(' / '),
            'serverName' => $deployment->server_name,
            'status' => $status,
            'statusType' => $statusType,
            'spinning' => $deployment->status === 'in_progress',
            'createdAtTitle' => $deployment->created_at?->toDayDateTimeString(),
            'createdAtHuman' => $deployment->created_at?->diffForHumans(),
        ];
    }
}
