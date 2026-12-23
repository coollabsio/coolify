<?php

namespace App\Livewire\Profile;

use App\Actions\User\ManageUserPasskey;
use App\Support\PasskeyRelyingParty;
use Illuminate\Contracts\View\View;
use Illuminate\Support\Facades\Auth;
use Livewire\Component;

class Passkeys extends Component
{
    public bool $show_form = false;

    public function mount(): void
    {
        $this->show_form = session('status') === 'passkey-add';
    }

    public function registered(): void
    {
        $this->show_form = false;
        $this->dispatch('success', 'Passkey added.');
    }

    public function rename(int $id, string $name): bool
    {
        ManageUserPasskey::make()->rename(Auth::user(), $id, $name);
        $this->dispatch('success', 'Passkey renamed.');

        return true;
    }

    public function delete(int $id, mixed $password = null): mixed
    {
        if (! ManageUserPasskey::make()->delete(Auth::user(), $id, $password, $this)) {
            return 'The provided password is incorrect.';
        }

        $this->dispatch('success', 'Passkey deleted.');

        return true;
    }

    public function render(): View
    {
        $enabled = (bool) instanceSettings()->is_passkey_enabled;

        return view('livewire.profile.passkeys', [
            'enabled' => $enabled,
            'available' => $enabled && PasskeyRelyingParty::isAvailable(),
            'passkeys' => $enabled ? Auth::user()->passkeys()->latest()->get() : collect(),
        ]);
    }
}
