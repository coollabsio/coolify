<?php

namespace App\Actions\EnvironmentVariable;

use App\Models\EnvironmentVariable;
use App\Models\SharedEnvironmentVariable;
use App\Traits\EnvironmentVariableProtection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes one variable, unless Docker Compose uses it (an extra copy of a Compose variable can go).
 * Used by Livewire Project\Shared\EnvironmentVariable\Show::delete() and the Svelte environment variable endpoints.
 * The caller authorizes `delete` on the variable.
 */
class DeleteEnvironmentVariable
{
    use AsAction, EnvironmentVariableProtection;

    /**
     * @param  string  $type  The type() of the resource of the variable (Show::$type), or the scope of a shared variable.
     * @return array{0: 'success'|'error', 1: string} The toast that Livewire dispatches.
     */
    public function handle(EnvironmentVariable|SharedEnvironmentVariable $environmentVariable, string $type): array
    {
        $isSharedVariable = $environmentVariable instanceof SharedEnvironmentVariable;
        // A Compose variable must keep one row, but an extra copy of it can go.
        $isDuplicate = ! $isSharedVariable && $environmentVariable->sameKeyVariables()->exists();
        if (! $isDuplicate && ($type === 'service' || $type === 'application' && $environmentVariable->resourceable?->docker_compose)) {
            [$isUsed] = $this->isEnvironmentVariableUsedInDockerCompose($environmentVariable->key, $environmentVariable->resourceable?->docker_compose);

            if ($isUsed) {
                return ['error', "Cannot delete environment variable '{$environmentVariable->key}' <br><br>Please remove it from the Docker Compose file first."];
            }
        }

        $environmentVariable->delete();

        return ['success', 'Environment variable deleted successfully.'];
    }
}
