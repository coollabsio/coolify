<?php

namespace App\Livewire\Project\New;

use App\Actions\Application\CreateStaticArchiveApplication;
use App\Models\Environment;
use App\Models\Project;
use Livewire\Component;

class StaticArchive extends Component
{
    public array $parameters;

    public array $query;

    public function mount(): void
    {
        $this->parameters = get_route_parameters();
        $this->query = request()->query();
    }

    /**
     * Returns a presigned URL that uploads the archive straight to the upload storage of the instance.
     *
     * @return array{upload_id: string, url: string, headers: array<string, string>, expires_at: string}|null
     */
    public function prepareS3Upload(): ?array
    {
        try {
            return CreateStaticArchiveApplication::prepareS3Upload(auth()->user(), $this->environment());
        } catch (\Throwable $e) {
            handleError($e, $this);

            return null;
        }
    }

    /**
     * Creates the site from an archive that the dropzone staged for the current team, and deploys it.
     */
    public function createFromUpload(string $uploadId)
    {
        try {
            $destination = find_resource_destination_for_current_team($this->query['destination'] ?? null);
            if (! $destination) {
                throw new \Exception('Destination not found.');
            }

            return redirect()->to(CreateStaticArchiveApplication::run(auth()->user(), $this->environment(), $destination, $uploadId));
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * The environment of the new site. CreateStaticArchiveApplication checks that the user can create applications in it.
     */
    private function environment(): Environment
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $this->parameters['project_uuid'])->firstOrFail();

        return $project->environments()->where('uuid', $this->parameters['environment_uuid'])->firstOrFail();
    }

    public function render()
    {
        return view('livewire.project.new.static-archive');
    }
}
