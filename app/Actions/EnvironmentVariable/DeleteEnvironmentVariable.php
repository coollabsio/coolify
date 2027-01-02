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
        if ($reason = self::blockedReason($environmentVariable, $type)) {
            return ['error', $reason];
        }

        $environmentVariable->delete();

        return ['success', 'Environment variable deleted successfully.'];
    }

    /**
     * Why the variable cannot be deleted, or null when it can. The REST API uses the same rule.
     */
    public static function blockedReason(EnvironmentVariable|SharedEnvironmentVariable $environmentVariable, string $type): ?string
    {
        $isSharedVariable = $environmentVariable instanceof SharedEnvironmentVariable;
        // A Compose variable must keep one row, but an extra copy of it can go.
        $isDuplicate = ! $isSharedVariable && $environmentVariable->sameKeyVariables()->exists();
        if (! $isDuplicate && ($type === 'service' || $type === 'application' && $environmentVariable->resourceable?->docker_compose)) {
            [$isUsed] = (new self)->isEnvironmentVariableUsedInDockerCompose($environmentVariable->key, $environmentVariable->resourceable?->docker_compose);

            if ($isUsed) {
                return "Cannot delete environment variable '{$environmentVariable->key}'. Please remove it from the Docker Compose file first.";
            }
        }

        return null;
    }
}
