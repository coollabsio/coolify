<?php

namespace App\Livewire\Security\PrivateKey;

use App\Actions\PrivateKey\RotatePrivateKey;
use App\Models\PrivateKey;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Rotate extends Component
{
    use AuthorizesRequests;

    public PrivateKey $privateKey;

    /** The dialog stays open when the component renders again. */
    public bool $open = false;

    public bool $wasRunning = false;

    /** The type of the new key. RSA works on hosts that do not accept Ed25519, such as FIPS hosts. */
    public string $keyType = 'ed25519';

    public function mount(int $privateKeyId): void
    {
        $this->privateKey = PrivateKey::ownedByCurrentTeam()->findOrFail($privateKeyId);
        $this->authorize('update', $this->privateKey);
    }

    public function rotate(): void
    {
        $this->validate(['keyType' => 'required|in:'.implode(',', PrivateKey::GENERATABLE_TYPES)]);
        try {
            $this->authorize('update', $this->privateKey);
            $error = RotatePrivateKey::run($this->privateKey, $this->keyType, auth()->id());
            if ($error !== null) {
                $this->dispatch('error', $error);

                return;
            }

            $this->wasRunning = true;
            $this->dispatch('success', 'Key rotation started.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        $status = RotatePrivateKey::status($this->privateKey);

        if ($this->wasRunning && ! $status['isRunning']) {
            // The servers moved to the new key, so the "Used by" list of the key changed.
            $this->dispatch('privateKeyRotated')->to(Show::class);
        }
        $this->wasRunning = $status['isRunning'];

        return view('livewire.security.private-key.rotate', $status);
    }
}
