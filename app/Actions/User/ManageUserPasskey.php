<?php

namespace App\Actions\User;

use App\Models\User;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Laravel\Passkeys\Actions\DeletePasskey;
use Livewire\Component;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Profile > Passkeys: rename and delete a passkey of the user. The Livewire component (Livewire\Profile\Passkeys)
 * and the Svelte profile page (Web\Profile\ProfileController) use this action. Both answer 404 while passkeys
 * are turned off for the instance, and for a passkey of another user.
 */
class ManageUserPasskey
{
    use AsAction;

    /**
     * @throws ValidationException when the name is empty or too long
     */
    public function rename(User $user, mixed $id, mixed $name): void
    {
        abort_unless(instanceSettings()->is_passkey_enabled, 404);

        $passkey = $user->passkeys()->findOrFail($id);

        $validated = Validator::make(
            ['name' => is_string($name) ? trim($name) : $name],
            ['name' => ['required', 'string', 'max:255']],
        )->validate();

        $passkey->update(['name' => $validated['name']]);
    }

    /**
     * @param  Component|null  $component  the Livewire component that gets the `password` error
     * @return bool false when the password is wrong
     */
    public function delete(User $user, mixed $id, mixed $password, ?Component $component = null): bool
    {
        abort_unless(instanceSettings()->is_passkey_enabled, 404);

        $passkey = $user->passkeys()->findOrFail($id);

        if (! verifyPasswordConfirmation($password, $component)) {
            return false;
        }

        app(DeletePasskey::class)($user, $passkey);

        return true;
    }
}
