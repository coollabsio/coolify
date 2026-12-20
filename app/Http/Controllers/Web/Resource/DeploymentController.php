<?php

namespace App\Http\Controllers\Web\Resource;

use App\Actions\Application\CancelApplicationDeployment;
use App\Actions\Application\LoadDeploymentHistoryFilters;
use App\Actions\Application\ReadDeploymentLogs;
use App\Actions\Application\RedeployBlockedDeployment;
use App\Actions\Application\ToggleApplicationDebugLogs;
use App\Enums\ApplicationDeploymentStatus;
use App\Http\Controllers\Controller;
use App\Livewire\Project\Application\Deployment\Index as LivewireDeploymentIndex;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\Project;
use App\Services\ProjectConfig\ManagedResources;
use Carbon\Carbon;
use Carbon\CarbonInterface;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;
use Throwable;

/**
 * The Svelte (Inertia) version of the deployment pages of an application: the history
 * (Livewire Project\Application\Deployment\Index) and the log of one deployment (Deployment\Show with the embedded
 * history and DeploymentNavbar). The pages render inside components/resource/ResourceLayout.svelte.
 *
 * The polls and the actions are under resources/deployments/{uuid} (the application), not under the project route:
 * SwitchToResourceTeam must not switch the session team on a poll. Like a mounted Livewire component, the application is
 * looked up in the teams of the user, and each action checks the policy of its Livewire method.
 */
class DeploymentController extends Controller
{
    /** Livewire Index: the history page shows 10 rows; the history next to the logs 3. */
    private const PAGE_TAKE = 10;

    private const EMBEDDED_TAKE = 3;

    public function index(Request $request): Response|RedirectResponse
    {
        $resolved = $this->resolve($request);
        if ($resolved instanceof RedirectResponse) {
            return $resolved;
        }
        $application = $resolved->resource;

        // Livewire Index::mount(): a pull request ID in the URL that is not a positive integer clears the filter.
        $pullRequestId = $request->query('pull_request_id');
        $pullRequestId = is_string($pullRequestId) && $pullRequestId !== '' ? $pullRequestId : null;
        if ($pullRequestId !== null) {
            if (! is_numeric($pullRequestId) || (float) $pullRequestId <= 0 || (float) $pullRequestId != (int) $pullRequestId) {
                $pullRequestId = null;
                Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => 'Invalid Pull Request ID in URL. Filter cleared.']);
            } else {
                $pullRequestId = (string) (int) $pullRequestId;
            }
        }

        return Inertia::render('Resource/Deployments', [
            ...$this->pageProps($resolved, $request, Str::limit((string) $application->name, 10).' > Deployments | Coolify'),
            'history' => fn () => $this->historyProps($application, $pullRequestId, self::PAGE_TAKE),
        ]);
    }

    public function show(Request $request): Response|RedirectResponse
    {
        $resolved = $this->resolve($request);
        if ($resolved instanceof RedirectResponse) {
            return $resolved;
        }
        $application = $resolved->resource;
        $deployment = ApplicationDeploymentQueue::query()
            ->where('deployment_uuid', (string) $request->route('deployment_uuid'))
            ->where('application_id', $application->id)
            ->first();
        if (! $deployment) {
            return redirect()->route('project.application.deployment.index', $resolved->routeParameters());
        }

        return Inertia::render('Resource/Deployment', [
            ...$this->pageProps($resolved, $request, Str::limit((string) $application->name, 10).' > Deployment | Coolify'),
            'history' => fn () => $this->historyProps($application, null, self::EMBEDDED_TAKE),
            'deployment' => fn () => $this->deploymentState($application, $deployment),
        ]);
    }

    /**
     * The polls and filter changes of the history (Livewire Index render()): one page of deployments.
     */
    public function history(Request $request, string $uuid): JsonResponse
    {
        $application = $this->application($request, $uuid);
        $this->authorize('view', $application);

        $validated = $request->validate([
            'skip' => ['nullable', 'integer', 'min:0'],
            'take' => ['nullable', 'integer'],
            'pull_request_id' => ['nullable', 'integer', 'min:1'],
            'search' => ['nullable', 'string', 'max:255'],
            'filters' => ['nullable', 'array'],
            'filters.*' => ['string', 'max:255'],
            'sort' => ['nullable', 'in:newest,oldest'],
        ]);

        // toggleDeploymentFilter() accepts only the values of the filter options.
        $options = LoadDeploymentHistoryFilters::run($application);
        $validFilters = collect($options['statusFilterOptions'])
            ->concat($options['sourceFilterOptions'])
            ->concat($options['serverFilterOptions'])
            ->pluck('value');
        $filters = collect($validated['filters'] ?? [])->filter(fn (string $filter) => $validFilters->contains($filter))->unique()->values()->all();

        return response()->json($this->historyPage(
            $application,
            skip: (int) ($validated['skip'] ?? 0),
            take: max(1, min(100, (int) ($validated['take'] ?? self::PAGE_TAKE))),
            pullRequestId: isset($validated['pull_request_id']) ? (string) $validated['pull_request_id'] : null,
            search: (string) ($validated['search'] ?? ''),
            filters: $filters,
            sort: $validated['sort'] ?? 'newest',
        ));
    }

    /**
     * The 2 s poll of a running deployment (Livewire Show::polling()) and the switch to another deployment of the
     * history (selectDeployment()): the status and the shown log lines.
     */
    public function state(Request $request, string $uuid, string $deploymentUuid): JsonResponse
    {
        $application = $this->application($request, $uuid);
        $this->authorize('view', $application);

        return response()->json($this->deploymentState($application, $this->deployment($application, $deploymentUuid)));
    }

    /**
     * Livewire Show::toggleDebug().
     */
    public function debug(Request $request, string $uuid, string $deploymentUuid): JsonResponse
    {
        $application = $this->application($request, $uuid);
        $deployment = $this->deployment($application, $deploymentUuid);
        try {
            $this->authorize('update', $application);
            ToggleApplicationDebugLogs::run($application);
        } catch (Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return response()->json(['deployment' => $this->deploymentState($application->refresh(), $deployment)]);
    }

    /**
     * Livewire DeploymentNavbar::cancel().
     */
    public function cancel(Request $request, string $uuid, string $deploymentUuid): JsonResponse
    {
        $application = $this->application($request, $uuid);
        $deployment = $this->deployment($application, $deploymentUuid);
        try {
            $this->authorize('deploy', $application);
            $cancelled = CancelApplicationDeployment::run($application, $deployment);
        } catch (Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['deployment' => $this->deploymentState($application, $deployment->refresh())]);
        }
        $toasts = $cancelled ? [] : [['info', 'Info', 'This deployment already ended, so it was not cancelled.']];

        return SectionResponse::toasts($toasts, ['deployment' => $this->deploymentState($application, $deployment)]);
    }

    /**
     * Livewire DeploymentNavbar::force_start().
     */
    public function forceStart(Request $request, string $uuid, string $deploymentUuid): JsonResponse
    {
        $application = $this->application($request, $uuid);
        $deployment = $this->deployment($application, $deploymentUuid);
        try {
            $this->authorize('deploy', $application);
            $started = force_start_deployment($deployment);
            $deployment->refresh();
        } catch (Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        $toasts = $started ? [] : [['info', 'Info', 'This deployment is no longer queued, so it was not started again.']];

        return SectionResponse::toasts($toasts, ['deployment' => $this->deploymentState($application, $deployment)]);
    }

    /**
     * Livewire Show::deployAnyway(): the new deployment opens on success.
     */
    public function deployAnyway(Request $request, string $uuid, string $deploymentUuid): JsonResponse
    {
        $application = $this->application($request, $uuid);
        $deployment = $this->deployment($application, $deploymentUuid);
        $this->authorize('update', $application);

        try {
            $result = RedeployBlockedDeployment::run($application, $deployment, (int) $request->user()->id);
        } catch (Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        if (isset($result['error'])) {
            // dispatch('error', $title, $description) or dispatch('error', $message).
            return SectionResponse::toasts([isset($result['description'])
                ? ['error', $result['error'], e((string) $result['description'])]
                : ['error', 'Error', $result['error']]]);
        }

        return SectionResponse::toasts([['success', 'Success', 'Deploy started.']], [
            'redirect' => route('project.application.deployment.show', [
                ...$this->routeParameters($application),
                'deployment_uuid' => $result['deployment_uuid'],
            ], absolute: false),
        ]);
    }

    /**
     * Livewire Show::exportLogs(): the shown lines that match the search, for "Copy" and "Download visible logs".
     */
    public function export(Request $request, string $uuid, string $deploymentUuid): JsonResponse
    {
        $application = $this->application($request, $uuid);
        $deployment = $this->deployment($application, $deploymentUuid);
        $this->authorize('view', $application);
        $validated = $request->validate([
            'withTimestamps' => ['boolean'],
            'search' => ['nullable', 'string', 'max:1000'],
        ]);

        return response()->json([
            'logs' => $this->reader($application, $deployment)->export((bool) ($validated['withTimestamps'] ?? true), (string) ($validated['search'] ?? '')),
        ]);
    }

    /**
     * Livewire Show::downloadAllLogs(): every line, also the debug lines.
     */
    public function downloadAll(Request $request, string $uuid, string $deploymentUuid): JsonResponse
    {
        $application = $this->application($request, $uuid);
        $deployment = $this->deployment($application, $deploymentUuid);
        // Show::canDownloadAllLogs(): the coolify.json read-only lock does not hide the debug lines.
        abort_unless(ManagedResources::canUpdateIgnoringFile($request->user(), $application), 403);

        return response()->json(['logs' => $this->reader($application, $deployment)->allLogs()]);
    }

    /**
     * The mount() of Livewire Index and Show: a project outside the current team or a missing application goes to
     * the dashboard, a missing environment is a 404.
     */
    private function resolve(Request $request): ConfigurationResource|RedirectResponse
    {
        try {
            return ConfigurationResource::fromRequest($request);
        } catch (ModelNotFoundException $e) {
            if ($e->getModel() === Environment::class) {
                abort(404);
            }
            if (in_array($e->getModel(), [Project::class, Application::class], true)) {
                return redirect()->route('dashboard');
            }
            throw $e;
        }
    }

    /**
     * @return array<string, mixed>
     */
    private function pageProps(ConfigurationResource $resolved, Request $request, string $title): array
    {
        $application = $resolved->resource;
        $routeName = (string) $request->route()?->getName();
        $layoutParameters = ['uuid' => $application->uuid];

        return [
            'title' => $title,
            'resource' => ResourceConfigurationController::resourceProp($resolved),
            'layout' => fn () => ResourceLayout::props($resolved, $request, $routeName),
            'navContext' => [['depth' => 0, 'label' => 'Dashboard', 'backTitle' => 'Back to the main menu', 'name' => $application->name]],
            'breadcrumbs' => fn () => ResourceLayout::breadcrumbs($resolved),
            'urls' => [
                'index' => route('project.application.deployment.index', $resolved->routeParameters(), absolute: false),
                'history' => route('resource.deployments.history', $layoutParameters, absolute: false),
                // __deployment__ is replaced with a deployment UUID on the client.
                'deployment' => route('resource.deployments.state', [...$layoutParameters, 'deployment_uuid' => '__deployment__'], absolute: false),
                'vulnerabilities' => route('project.application.vulnerabilities', $resolved->routeParameters(), absolute: false),
            ],
        ];
    }

    /**
     * The first page of the history and its filter options (Livewire Index mount()).
     *
     * @return array<string, mixed>
     */
    private function historyProps(Application $application, ?string $pullRequestId, int $take): array
    {
        return [
            ...$this->historyPage($application, 0, $take, $pullRequestId, '', [], 'newest'),
            'pullRequestId' => $pullRequestId,
            'options' => LoadDeploymentHistoryFilters::run($application, $pullRequestId),
        ];
    }

    /**
     * One page of the history, with the cells of livewire/project/application/deployment/index.blade.php.
     *
     * @param  list<string>  $filters
     * @return array{rows: list<array<string, mixed>>, total: int, skip: int, take: int, currentPage: int, lastPage: int, from: int, to: int}
     */
    private function historyPage(Application $application, int $skip, int $take, ?string $pullRequestId, string $search, array $filters, string $sort): array
    {
        ['deployments' => $deployments, 'count' => $count] = $application->deployments(
            skip: $skip,
            take: $take,
            pullRequestId: $pullRequestId,
            search: $search,
            filters: $filters,
            sort: $sort,
            columns: LivewireDeploymentIndex::HISTORY_COLUMNS,
        );
        $server = data_get($application, 'destination.server');
        $parameters = $this->routeParameters($application);

        return [
            'rows' => $deployments->map(fn (ApplicationDeploymentQueue $deployment): array => $this->historyRow($application, $deployment, $server, $parameters))->values()->all(),
            'total' => $count,
            'skip' => $skip,
            'take' => $take,
            'currentPage' => intval($skip / $take) + 1,
            'lastPage' => max(1, (int) ceil($count / $take)),
            'from' => $count === 0 ? 0 : $skip + 1,
            'to' => min($skip + $deployments->count(), $count),
        ];
    }

    /**
     * @param  array<string, string>  $parameters
     * @return array<string, mixed>
     */
    private function historyRow(Application $application, ApplicationDeploymentQueue $deployment, mixed $server, array $parameters): array
    {
        $status = (string) data_get($deployment, 'status');
        $statusLabel = match ($status) {
            'finished' => 'Success',
            'in_progress' => 'In progress',
            'cancelled-by-user' => 'Cancelled',
            'queued' => 'Queued',
            default => str($status)->headline()->toString(),
        };
        $statusType = match ($status) {
            'finished' => 'success',
            'in_progress', 'queued' => 'warning',
            'failed' => 'error',
            default => 'neutral',
        };
        if ($deployment->isImageScanBlocked()) {
            $statusLabel = 'Blocked';
            $statusType = 'error';
        }
        $pullRequestId = (int) data_get($deployment, 'pull_request_id', 0);
        $isWebhook = (bool) data_get($deployment, 'is_webhook');
        $sourceLabel = match (true) {
            $isWebhook && $pullRequestId > 0 => 'Webhook · PR #'.$pullRequestId,
            $isWebhook => 'Webhook',
            $pullRequestId > 0 => 'Pull request #'.$pullRequestId,
            (bool) data_get($deployment, 'rollback') => 'Rollback',
            (bool) data_get($deployment, 'is_mcp') => 'MCP',
            (bool) data_get($deployment, 'is_api') => 'API',
            default => 'Manual',
        };
        $sourceKey = match (true) {
            $pullRequestId > 0 => 'pull-request',
            $isWebhook => 'webhook',
            (bool) data_get($deployment, 'rollback') => 'rollback',
            (bool) data_get($deployment, 'is_mcp') => 'mcp',
            (bool) data_get($deployment, 'is_api') => 'api',
            default => 'manual',
        };
        $createdAt = data_get($deployment, 'created_at');
        $duration = match ($status) {
            'queued' => 'Waiting',
            'in_progress' => calculateDuration($createdAt, now()),
            default => data_get($deployment, 'finished_at') ? calculateDuration($createdAt, data_get($deployment, 'finished_at')) : '-',
        };
        $commit = data_get($deployment, 'commit');
        $commitMessage = $deployment->commitMessage() ? Str::before($deployment->commitMessage(), "\n") : null;
        $serverId = data_get($deployment, 'server_id');

        return [
            'uuid' => (string) $deployment->deployment_uuid,
            'url' => route('project.application.deployment.show', [...$parameters, 'deployment_uuid' => $deployment->deployment_uuid], absolute: false),
            'status' => $status,
            'statusLabel' => $statusLabel,
            'statusType' => $statusType,
            'sourceLabel' => $sourceLabel,
            'sourceKey' => $sourceKey,
            'serverId' => $serverId === null ? null : (int) $serverId,
            'serverName' => (string) (data_get($deployment, 'server_name') ?: data_get($application, 'destination.server.name', '-')),
            'duration' => (string) $duration,
            'commit' => $commit ? substr((string) $commit, 0, 7) : null,
            'commitUrl' => $commit ? $application->gitCommitLink((string) $commit) : null,
            'commitMessage' => $commitMessage,
            'startedTitle' => formatDateInServerTimezone($createdAt, $server),
            'startedHuman' => Carbon::parse($createdAt)->diffForHumans(),
            'startedShort' => Carbon::parse($createdAt)->diffForHumans(syntax: CarbonInterface::DIFF_ABSOLUTE, short: true),
        ];
    }

    /**
     * The log viewer of livewire/project/application/deployment/show.blade.php and the buttons of DeploymentNavbar.
     *
     * @return array<string, mixed>
     */
    private function deploymentState(Application $application, ApplicationDeploymentQueue $deployment): array
    {
        $status = (string) data_get($deployment, 'status');
        $statusType = match ($status) {
            'finished' => 'success',
            'failed' => 'error',
            'queued', 'in_progress' => 'warning',
            default => 'neutral',
        };
        $statusLabel = $status === 'in_progress' ? 'In progress' : Str::headline($status);
        if ($deployment->isImageScanBlocked()) {
            $statusLabel = 'Blocked';
            $statusType = 'error';
        }
        $canUpdate = Gate::allows('update', $application);
        $gate = ReadDeploymentLogs::imageScanGate($application, $deployment);
        $parameters = $this->routeParameters($application);
        $actionParameters = ['uuid' => $application->uuid, 'deployment_uuid' => $deployment->deployment_uuid];

        return [
            'uuid' => (string) $deployment->deployment_uuid,
            'url' => route('project.application.deployment.show', [...$parameters, 'deployment_uuid' => $deployment->deployment_uuid], absolute: false),
            'status' => $status,
            'statusLabel' => $statusLabel,
            'statusType' => $statusType,
            // Show::isKeepAliveOn(): the logs poll until the deployment is done.
            'running' => ! $this->isDone($deployment),
            // The debug lines show only to users who can change the application (Show::mount()).
            'debugEnabled' => $canUpdate && (bool) $application->settings->is_debug_enabled,
            'canUpdate' => $canUpdate,
            'canDownloadAllLogs' => ManagedResources::canUpdateIgnoringFile(auth()->user(), $application),
            'lines' => $this->reader($application, $deployment)->lines()
                ->map(fn (array $line): array => [
                    'timestamp' => (string) $line['timestamp'],
                    'text' => ReadDeploymentLogs::lineText($line),
                    'command' => ! empty($line['command']),
                    'hidden' => (bool) $line['hidden'],
                    'stderr' => (bool) $line['stderr'],
                ])
                ->all(),
            'hostKeyChangedSourceUrl' => ReadDeploymentLogs::gitHostKeyChanged($deployment)
                ? route('project.application.source', $parameters, absolute: false)
                : null,
            'imageScanGate' => $gate === null ? null : [...$gate, 'result' => (array) $gate['result']],
            'urls' => [
                'debug' => route('resource.deployments.debug', $actionParameters, absolute: false),
                'cancel' => route('resource.deployments.cancel', $actionParameters, absolute: false),
                'forceStart' => route('resource.deployments.force-start', $actionParameters, absolute: false),
                'deployAnyway' => route('resource.deployments.deploy-anyway', $actionParameters, absolute: false),
                'export' => route('resource.deployments.export', $actionParameters, absolute: false),
                'downloadAll' => route('resource.deployments.download-all', $actionParameters, absolute: false),
            ],
        ];
    }

    private function isDone(ApplicationDeploymentQueue $deployment): bool
    {
        return in_array($deployment->status, [ApplicationDeploymentStatus::FINISHED->value, ApplicationDeploymentStatus::FAILED->value, ApplicationDeploymentStatus::SKIPPED->value], true);
    }

    private function reader(Application $application, ApplicationDeploymentQueue $deployment): ReadDeploymentLogs
    {
        return new ReadDeploymentLogs($application, $deployment, $this->isDone($deployment));
    }

    /**
     * The application of an endpoint under resources/deployments/{uuid}, in the teams of the user.
     */
    private function application(Request $request, string $uuid): Application
    {
        /** @var Application */
        return ConfigurationResource::fromUuid('application', $uuid, $request->user())->resource;
    }

    private function deployment(Application $application, string $deploymentUuid): ApplicationDeploymentQueue
    {
        return ApplicationDeploymentQueue::query()
            ->where('deployment_uuid', $deploymentUuid)
            ->where('application_id', $application->id)
            ->firstOrFail();
    }

    /**
     * @return array{project_uuid: string, environment_uuid: string, application_uuid: string}
     */
    private function routeParameters(Application $application): array
    {
        return [
            'project_uuid' => $application->environment->project->uuid,
            'environment_uuid' => $application->environment->uuid,
            'application_uuid' => $application->uuid,
        ];
    }
}
