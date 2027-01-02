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
     * @return array{started: bool, refused: list<string>}
     *
     * @throws AuthorizationException
     */
    public function handle(Collection $applications, Collection $services): array
    {
        $applications->each(fn ($resource) => Gate::authorize('deploy', $resource));
        $services->each(fn ($resource) => Gate::authorize('deploy', $resource));

        $deploy = new DeployController;
        $refused = [];
        foreach ($applications as $application) {
            $result = $deploy->deploy_resource($application);
            if ($result['deployment_uuid'] === null) {
                $refused[] = e("{$application->name}: {$result['message']}");
            }
        }
        $services->each(fn ($service) => $deploy->deploy_resource($service));

        return ['started' => $services->isNotEmpty() || $applications->count() > count($refused), 'refused' => $refused];
    }
}
