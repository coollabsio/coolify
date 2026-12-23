<?php

namespace App\Livewire\Project\Database\Sqlite;

use App\Actions\Database\SqliteApplicationConnections;
use App\Models\Application;
use App\Models\LocalPersistentVolume;
use App\Models\Scopes\VisibleThroughAccessGrants;
use App\Models\StandaloneSqlite;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Computed;
use Livewire\Attributes\Locked;
use Livewire\Component;

class ConnectApplication extends Component
{
    use AuthorizesRequests;

    public StandaloneSqlite $database;

    public string $applicationUuid = '';

    public string $mountPath = StandaloneSqlite::DATA_DIRECTORY;

    /**
     * Docker volume that holds the database files. Set on the server only: it becomes a mount source.
     */
    #[Locked]
    public string $volumeName = '';

    /**
     * Applications on the same server.
     *
     * @var array<int, array{value: string, label: string}>
     */
    public array $applicationOptions = [];

    /**
     * Compose file lines that mount the data volume into the selected Docker Compose application.
     */
    public ?string $composeSnippet = null;

    public ?string $composeApplicationName = null;

    public function mount(): void
    {
        $this->authorize('view', $this->database);

        $this->volumeName = SqliteApplicationConnections::volumeName($this->database);

        $this->applicationOptions = SqliteApplicationConnections::applicationOptions($this->database);
    }

    /**
     * Mount the data volume into the selected application and open its storage page. A Docker Compose
     * application mounts volumes only from its compose file, so it gets the lines to add instead.
     */
    public function connect()
    {
        $this->authorize('update', $this->database);
        $this->composeSnippet = null;
        $this->composeApplicationName = null;

        $this->validate([
            'applicationUuid' => 'required|string',
            'mountPath' => ['required', ...ValidationPatterns::volumeMountPathRules()],
            'volumeName' => ValidationPatterns::volumeNameRules(),
        ], [
            'applicationUuid.required' => 'Select an application first.',
            ...ValidationPatterns::volumeMountPathMessages('mountPath'),
            ...ValidationPatterns::volumeNameMessages('volumeName'),
        ]);

        $application = $this->selectedApplication();
        if ($application) {
            $this->authorize('update', $application);
        }

        try {
            if (! $application) {
                throw new \Exception('The selected application is not available on this server.');
            }

            $result = SqliteApplicationConnections::connect($this->database, $application, $this->volumeName, $this->mountPath);
            if ($result['composeSnippet'] !== null) {
                $this->composeApplicationName = $result['composeApplicationName'];
                $this->composeSnippet = $result['composeSnippet'];

                return null;
            }

            return redirect()->route('project.application.persistent-storage', SqliteApplicationConnections::applicationRouteParameters($application));
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Volumes of applications that mount this database's data volume.
     *
     * @return Collection<int, LocalPersistentVolume>
     */
    #[Computed]
    public function connections(): Collection
    {
        return $this->database->connectedVolumes()->with('resource')->orderBy('id')->get();
    }

    /**
     * Docker Compose applications that declare the data volume as external in their compose file.
     *
     * @return Collection<int, Application>
     */
    #[Computed]
    public function composeConnections(): Collection
    {
        return $this->database->composeApplicationsUsingDataVolume($this->volumeName);
    }

    /**
     * Remove the mount from the application. The Docker volume and its data stay untouched.
     */
    public function unlink(int $volumeId): void
    {
        $this->authorize('view', $this->database);

        // Access grants hide applications outside them. Check such an application as itself; the database
        // stands in only for an application that no longer exists.
        $volume = $this->database->connectedVolumes()
            ->with(['resource' => fn ($query) => $query->withoutGlobalScope(VisibleThroughAccessGrants::class)])
            ->findOrFail($volumeId);
        $this->authorize('update', $volume->resource ?? $this->database);

        SqliteApplicationConnections::unlink($this->database, $volume);

        $this->dispatch('success', 'Application unlinked. Redeploy it to apply the change.');
    }

    public function render()
    {
        return view('livewire.project.database.sqlite.connect-application');
    }

    private function selectedApplication(): ?Application
    {
        if (blank($this->applicationUuid)) {
            return null;
        }

        return SqliteApplicationConnections::connectableApplications($this->database)->firstWhere('uuid', $this->applicationUuid);
    }
}
