<?php

namespace App\Livewire\Concerns;

use App\Actions\Project\CreateEnvironment;

/**
 * "New environment" modal of the project page and the project canvas.
 * The component must have a $project property.
 */
trait CreatesEnvironments
{
    public string $name;

    public ?string $description = null;

    public function submit()
    {
        try {
            $this->authorize('update', $this->project);
            $environment = CreateEnvironment::run($this->project, [
                'name' => $this->name ?? null,
                'description' => $this->description,
            ]);

            return redirectRoute($this, 'project.resource.index', [
                'project_uuid' => $this->project->uuid,
                'environment_uuid' => $environment->uuid,
            ]);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }
}
