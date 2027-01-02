<?php

namespace App\Http\Controllers\Api\Concerns;

use App\Models\EnvironmentVariable;
use App\Traits\EnvironmentVariableProtection;
use Illuminate\Http\Exceptions\HttpResponseException;

trait ProtectsEnvironmentVariables
{
    use EnvironmentVariableProtection;

    private function validateVariableValue(EnvironmentVariable $variable, ?string $value): void
    {
        if ($variable->is_required && trim((string) $value, "\r\n") === '') {
            throw new HttpResponseException(response()->json([
                'message' => 'Validation failed.',
                'errors' => ['value' => ['Required environment variables cannot be empty.']],
            ], 422));
        }
    }

    private function validateVariableDeletion(EnvironmentVariable $variable, ?string $compose): void
    {
        [$used] = $this->isEnvironmentVariableUsedInDockerCompose($variable->key, $compose);
        if ($used && ! $variable->sameKeyVariables()->exists()) {
            throw new HttpResponseException(response()->json([
                'message' => 'Validation failed.',
                'errors' => ['env_uuid' => ['Remove the environment variable from the Docker Compose file first.']],
            ], 422));
        }
    }
}
