<?php

namespace App\Livewire\Security\PrivateKey;

use App\Actions\PrivateKey\ListPrivateKeyUsages;
use App\Actions\PrivateKey\RevealPrivateKey;
use App\Actions\PrivateKey\UpdatePrivateKey;
use App\Models\PrivateKey;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    public PrivateKey $private_key;

    // Explicit properties
    public string $name;

    public ?string $description = null;

    /**
     * A new private key that replaces the stored key. The stored key is never sent to the browser.
     */
    public string $newPrivateKey = '';

    public ?string $fingerprint = null;

    public bool $isGitRelated = false;

    public bool $isInUse = false;

    public $public_key = 'Loading...';

    public string $deleteDisabledReason = 'This private key is currently used by a server, application, or Git app and cannot be deleted.';

    protected function rules(): array
    {
        return UpdatePrivateKey::rules();
    }

    protected function messages(): array
    {
        return UpdatePrivateKey::messages();
    }

    protected $validationAttributes = UpdatePrivateKey::ATTRIBUTES;

    /**
     * Sync the component properties FROM the model (on load and after a save).
     */
    private function syncData(): void
    {
        $this->name = $this->private_key->name;
        $this->description = $this->private_key->description;
        $this->newPrivateKey = '';
        $this->fingerprint = $this->private_key->fingerprint;
        $this->isGitRelated = $this->private_key->is_git_related;
        $this->public_key = $this->private_key->getPublicKey();
    }

    /** @return array<string, string> */
    protected function getListeners(): array
    {
        return ['privateKeyRotated' => '$refresh'];
    }

    public function mount(string $private_key_uuid)
    {
        try {
            $this->private_key = PrivateKey::ownedByCurrentTeam(['name', 'description', 'private_key', 'is_git_related', 'team_id', 'fingerprint'])->whereUuid($private_key_uuid)->firstOrFail();

            // Explicit authorization check - will throw 403 if not authorized
            $this->authorize('view', $this->private_key);

            $this->syncData();
            $this->isInUse = $this->private_key->isInUse();
        } catch (AuthorizationException $e) {
            abort(403, 'You do not have permission to view this private key.');
        } catch (\Throwable) {
            abort(404);
        }
    }

    public function delete()
    {
        try {
            $this->authorize('delete', $this->private_key);

            if ($this->private_key->isInUse()) {
                $this->isInUse = true;
                $this->dispatch('error', $this->deleteDisabledReason);

                return;
            }

            $this->private_key->delete();

            $this->dispatch('privateKeyDeleted');
        } catch (\Exception $e) {
            $this->dispatch('error', $e->getMessage());
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function changePrivateKey()
    {
        try {
            $this->authorize('update', $this->private_key);

            $this->validate();

            UpdatePrivateKey::run($this->private_key, $this->name, $this->description, $this->newPrivateKey, $this->isGitRelated);
            $this->syncData();
            $this->dispatch('success', 'Private key updated.');
            $this->dispatch('privateKeyUpdated');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Return the stored private key once, after a password confirmation.
     * The value goes back to the browser only as the action result, not as component state.
     */
    public function revealPrivateKey(mixed $password): ?string
    {
        try {
            $this->authorize('update', $this->private_key);

            ['key' => $key, 'error' => $error] = RevealPrivateKey::run(
                $this->private_key,
                $password,
                fn (mixed $password): bool => verifyPasswordConfirmation($password, $this),
            );
            if ($error !== null) {
                $this->dispatch('error', $error);

                return null;
            }

            $this->resetErrorBag('password');

            return $key;
        } catch (\Throwable $e) {
            handleError($e, $this);

            return null;
        }
    }

    public string $usageSearch = '';

    public function render()
    {
        return view('livewire.security.private-key.show', [
            ...ListPrivateKeyUsages::run($this->private_key, $this->usageSearch),
        ]);
    }
}
