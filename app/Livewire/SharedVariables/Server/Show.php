<?php

namespace App\Livewire\SharedVariables\Server;

use App\Actions\Shared\CreateSharedVariable;
use App\Actions\Shared\SaveSharedVariablesDevView;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;
    use RemembersCanvasView;

    public Server $server;

    public string $view = 'normal';

    public ?string $variables = null;

    protected $listeners = ['refreshEnvs' => 'refreshEnvs', 'saveKey' => 'saveKey', 'environmentVariableDeleted' => 'refreshEnvs'];

    public function saveKey($data)
    {
        try {
            $this->authorize('update', $this->server);

            CreateSharedVariable::run($this->server, 'server', $data);
            $this->server->refresh();
            $this->getDevView();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function mount(?string $server_uuid = null)
    {
        $serverUuid = $server_uuid ?? request()->route('server_uuid');
        $teamId = currentTeam()->id;
        $server = Server::where('team_id', $teamId)->where('uuid', $serverUuid)->first();
        if (! $server) {
            return redirect()->route('dashboard');
        }
        $this->authorize('viewSharedVariables', $server);
        $this->server = $server;
        if ($this->prefersCanvasView('server_variables')) {
            return $this->redirectRoute('shared-variables.server.canvas', ['server_uuid' => $server->uuid], navigate: true);
        }
        $this->getDevView();
    }

    public function switch()
    {
        $this->authorize('viewSharedVariables', $this->server);
        $this->view = $this->view === 'normal' ? 'dev' : 'normal';
        $this->getDevView();
    }

    public function getDevView()
    {
        $this->variables = $this->formatEnvironmentVariables($this->server->environment_variables->whereNotIn('key', ['COOLIFY_SERVER_UUID', 'COOLIFY_SERVER_NAME'])->sortBy('key'));
    }

    private function formatEnvironmentVariables($variables)
    {
        return $variables->map(fn ($item) => formatEnvVariableForDevView($item, auth()->user()?->can('viewSensitive', $item) ?? false))->join("\n");
    }

    public function submit()
    {
        // Parse before the save, so that an invalid "# coolify:" line changes nothing and keeps the edited text.
        try {
            $this->authorize('update', $this->server);
            $variables = SaveSharedVariablesDevView::make()->parse($this->variables);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }

        try {
            if (SaveSharedVariablesDevView::run($this->server, 'server', $variables)) {
                $this->dispatch('success', 'Environment variables updated.');
            }
            $this->getDevView();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->refreshEnvs();
        }
    }

    public function refreshEnvs()
    {
        $this->server->refresh();
        $this->getDevView();
    }

    public function render()
    {
        return view('livewire.shared-variables.server.show');
    }
}
