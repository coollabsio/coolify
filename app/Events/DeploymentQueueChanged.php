<?php

namespace App\Events;

use App\Traits\BroadcastsToTeam;
use Illuminate\Contracts\Broadcasting\ShouldBroadcastNow;
use Illuminate\Foundation\Events\Dispatchable;

/**
 * Tells the deployment lists of a team that a deployment was queued or changed its status. The team channel also
 * reaches members whose access grants do not cover the application, so the event carries no data.
 */
class DeploymentQueueChanged implements ShouldBroadcastNow
{
    use BroadcastsToTeam, Dispatchable;

    /**
     * @return array<string, never>
     */
    public function broadcastWith(): array
    {
        return [];
    }
}
