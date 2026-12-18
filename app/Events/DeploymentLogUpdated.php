<?php

namespace App\Events;

use Illuminate\Broadcasting\PrivateChannel;
use Illuminate\Contracts\Broadcasting\ShouldBroadcastNow;
use Illuminate\Foundation\Events\Dispatchable;

/**
 * Tells an open log view that a deployment has new log lines or a new status, so it reads them again. The channel
 * of the deployment names it; the event carries no data, and never log content.
 */
class DeploymentLogUpdated implements ShouldBroadcastNow
{
    use Dispatchable;

    public function __construct(public string $deploymentUuid) {}

    /**
     * @return array<int, PrivateChannel>
     */
    public function broadcastOn(): array
    {
        return [new PrivateChannel("deployment.{$this->deploymentUuid}")];
    }

    /**
     * @return array<string, never>
     */
    public function broadcastWith(): array
    {
        return [];
    }
}
