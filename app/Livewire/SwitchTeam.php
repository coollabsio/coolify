<?php

namespace App\Livewire;

use App\Actions\Team\SwitchCurrentTeam;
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
        if (! app(SwitchCurrentTeam::class)->handle(auth()->user(), $team_id)) {
            return;
        }

        return redirect()->route('dashboard');
    }
}
