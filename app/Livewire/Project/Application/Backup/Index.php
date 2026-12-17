<?php

namespace App\Livewire\Project\Application\Backup;

use App\Models\Application;
use App\Models\ScheduledVolumeBackup;
use App\Traits\ListensToTeamChannel;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Index extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;

    public Application $application;

    public array $parameters;

    public string $search = '';

    public function getListeners(): array
    {
        return [
            'refreshVolumeBackups' => '$refresh',
            ...$this->teamChannelListeners(['BackupCreated' => '$refresh']),
        ];
    }

    public function mount(): void
    {
        $this->application = $this->findApplication();
        $this->authorize('view', $this->application);
        $this->parameters = get_route_parameters();
        if (! $this->application->hasConfigurationPage('project.application.backup.index')) {
            $this->redirectRoute('project.application.configuration', $this->parameters);

            return;
        }
        $this->search = request()->string('search')->toString();
    }

    public function render(): View
    {
        $backups = ScheduledVolumeBackup::query()
            ->with(['backupable', 'latestExecution', 's3', 's3Storages'])
            ->withCount('executions')
            ->forApplication($this->application)
            ->latest()
            ->get();

        $hasBackupTargets = $this->application->persistentStorages()->exists()
            || $this->application->fileStorages()->where('is_directory', true)->where('is_host_file', false)->exists();

        return view('livewire.project.application.backup.index', ['backups' => $backups, 'hasBackupTargets' => $hasBackupTargets]);
    }

    private function findApplication(): Application
    {
        $project = currentTeam()->projects()
            ->where('uuid', request()->route('project_uuid'))
            ->firstOrFail();
        $environment = $project->environments()
            ->where('uuid', request()->route('environment_uuid'))
            ->firstOrFail();

        return $environment->applications()
            ->with('destination.server')
            ->where('uuid', request()->route('application_uuid'))
            ->firstOrFail();
    }
}
