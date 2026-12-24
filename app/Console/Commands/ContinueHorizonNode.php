<?php

namespace App\Console\Commands;

use App\Services\HorizonNodeDrainer;
use Laravel\Horizon\Console\ContinueCommand;
use Laravel\Horizon\Contracts\MasterSupervisorRepository;
use Symfony\Component\Console\Attribute\AsCommand;

/**
 * Replaces the command of Horizon, so that one command ends both pauses of `horizon:drain`.
 */
#[AsCommand(name: 'horizon:continue')]
class ContinueHorizonNode extends ContinueCommand
{
    protected $description = 'Continue Horizon and the Go worker of this node';

    public function handle(MasterSupervisorRepository $masters): void
    {
        parent::handle($masters);

        if (HorizonNodeDrainer::continueGo()) {
            $this->components->info('The Go worker of this node continues in a few seconds.');
        }
    }
}
