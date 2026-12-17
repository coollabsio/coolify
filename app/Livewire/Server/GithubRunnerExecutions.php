<?php

namespace App\Livewire\Server;

use App\Actions\Server\GithubRunners\CancelGithubRunnerExecution;
use App\Models\Server;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Computed;
use Livewire\Component;

class GithubRunnerExecutions extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public function mount(Server $server): void
    {
        $this->authorize('view', $server);
        $this->server = $server;
    }

    /**
     * Runners of this server, plus queued jobs of its GitHub App that wait for free capacity.
     */
    #[Computed]
    public function executions(): Collection
    {
        return $this->query()->latest('id')->limit(25)->get();
    }

    public function cancel(int $executionId)
    {
        $this->authorize('update', $this->server);

        try {
            if (! CancelGithubRunnerExecution::run($this->server, $executionId)) {
                return;
            }
            unset($this->executions);
            $this->dispatch('success', 'Runner cancelled.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function query(): Builder
    {
        return CancelGithubRunnerExecution::query($this->server);
    }

    public function render()
    {
        return view('livewire.server.github-runner-executions');
    }
}
