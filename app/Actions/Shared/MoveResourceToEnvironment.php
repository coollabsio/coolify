<?php

namespace App\Actions\Shared;

use App\Models\Environment;
use App\Models\EnvironmentVariable;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\ResourceOperations::moveTo() and its Svelte endpoint (Sections\ResourceOperationsSection):
 * moves a resource to another environment of its team. The caller authorizes `update` on the resource and
 * `createAnyResource` on the environment, and finds the environment with ResourceOperationTargets::environment().
 */
class MoveResourceToEnvironment
{
    use AsAction;

    public function handle(Model $resource, Environment $environment): void
    {
        EnvironmentVariable::authorizeSharedVariableReferencesInEnvironment($resource, $environment);
        foreach ($resource->secretManagerLinks()->with('integrationToken')->get() as $link) {
            if (! $link->integrationToken?->allowsEnvironment($resource->team()?->id, $environment->id)) {
                throw new \RuntimeException('Remove incompatible secret manager sources before moving this resource.');
            }
        }
        $resource->fill([
            'environment_id' => $environment->id,
        ])->save();
    }
}
