<?php

namespace App\Actions\Tag;

use App\Http\Controllers\Api\DeployController;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Redeploy all" of a tag page (Livewire\Tags\Show::redeployAll() and Web\Tags\TagController::redeploy()): checks `deploy`
 * on every given application and service of the tag first, then deploys each one.
 */
class RedeployTagResources
{
    use AsAction;

    /**
     * @throws AuthorizationException
     */
    public function handle(Collection $applications, Collection $services): void
    {
        $applications->each(fn ($resource) => Gate::authorize('deploy', $resource));
        $services->each(fn ($resource) => Gate::authorize('deploy', $resource));
        $applications->each(fn ($resource) => (new DeployController)->deploy_resource($resource));
        $services->each(fn ($resource) => (new DeployController)->deploy_resource($resource));
    }
}
