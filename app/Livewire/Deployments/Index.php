<?php

namespace App\Livewire\Deployments;

use App\Services\Dashboard\TeamDeployments;
use Illuminate\Contracts\View\View;
use Livewire\Component;
use Livewire\WithPagination;

class Index extends Component
{
    use WithPagination;

    public string $search = '';

    public string $project = 'all';

    public string $server = 'all';

    public string $source = 'all';

    public string $status = 'all';

    public int $perPage = 10;

    public function updated(string $property): void
    {
        if (in_array($property, [...TeamDeployments::FILTERS, 'perPage'], true)) {
            $this->perPage = TeamDeployments::clampPerPage($this->perPage);
            $this->resetPage();
        }
    }

    public function render(): View
    {
        $deployments = TeamDeployments::forCurrentTeam();

        return view('livewire.deployments.index', [
            'deployments' => $deployments->paginate([
                'search' => $this->search,
                'project' => $this->project,
                'server' => $this->server,
                'source' => $this->source,
                'status' => $this->status,
            ], $this->perPage),
            ...$deployments->filterOptions(),
        ]);
    }
}
