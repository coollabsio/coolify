<?php

namespace App\Actions\EnvironmentVariable;

use App\Models\EnvironmentVariable;
use App\Models\SharedEnvironmentVariable;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Locks a variable (is_shown_once): its value is never shown again, it can only be replaced.
 * Used by Livewire Project\Shared\EnvironmentVariable\Show::lock() and the Svelte environment variable endpoints.
 * The caller authorizes `update` on the variable.
 */
class LockEnvironmentVariable
{
    use AsAction;

    public function handle(EnvironmentVariable|SharedEnvironmentVariable $environmentVariable): void
    {
        $environmentVariable->is_shown_once = true;
        if ($environmentVariable instanceof SharedEnvironmentVariable) {
            unset($environmentVariable->is_required);
        }
        data_forget($environmentVariable, 'real_value');
        $environmentVariable->save();
    }
}
