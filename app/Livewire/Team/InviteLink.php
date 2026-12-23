<?php

namespace App\Livewire\Team;

use App\Actions\Team\CreateTeamInvitation;
use App\Services\Access\AccessResolver;
use App\Services\Access\Grant;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\On;
use Livewire\Component;

class InviteLink extends Component
{
    use AuthorizesRequests;

    public string $email;

    public string $role = 'member';

    protected function rules(): array
    {
        return CreateTeamInvitation::rules();
    }

    /**
     * Grants for an invited member, set by the access editor. Checked again on invite.
     *
     * @var list<array{scope: string, uuid: string|null, levels: list<string>}>
     */
    public array $grants = [];

    public function mount()
    {
        $this->email = isDev() ? 'test3@example.com' : '';
        $this->grants = Grant::listToArray(AccessResolver::defaultMemberGrants());
    }

    /**
     * @param  list<array{scope: string, uuid: string|null, levels: list<string>}>  $access
     */
    #[On('invitation-access-chosen')]
    public function setGrants(array $access): void
    {
        $this->grants = Grant::listToArray(Grant::listFrom($access));
    }

    public function viaEmail()
    {
        $this->generateInviteLink(sendEmail: true);
    }

    public function viaLink()
    {
        $this->generateInviteLink(sendEmail: false);
    }

    private function generateInviteLink(bool $sendEmail = false)
    {
        try {
            $this->authorize('manageInvitations', currentTeam());
            $this->validate();

            $this->email = strtolower($this->email);
            $error = CreateTeamInvitation::run(currentTeam(), auth()->user(), $this->email, $this->role, $this->grants, $sendEmail);
            if ($error !== null) {
                return handleError(livewire: $this, customErrorMessage: $error);
            }
            if ($sendEmail) {
                $this->dispatch('success', 'Invitation sent via email.');
                $this->dispatch('refreshInvitations');

                return;
            } else {
                $this->dispatch('success', 'Invitation link generated.');
                $this->dispatch('refreshInvitations');
            }
        } catch (\Throwable $e) {
            $error_message = $e->getMessage();
            if ($e->getCode() === '23505') {
                $error_message = 'Invitation already sent.';
            }

            return handleError(error: $e, livewire: $this, customErrorMessage: $error_message);
        }
    }
}
