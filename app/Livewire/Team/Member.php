<?php

namespace App\Livewire\Team;

use App\Actions\Team\ChangeTeamMemberRole;
use App\Actions\Team\RemoveTeamMember;
use App\Enums\Role;
use App\Models\User;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Member extends Component
{
    use AuthorizesRequests;

    public User $member;

    public function makeAdmin()
    {
        $this->changeRole(Role::ADMIN);
    }

    public function makeOwner()
    {
        $this->changeRole(Role::OWNER);
    }

    public function makeReadonly()
    {
        $this->changeRole(Role::MEMBER);
    }

    public function remove()
    {
        try {
            $this->authorize('manageMembers', currentTeam());
            RemoveTeamMember::run(currentTeam(), auth()->user(), $this->member);
            $this->dispatch('reloadWindow');
        } catch (\Exception $e) {
            $this->dispatch('error', $e->getMessage());
        }
    }

    private function changeRole(Role $role): void
    {
        try {
            $this->authorize('manageMembers', currentTeam());
            ChangeTeamMemberRole::run(currentTeam(), auth()->user(), $this->member, $role);
            $this->dispatch('reloadWindow');
        } catch (\Exception $e) {
            $this->dispatch('error', $e->getMessage());
        }
    }
}
