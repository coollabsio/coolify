<?php

namespace App\Livewire\Project\Application\Deployment;

use App\Actions\Application\ReadDeploymentLogs;
use App\Actions\Application\RedeployBlockedDeployment;
use App\Actions\Application\ToggleApplicationDebugLogs;
use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Support\Collection;
use Livewire\Component;
use Throwable;

class Show extends Component
{
    public Application $application;

    public ApplicationDeploymentQueue $application_deployment_queue;

    public string $deployment_uuid;

    public string $horizon_job_status;

    public $isKeepAliveOn = true;

    public bool $is_debug_enabled = false;

    public bool $fullscreen = false;

    private bool $deploymentFinishedDispatched = false;

    private ?ReadDeploymentLogs $logReader = null;

    private mixed $logReaderDeploymentId = null;

    public function getListeners()
    {
        return [
            'refreshQueue',
        ];
    }

    public function mount(string $project_uuid, string $environment_uuid, string $application_uuid, string $deployment_uuid)
    {
        $deploymentUuid = $deployment_uuid;

        $project = currentTeam()->load(['projects'])->projects->where('uuid', $project_uuid)->first();
        if (! $project) {
            return redirect()->route('dashboard');
        }
        $environment = $project->load(['environments'])->environments->where('uuid', $environment_uuid)->first();
        if (! $environment) {
            abort(404);
        }
        $environment->load(['applications']);
        $application = $environment->applications->where('uuid', $application_uuid)->first();
        if (! $application) {
            return redirect()->route('dashboard');
        }
        $application_deployment_queue = ApplicationDeploymentQueue::where('deployment_uuid', $deploymentUuid)
            ->where('application_id', $application->id)
            ->first();
        if (! $application_deployment_queue) {
            return redirect()->route('project.application.deployment.index', [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $environment->uuid,
                'application_uuid' => $application->uuid,
            ]);
        }
        $this->application = $application;
        $this->application_deployment_queue = $application_deployment_queue;
        $this->horizon_job_status = $this->application_deployment_queue->getHorizonJobStatus();
        $this->deployment_uuid = $deploymentUuid;
        $this->is_debug_enabled = ! auth()->user()->can('update', $this->application)
            ? false
            : $this->application->settings->is_debug_enabled;
        $this->isKeepAliveOn();
    }

    /**
     * Swap the logs viewer to another deployment of this application without a page load.
     */
    public function selectDeployment(string $deploymentUuid): void
    {
        $deployment = ApplicationDeploymentQueue::where('deployment_uuid', $deploymentUuid)
            ->where('application_id', $this->application->id)
            ->first();
        if (! $deployment) {
            return;
        }

        $this->application_deployment_queue = $deployment;
        $this->deployment_uuid = $deploymentUuid;
        $this->horizon_job_status = $deployment->getHorizonJobStatus();
        $this->isKeepAliveOn();

        $this->dispatch('deploymentSelected', deploymentUuid: $deploymentUuid)->to(Index::class);

        $url = route('project.application.deployment.show', [
            'project_uuid' => $this->application->environment->project->uuid,
            'environment_uuid' => $this->application->environment->uuid,
            'application_uuid' => $this->application->uuid,
            'deployment_uuid' => $deploymentUuid,
        ]);
        $this->js('history.replaceState(history.state, "", '.json_encode($url).')');
    }

    public function toggleDebug()
    {
        try {
            $this->authorize('update', $this->application);
            $this->is_debug_enabled = ToggleApplicationDebugLogs::run($this->application);
            $this->application_deployment_queue->refresh();
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Queue the blocked deployment again for the same commit, with the image scan gate bypassed.
     */
    public function deployAnyway()
    {
        $this->authorize('update', $this->application);

        try {
            $result = RedeployBlockedDeployment::run($this->application, $this->application_deployment_queue, auth()->id());
            if (isset($result['error'])) {
                if (isset($result['description'])) {
                    $this->dispatch('error', $result['error'], $result['description']);
                } else {
                    $this->dispatch('error', $result['error']);
                }

                return;
            }
            $deploymentUuid = $result['deployment_uuid'];

            $this->dispatch('success', 'Deploy started.');

            return redirectRoute($this, 'project.application.deployment.show', [
                'project_uuid' => $this->application->environment->project->uuid,
                'environment_uuid' => $this->application->environment->uuid,
                'application_uuid' => $this->application->uuid,
                'deployment_uuid' => $deploymentUuid,
            ]);
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Gate result of the shown deployment, for the log toolbar. Null when the gate passed or did not run. `action` is
     * the sentence of the action that fixes the blocked image, from the Security page.
     *
     * @return array{result: array<string, mixed>, blocked: bool, action: ?string}|null
     */
    public function getImageScanGateProperty(): ?array
    {
        return ReadDeploymentLogs::imageScanGate($this->application, $this->application_deployment_queue);
    }

    public function refreshQueue()
    {
        $this->application_deployment_queue->refresh();
    }

    private function isKeepAliveOn()
    {
        $this->isKeepAliveOn = ! $this->isDeploymentDone();
    }

    /**
     * Read from the stored status, not from the public $isKeepAliveOn, which the browser can change.
     */
    private function isDeploymentDone(): bool
    {
        return in_array(data_get($this->application_deployment_queue, 'status'), [ApplicationDeploymentStatus::FINISHED->value, ApplicationDeploymentStatus::FAILED->value, ApplicationDeploymentStatus::SKIPPED->value], true);
    }

    public function polling()
    {
        $this->application_deployment_queue->refresh();
        $this->horizon_job_status = $this->application_deployment_queue->getHorizonJobStatus();
        $this->isKeepAliveOn();

        // Dispatch event when deployment finishes to stop auto-scroll (only once)
        if (! $this->isKeepAliveOn && ! $this->deploymentFinishedDispatched) {
            $this->deploymentFinishedDispatched = true;
            $this->dispatch('deploymentFinished');
        }
    }

    /**
     * The Source page URL when a git command of Coolify failed because the Git host sent another SSH host key.
     * Only failed deployments are checked, so the logs are not searched on each poll of a running deployment.
     */
    public function getHostKeyChangedSourceUrlProperty(): ?string
    {
        if (! ReadDeploymentLogs::gitHostKeyChanged($this->application_deployment_queue)) {
            return null;
        }

        return route('project.application.source', [
            'project_uuid' => $this->application->environment->project->uuid,
            'environment_uuid' => $this->application->environment->uuid,
            'application_uuid' => $this->application->uuid,
        ]);
    }

    /**
     * The displayed log lines, with secrets hidden (ReadDeploymentLogs::lines()).
     */
    public function getLogLinesProperty(): Collection
    {
        return $this->logReader()->lines();
    }

    /**
     * The displayed log lines that match the search, with secrets hidden.
     */
    public function exportLogs(bool $withTimestamps = true, string $search = ''): string
    {
        $this->authorize('view', $this->application);

        return $this->logReader()->export($withTimestamps, $search);
    }

    /**
     * Every log line, also the debug lines, with secrets hidden.
     */
    public function downloadAllLogs(): string
    {
        if (! $this->canDownloadAllLogs()) {
            abort(403);
        }

        return $this->logReader()->allLogs();
    }

    /**
     * Kept for the request, so the display secrets are read once, like the computed property before.
     */
    private function logReader(): ReadDeploymentLogs
    {
        if ($this->logReader === null || $this->logReaderDeploymentId !== $this->application_deployment_queue->getKey()) {
            $this->logReader = new ReadDeploymentLogs($this->application, $this->application_deployment_queue, $this->isDeploymentDone());
            $this->logReaderDeploymentId = $this->application_deployment_queue->getKey();
        }

        return $this->logReader;
    }

    /**
     * Debug lines can contain secrets, so only users who can edit the application may download them.
     * The coolify.json read-only lock does not hide them.
     */
    public function canDownloadAllLogs(): bool
    {
        return ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->application);
    }

    public function render()
    {
        return view('livewire.project.application.deployment.show');
    }
}
