<?php

/*
|--------------------------------------------------------------------------
| Broadcast Channels
|--------------------------------------------------------------------------
|
| Here you may register all of the event broadcasting channels that your
| application supports. The given channel authorization callbacks are
| used to check if an authenticated user can listen to the channel.
|
*/

use App\Models\ApplicationDeploymentQueue;
use App\Models\User;
use Illuminate\Support\Facades\Broadcast;

Broadcast::channel('team.{teamId}', function (User $user, int $teamId) {
    if ($user->teams->pluck('id')->contains($teamId)) {
        return true;
    }

    return false;
});

Broadcast::channel('user.{userId}', function (User $user, int $userId) {
    return (int) $user->id === $userId;
});

/**
 * The log view of one deployment (DeploymentLogUpdated): whoever may open the deployment page, which needs view
 * on the application, access grants included.
 */
Broadcast::channel('deployment.{deploymentUuid}', function (User $user, string $deploymentUuid) {
    $application = ApplicationDeploymentQueue::query()->where('deployment_uuid', $deploymentUuid)->first()?->application;

    return $application !== null && $user->can('view', $application);
});
