<?php

namespace App\Livewire\Server;

use App\Actions\Server\RunServerValidationStep;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

class ValidateAndInstall extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public int $number_of_tries = 0;

    public bool $install = true;

    #[Locked]
    public $uptime = null;

    public $supported_os_type = null;

    public $prerequisites_installed = null;

    public $docker_installed = null;

    public $docker_compose_installed = null;

    public $docker_version = null;

    public $error = null;

    public string $installationStep = 'Prerequisites';

    public bool $ask = false;

    public bool $isInstalling = false;

    protected $listeners = [
        'init',
        'validateConnection',
        'validateOS',
        'validatePrerequisites',
        'validateDockerEngine',
        'validateDockerVersion',
        'refresh' => '$refresh',
    ];

    public function init(int $data = 0)
    {
        $this->authorize('update', $this->server);

        if (! $this->server->canBeValidated()) {
            $this->error = 'This server was transferred to another Coolify instance and cannot be revalidated here.';
            $this->server->update([
                'validation_logs' => $this->error,
                'is_validating' => false,
            ]);
            $this->dispatch(
                'error',
                'Cannot revalidate',
                $this->error
            );

            return;
        }

        $this->isInstalling = false;
        $this->uptime = null;
        $this->supported_os_type = null;
        $this->prerequisites_installed = null;
        $this->docker_installed = null;
        $this->docker_version = null;
        $this->docker_compose_installed = null;
        $this->error = null;
        $this->number_of_tries = $data;
        if (! $this->ask) {
            $this->dispatch('validateConnection');
        }
    }

    public function startValidatingAfterAsking()
    {
        $this->ask = false;
        $this->init();
    }

    public function retry()
    {
        try {
            $this->authorize('update', $this->server);
            $this->uptime = null;
            $this->supported_os_type = null;
            $this->prerequisites_installed = null;
            $this->docker_installed = null;
            $this->docker_compose_installed = null;
            $this->docker_version = null;
            $this->error = null;
            $this->number_of_tries = 0;
            $this->init();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function validateConnection()
    {
        try {
            $this->authorize('update', $this->server);
            $result = RunServerValidationStep::make()->connection($this->server);
            $this->uptime = $result['uptime'];
            if ($result['error'] !== null) {
                $this->error = $result['error'];

                return;
            }
            $this->dispatch('validateOS');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function validateOS()
    {
        $this->authorize('update', $this->server);

        if (! $this->uptime) {
            return;
        }

        $result = RunServerValidationStep::make()->os($this->server);
        $this->supported_os_type = $result['supported_os_type'];
        if ($result['error'] !== null) {
            $this->error = $result['error'];

            return;
        }
        $this->dispatch('validatePrerequisites');
    }

    public function validatePrerequisites()
    {
        $this->authorize('update', $this->server);

        if (! $this->uptime) {
            return;
        }

        $result = RunServerValidationStep::make()->prerequisites($this->server, $this->install, $this->number_of_tries);
        $this->prerequisites_installed = $result['prerequisites_installed'];
        if ($result['error'] !== null) {
            $this->error = $result['error'];

            return;
        }
        if ($result['activity']) {
            $this->startInstallation('Prerequisites', $result['activity']->id, $result['tries']);

            return;
        }
        $this->dispatch('validateDockerEngine');
    }

    public function validateDockerEngine()
    {
        $this->authorize('update', $this->server);

        if (! $this->uptime) {
            return;
        }

        $result = RunServerValidationStep::make()->docker($this->server, $this->install, $this->number_of_tries);
        $this->docker_installed = $result['docker_installed'];
        $this->docker_compose_installed = $result['docker_compose_installed'];
        if ($result['error'] !== null) {
            $this->error = $result['error'];

            return;
        }
        if ($result['activity']) {
            $this->startInstallation('Docker', $result['activity']->id, $result['tries']);

            return;
        }
        $this->dispatch('validateDockerVersion');
    }

    public function validateDockerVersion()
    {
        $this->authorize('update', $this->server);

        if (! $this->uptime) {
            return;
        }

        $result = RunServerValidationStep::make()->version($this->server);
        if ($this->server->isSwarm()) {
            if ($result['message']) {
                $this->dispatch('success', $result['message']);
            }

            return;
        }
        $this->docker_version = $result['docker_version'];
        if ($result['error'] !== null) {
            $this->error = $result['error'];

            return;
        }
        $this->dispatch('refreshServerShow');
        $this->dispatch('refreshBoardingIndex');
        if (isset($result['proxyError'])) {
            return handleError($result['proxyError'], $this, 'Server validated, but the proxy cannot start.<br>');
        }
        $this->dispatch('success', $result['message']);
    }

    /**
     * Shows the logs of the installation. The activity monitor sends `init` with the number of tries when it finished.
     */
    private function startInstallation(string $step, int $activityId, int $tries): void
    {
        $this->installationStep = $step;
        $this->isInstalling = true;
        $this->number_of_tries = $tries;
        $this->dispatch('activityMonitor', $activityId, 'init', $this->number_of_tries, "{$this->installationStep} Installation Logs");
    }

    public function render()
    {
        return view('livewire.server.validate-and-install');
    }
}
