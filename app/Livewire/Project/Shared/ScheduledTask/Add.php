<?php

namespace App\Livewire\Project\Shared\ScheduledTask;

use App\Actions\ScheduledTask\CreateScheduledTask;
use App\Models\Application;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Models\StandalonePostgresql;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Add extends Component
{
    use AuthorizesRequests;

    public $parameters;

    #[Locked]
    public string $id;

    #[Locked]
    public string $type;

    #[Locked]
    public Collection $containerNames;

    #[Locked]
    public $resource;

    public string $name;

    public string $command;

    public string $frequency;

    public ?string $container = '';

    public int $timeout = 300;

    public bool $useShell = true;

    #[Locked]
    public string $serverTimezone = 'UTC';

    protected $rules = [
        'name' => 'required|string',
        'command' => 'required|string',
        'frequency' => 'required|string',
        'container' => 'nullable|string',
        'timeout' => 'required|integer|min:60|max:36000',
        'useShell' => 'boolean',
    ];

    protected $validationAttributes = [
        'name' => 'name',
        'command' => 'command',
        'frequency' => 'frequency',
        'container' => 'container',
        'timeout' => 'timeout',
        'useShell' => 'run in a shell',
    ];

    public function mount()
    {
        $this->parameters = get_route_parameters();

        // Get the resource based on type and id
        switch ($this->type) {
            case 'application':
                $this->resource = Application::ownedByCurrentTeam()->findOrFail($this->id);
                break;
            case 'service':
                $this->resource = Service::ownedByCurrentTeam()->findOrFail($this->id);
                break;
            case 'standalone-postgresql':
                $this->resource = StandalonePostgresql::ownedByCurrentTeam()->findOrFail($this->id);
                break;
            case 'cluster-application':
                abort_unless(nodesEnabled(), 404);
                $this->resource = NodeWorkload::query()->where('team_id', currentTeam()->id)->findOrFail($this->id);
                break;
            default:
                throw new \Exception('Invalid resource type');
        }

        $this->serverTimezone = $this->resource instanceof NodeWorkload
            ? (instanceSettings()->instance_timezone ?: config('app.timezone'))
            : getServerTimezone($this->resource->destination?->server);

        if ($this->containerNames->count() > 0) {
            $this->container = $this->containerNames->first();
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->resource);
            if ($this->resource instanceof NodeWorkload && ! nodesEnabled()) {
                $this->dispatch('error', 'Nodes are turned off. Turn them on in Settings > Advanced to add a scheduled task.');

                return;
            }
            $this->validate();
            $isValid = validate_cron_expression($this->frequency);
            if (! $isValid) {
                $this->dispatch('error', 'Invalid Cron / Human expression.');

                return;
            }
            if (empty($this->container) || $this->container === 'null') {
                if ($this->type === 'service') {
                    $this->container = $this->subServiceName;
                }
            }
            $this->saveScheduledTask();
            $this->clear();
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    private function saveScheduledTask(): void
    {
        try {
            CreateScheduledTask::run($this->resource, $this->type, [
                'name' => $this->name,
                'command' => $this->command,
                'frequency' => $this->frequency,
                'container' => $this->container,
                'timeout' => $this->timeout,
                'use_shell' => $this->useShell,
            ]);
            $this->dispatch('refreshTasks');
            $this->dispatch('success', 'Scheduled task added.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function clear()
    {
        $this->name = '';
        $this->command = '';
        $this->frequency = '';
        $this->container = '';
        $this->timeout = 300;
        $this->useShell = true;
    }
}
