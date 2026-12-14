<?php

namespace App\Livewire;

use App\Models\Team;
use Livewire\Component;

class SwitchTeam extends Component
{
    public string $selectedTeamId = 'default';

    protected $listeners = [
        'team-avatar-updated' => '$refresh',
        'team-updated' => '$refresh',
    ];

    public function mount()
    {
        $this->selectedTeamId = auth()->user()->currentTeam()->id;
    }

    public function updatedSelectedTeamId()
    {
        if (! is_numeric($this->selectedTeamId)) {
            return;
        }

        return $this->switch_to((int) $this->selectedTeamId);
    }

    public function switch_to(int $team_id)
    {
        $team_to_switch_to = auth()->user()->teams->firstWhere('id', $team_id);
        if (! $team_to_switch_to instanceof Team) {
            return;
        }
        refreshSession($team_to_switch_to);

        return redirect()->route('dashboard');
    }
}
