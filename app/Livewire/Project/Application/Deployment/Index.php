<?php

namespace App\Livewire\Project\Application\Deployment;

use App\Actions\Application\LoadDeploymentHistoryFilters;
use App\Models\Application;
use App\Traits\ListensToTeamChannel;
use Livewire\Attributes\On;
use Livewire\Component;

class Index extends Component
{
    use ListensToTeamChannel;

    /**
     * The history list never loads logs or configuration payloads.
     */
    public const HISTORY_COLUMNS = [
        'id',
        'application_id',
        'deployment_uuid',
        'pull_request_id',
        'status',
        'commit',
        'commit_message',
        'is_webhook',
        'is_api',
        'is_mcp',
        'rollback',
        'server_id',
        'server_name',
        'created_at',
        'updated_at',
        'finished_at',
    ];

    public Application $application;

    public int $deployments_count = 0;

    public string $current_url;

    public int $skip = 0;

    public int $defaultTake = 10;

    public function updatedDefaultTake(): void
    {
        $this->defaultTake = max(1, min(100, $this->defaultTake));

        $this->skip = 0;
    }

    public bool $showPrev = false;

    public int $currentPage = 1;

    public ?string $pull_request_id = null;

    public array $pullRequestOptions = [];

    public string $search = '';

    public array $deploymentFilters = [];

    public string $deploymentSort = 'newest';

    public array $statusFilterOptions = [];

    public array $sourceFilterOptions = [];

    public array $serverFilterOptions = [];

    public bool $embedded = false;

    public ?string $selectedDeploymentUuid = null;

    protected $queryString = ['pull_request_id'];

    public function getListeners()
    {
        return $this->teamChannelListeners([
            'ServiceChecked' => '$refresh',
        ]);
    }

    #[On('deploymentSelected')]
    public function setSelectedDeployment(string $deploymentUuid): void
    {
        $this->selectedDeploymentUuid = $deploymentUuid;
    }

    public function mount(string $project_uuid, string $environment_uuid, string $application_uuid)
    {
        $project = currentTeam()->load(['projects'])->projects->where('uuid', $project_uuid)->first();
        if (! $project) {
            return redirect()->route('dashboard');
        }
        $environment = $project->load(['environments'])->environments->where('uuid', $environment_uuid)->first();
        if (! $environment) {
            abort(404);
        }
        $environment->load(['applications']);
        $application = $environment->applications->where('uuid', $application_uuid)->first();
        if (! $application) {
            return redirect()->route('dashboard');
        }
        // Validate pull request ID from URL parameters
        if ($this->pull_request_id !== null && $this->pull_request_id !== '') {
            if (! is_numeric($this->pull_request_id) || (float) $this->pull_request_id <= 0 || (float) $this->pull_request_id != (int) $this->pull_request_id) {
                $this->pull_request_id = null;
                $this->dispatch('error', 'Invalid Pull Request ID in URL. Filter cleared.');
            } else {
                // Ensure it's stored as a string representation of a positive integer
                $this->pull_request_id = (string) (int) $this->pull_request_id;
            }
        }

        $this->application = $application;
        if ($this->embedded) {
            $this->defaultTake = 3;
        }
        $this->loadFilterOptions();
        $this->current_url = route('project.application.deployment.index', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
            'application_uuid' => $application->uuid,
        ]);
        $this->updateCurrentPage();
    }

    /**
     * Polling target. The list is loaded again on every render.
     */
    public function reloadDeployments(): void {}

    public function previousPage(): void
    {
        $this->skip = max(0, $this->skip - $this->defaultTake);
        $this->showPrev = $this->skip > 0;
        $this->updateCurrentPage();
    }

    public function nextPage(): void
    {
        $this->goToPage($this->currentPage + 1);
    }

    public function goToPage(int $page): void
    {
        $lastPage = max(1, (int) ceil($this->deployments_count / $this->defaultTake));
        $page = max(1, min($page, $lastPage));
        $this->skip = ($page - 1) * $this->defaultTake;
        $this->showPrev = $page > 1;
        $this->updateCurrentPage();
    }

    public function updatedSearch(): void
    {
        $this->resetPagination();
    }

    public function toggleDeploymentFilter(string $filter): void
    {
        $validFilters = collect($this->statusFilterOptions)
            ->concat($this->sourceFilterOptions)
            ->concat($this->serverFilterOptions)
            ->pluck('value')
            ->values();

        if (! $validFilters->contains($filter)) {
            return;
        }

        if (in_array($filter, $this->deploymentFilters, true)) {
            $this->deploymentFilters = array_values(array_diff($this->deploymentFilters, [$filter]));
        } else {
            $this->deploymentFilters[] = $filter;
        }

        $this->pull_request_id = null;
        $this->resetPagination();
    }

    public function setPullRequestFilter(string $pullRequestId): void
    {
        $validPullRequestIds = collect($this->pullRequestOptions)->pluck('value');

        if (! $validPullRequestIds->contains($pullRequestId)) {
            return;
        }

        $this->pull_request_id = $pullRequestId === '' ? null : $pullRequestId;
        $this->deploymentFilters = [];
        $this->resetPagination();
    }

    public function setDeploymentSort(string $sort): void
    {
        if (! in_array($sort, ['newest', 'oldest'], true)) {
            return;
        }

        $this->deploymentSort = $sort;
        $this->resetPagination();
    }

    public function updatedPullRequestId($value)
    {
        // Sanitize and validate the pull request ID
        if ($value !== null && $value !== '') {
            // Check if it's numeric and positive
            if (! is_numeric($value) || (float) $value <= 0 || (float) $value != (int) $value) {
                $this->pull_request_id = null;
                $this->dispatch('error', 'Invalid Pull Request ID. Please enter a valid positive number.');

                return;
            }
            // Ensure it's stored as a string representation of a positive integer
            $this->pull_request_id = (string) (int) $value;
        } else {
            $this->pull_request_id = null;
        }

        $this->deploymentFilters = [];
        $this->resetPagination();
    }

    public function clearFilter()
    {
        $this->pull_request_id = null;
        $this->deploymentFilters = [];
        $this->resetPagination();
    }

    private function updateCurrentPage()
    {
        $this->currentPage = intval($this->skip / $this->defaultTake) + 1;
    }

    private function loadFilterOptions(): void
    {
        [
            'pullRequestOptions' => $this->pullRequestOptions,
            'statusFilterOptions' => $this->statusFilterOptions,
            'sourceFilterOptions' => $this->sourceFilterOptions,
            'serverFilterOptions' => $this->serverFilterOptions,
        ] = LoadDeploymentHistoryFilters::run($this->application, $this->pull_request_id);
    }

    private function resetPagination(): void
    {
        $this->skip = 0;
        $this->showPrev = false;
        $this->updateCurrentPage();
    }

    /**
     * The list is not a public property: Livewire would restore it with SELECT * on every request.
     */
    public function render()
    {
        ['deployments' => $deployments, 'count' => $this->deployments_count] = $this->application->deployments(
            skip: $this->skip,
            take: $this->defaultTake,
            pullRequestId: $this->pull_request_id,
            search: $this->search,
            filters: $this->deploymentFilters,
            sort: $this->deploymentSort,
            columns: self::HISTORY_COLUMNS,
        );

        return view('livewire.project.application.deployment.index', [
            'deployments' => $deployments,
        ]);
    }
}
