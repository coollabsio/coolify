<?php

namespace App\Livewire;

use App\Actions\Server\CheckCoolifyUpgrade;
use App\Actions\Server\LoadCoolifyUpgradeStatus;
use App\Actions\Server\StartCoolifyUpgrade;
use Livewire\Component;

class Upgrade extends Component
{
    public bool $updateInProgress = false;

    public bool $isUpgradeAvailable = false;

    public string $latestVersion = '';

    public string $currentVersion = '';

    public bool $devMode = false;

    public bool $fullButton = false;

    public string $updateChannel = 'stable';

    protected $listeners = ['updateAvailable' => 'checkUpdate'];

    public function mount()
    {
        $this->refreshUpgradeState();
    }

    public function checkUpdate()
    {
        try {
            $this->refreshUpgradeState();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    protected function refreshUpgradeState(): void
    {
        $state = CheckCoolifyUpgrade::run($this->fullButton);
        $this->currentVersion = $state['currentVersion'];
        $this->latestVersion = $state['latestVersion'];
        $this->devMode = $state['devMode'];
        $this->updateChannel = $state['updateChannel'];
        $this->isUpgradeAvailable = $state['isUpgradeAvailable'];
    }

    public function upgrade()
    {
        try {
            if (! isInstanceAdmin()) {
                abort(403);
            }
            if ($this->updateInProgress) {
                return;
            }
            $this->updateInProgress = true;
            StartCoolifyUpgrade::run($this->latestVersion);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function getUpgradeStatus(): array
    {
        return LoadCoolifyUpgradeStatus::run($this->latestVersion);
    }
}
