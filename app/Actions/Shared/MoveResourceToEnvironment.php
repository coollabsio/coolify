<?php

namespace App\Actions\Shared;

use App\Models\Environment;
use App\Models\EnvironmentVariable;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\ResourceOperations::moveTo(), its Svelte endpoint (Sections\ResourceOperationsSection), and
 * the API (moveResourceToEnvironment()): moves a resource to another environment of its team. The caller authorizes the
 * resource and the environment, and finds the environment in the team of the resource.
 */
class MoveResourceToEnvironment
{
    use AsAction;

    public function handle(Model $resource, Environment $environment): void
    {
        EnvironmentVariable::authorizeSharedVariableReferencesInEnvironment($resource, $environment);
        if ($blocker = self::blocker($resource, $environment)) {
            throw new \RuntimeException($blocker);
        }
        $resource->fill([
            'environment_id' => $environment->id,
        ])->save();
    }

    /**
     * Why the resource cannot move to the environment, or null.
     */
    public static function blocker(Model $resource, Environment $environment): ?string
    {
        $sources = $resource->secretManagerSourcesUnavailableIn($environment);

        return $sources === [] ? null : 'These secret manager sources are unavailable in the target environment: '.implode(', ', $sources).'. Remove them, or allow their tokens in that environment.';
    }
}
