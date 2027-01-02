<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\GetRollbackImages;
use App\Actions\Application\QueueApplicationRollback;
use App\Actions\Application\UpdateApplicationImageRetention;
use App\Models\Application;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Rollback extends Component
{
    use AuthorizesRequests;

    public Application $application;

    public $images = [];

    public ?string $current = null;

    public array $parameters;

    #[Validate(['integer', 'min:0', 'max:100'])]
    public int $dockerImagesToKeep = 2;

    public bool $serverRetentionDisabled = false;

    public function mount()
    {
        $this->parameters = get_route_parameters();
        $this->dockerImagesToKeep = $this->application->settings->docker_images_to_keep ?? 2;
        $server = $this->application->destination->server;
        $this->serverRetentionDisabled = $server->settings->disable_application_image_retention ?? false;
    }

    public function saveSettings()
    {
        try {
            $this->authorize('update', $this->application);
            $this->validate();
            UpdateApplicationImageRetention::run($this->application, $this->dockerImagesToKeep);
            $this->dispatch('success', 'Settings saved.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function rollbackImage($commit)
    {
        $this->authorize('deploy', $this->application);

        try {
            $result = QueueApplicationRollback::run($this->application, (string) $commit);
        } catch (AuthorizationException $e) {
            return handleError($e, $this);
        }
        if ($result['status'] === 'rejected') {
            $this->dispatch('error', 'Rollback did not start.', 'The commit is not a rollback image or a successful deployment of this application.');

            return;
        }
        if ($result['status'] === 'queue_full') {
            $this->dispatch('error', 'Deployment queue full', $result['message']);

            return;
        }
        $deployment_uuid = $result['deployment_uuid'];

        return redirectRoute($this, 'project.application.deployment.show', [
            'project_uuid' => $this->parameters['project_uuid'],
            'application_uuid' => $this->parameters['application_uuid'],
            'deployment_uuid' => $deployment_uuid,
            'environment_uuid' => $this->parameters['environment_uuid'],
        ]);
    }

    public function loadImages($showToast = false)
    {
        $this->authorize('view', $this->application);

        try {
            ['current' => $this->current, 'images' => $this->images] = GetRollbackImages::run($this->application);
            $showToast && $this->dispatch('success', 'Images loaded.');

            return [];
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
