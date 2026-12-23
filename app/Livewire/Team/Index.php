<?php

namespace App\Livewire\Team;

use App\Actions\Team\UpdateTeamSettings;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Services\AvatarStorageService;
use App\Services\TeamAvatarStorageService;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Livewire\WithFileUploads;

class Index extends Component
{
    use AuthorizesRequests;
    use WithFileUploads;

    public $invitations = [];

    public Team $team;

    // Explicit properties
    public string $name;

    public ?string $description = null;

    public bool $is_mcp_server_enabled = true;

    public bool $is_terminal_api_enabled = false;

    public bool $is_build_server_fallback_enabled = true;

    public bool $is_two_factor_required = false;

    public $avatar;

    /**
     * Toggle values as loaded on this page. A save writes only the toggles
     * that changed from these values, so a stale page cannot revert a toggle
     * that another administrator changed in the meantime.
     *
     * @var array<string, bool>
     */
    #[Locked]
    public array $loadedToggles = [];

    protected function rules(): array
    {
        return UpdateTeamSettings::rules();
    }

    protected function messages(): array
    {
        return UpdateTeamSettings::messages();
    }

    protected $validationAttributes = UpdateTeamSettings::ATTRIBUTES;

    /**
     * Sync the component properties from the model (on load/refresh).
     */
    private function syncData(): void
    {
        $this->name = $this->team->name;
        $this->description = $this->team->description;
        // Null can appear after Team::create() when the DB default is not
        // hydrated onto the in-memory model stored in session.
        $this->is_mcp_server_enabled = (bool) ($this->team->is_mcp_server_enabled ?? true);
        $this->is_build_server_fallback_enabled = (bool) ($this->team->is_build_server_fallback_enabled ?? true);
        $this->is_two_factor_required = (bool) $this->team->is_two_factor_required;
        $this->is_terminal_api_enabled = (bool) ($this->team->is_terminal_api_enabled ?? false);
        $this->loadedToggles = collect(UpdateTeamSettings::TOGGLES)->mapWithKeys(fn (string $toggle) => [$toggle => $this->{$toggle}])->all();
    }

    public function mount()
    {
        $this->team = currentTeam();
        $this->syncData();

        if (auth()->user()->isAdminFromSession()) {
            $this->invitations = TeamInvitation::whereTeamId(currentTeam()->id)->get();
        }
    }

    public function uploadAvatar(TeamAvatarStorageService $avatarStorage): bool
    {
        try {
            $this->authorize('update', $this->team);
            $this->validate([
                'avatar' => AvatarStorageService::UPLOAD_RULES,
            ]);
            $avatarStorage->storeTeam($this->team, $this->avatar);
            $this->reset('avatar');
            refreshSession();
            $this->dispatch('team-avatar-updated');
            $this->dispatch('success', 'Team avatar updated.');

            return true;
        } catch (\Throwable $e) {
            handleError($e, $this);

            return false;
        }
    }

    public function removeAvatar(TeamAvatarStorageService $avatarStorage): void
    {
        try {
            $this->authorize('update', $this->team);
            $avatarStorage->deleteTeam($this->team);
            refreshSession();
            $this->dispatch('team-avatar-updated');
            $this->dispatch('success', 'Team avatar removed.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.team.index');
    }

    public function submit()
    {
        $this->validate();
        try {
            $this->authorize('update', $this->team);
            $error = UpdateTeamSettings::make()->handle($this->team, auth()->user(), [
                'name' => $this->name,
                'description' => $this->description,
                'is_mcp_server_enabled' => $this->is_mcp_server_enabled,
                'is_build_server_fallback_enabled' => $this->is_build_server_fallback_enabled,
                'is_two_factor_required' => $this->is_two_factor_required,
                'is_terminal_api_enabled' => $this->is_terminal_api_enabled,
            ], $this->loadedToggles);
            if ($error !== null) {
                $this->is_two_factor_required = false;
                $this->dispatch('error', $error);

                return;
            }
            $this->syncData();
            $this->dispatch('team-updated');
            $this->dispatch('success', 'Team updated.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
