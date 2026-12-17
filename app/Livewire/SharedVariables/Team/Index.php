<?php

namespace App\Livewire\SharedVariables\Team;

use App\Actions\Shared\CreateSharedVariable;
use App\Actions\Shared\SaveSharedVariablesDevView;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Team;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Index extends Component
{
    use AuthorizesRequests;
    use RemembersCanvasView;

    public Team $team;

    public string $view = 'normal';

    public ?string $variables = null;

    protected $listeners = ['refreshEnvs' => 'refreshEnvs', 'saveKey' => 'saveKey', 'environmentVariableDeleted' => 'refreshEnvs'];

    public function saveKey($data)
    {
        try {
            $this->authorize('update', $this->team);

            CreateSharedVariable::run($this->team, 'team', $data);
            $this->team->refresh();
            $this->getDevView();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function mount()
    {
        if ($this->prefersCanvasView('team_variables')) {
            return $this->redirectRoute('shared-variables.team.canvas', navigate: true);
        }
        $this->team = currentTeam();
        $this->authorize('viewSharedVariables', $this->team);
        $this->getDevView();
    }

    public function switch()
    {
        try {
            $this->authorize('viewSharedVariables', $this->team);
            $this->view = $this->view === 'normal' ? 'dev' : 'normal';
            $this->getDevView();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function getDevView()
    {
        $this->variables = $this->formatEnvironmentVariables($this->team->environment_variables->sortBy('key'));
    }

    private function formatEnvironmentVariables($variables)
    {
        return $variables->map(fn ($item) => formatEnvVariableForDevView($item, auth()->user()?->can('viewSensitive', $item) ?? false))->join("\n");
    }

    public function submit()
    {
        // Parse before the save, so that an invalid "# coolify:" line changes nothing and keeps the edited text.
        try {
            $this->authorize('update', $this->team);
            $variables = SaveSharedVariablesDevView::make()->parse($this->variables);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }

        try {
            if (SaveSharedVariablesDevView::run($this->team, 'team', $variables)) {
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
        $this->team->refresh();
        $this->getDevView();
    }

    public function render()
    {
        return view('livewire.shared-variables.team.index');
    }
}
